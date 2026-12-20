package pbscommon

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dchest/siphash"
)

// PXARReader reads and extracts PXAR archives.
// Supports nested directories, selective extraction, and content listing.
// Symbolic links are restored. ACLs, xattrs and devices are still skipped (read past).
//
// The reader is backed by an io.ReaderAt rather than a single in-memory slice,
// so a multi-GB archive assembled to a temp file can be walked without ever
// loading the whole stream into RAM. File payloads are exposed to callers as
// section readers and streamed straight to disk during extraction.
type PXARReader struct {
	ra     io.ReaderAt
	size   int64
	offset int64

	// unlocks: the folders an extraction opened to write into them
	// (restore_unlock.go).
	unlocks dirUnlocks
	// flagUnlocks: the folders whose protective flags an extraction cleared
	// to write into them (restore_unlock.go).
	flagUnlocks flagUnlocks

	// Split (pxar format version 2) archives: ra/size are the metadata
	// stream (.mpxar) and payloadRA/payloadSize the payload stream (.ppxar)
	// that each file's PXAR_PAYLOAD_REF points into. Both nil/zero for a
	// classic single-stream archive.
	payloadRA   io.ReaderAt
	payloadSize int64
	// metaOnly marks a split archive opened without its payload stream
	// (NewSplitMetadataReaderAt): file entries then carry their payload
	// reference but no content.
	metaOnly bool

	// copyNanos/fsOverheadNanos accumulate wall-clock time spent during
	// extraction: copyNanos is time inside io.Copy (reading archive payload —
	// including any chunk-cache-miss wait — and writing it to the temp file);
	// fsOverheadNanos is everything else per file (CreateTemp, Close, Rename,
	// Chtimes). ExtractWithRewriter (sequential) writes one file at a time,
	// so for THAT path these are real wall-clock time on the critical path.
	// ExtractWithRewriterParallel shares these same counters across its
	// worker pool, so when that path is used the totals are a SUM across
	// however many workers ran concurrently, same caveat as
	// DIDXReaderAtStats' FetchNanos — found 2026-09-23 when a real restore's
	// reported "109.61s" filesystem overhead turned out to mean ~27s of real
	// time across ~4 concurrent workers, not a genuine 5x regression (the
	// real regression that run DID have was smaller but real: 28s wall-clock
	// vs 22s sequential on the same archive, measured from the
	// "Starting restore"/"Restore completed" log timestamps, not this
	// counter). Diagnostic only, added 2026-09-23.
	copyNanos       atomic.Int64
	fsOverheadNanos atomic.Int64

	// doneBytes/onProgress drive the restore progress bar by work actually
	// completed on disk: every entry the extractors finish (file closed and
	// renamed, directory created, or deliberately skipped) adds its Weight
	// (the archive bytes it occupies, see PXARTreeEntry.Weight). onProgress
	// receives the running total and may be called from several worker
	// goroutines at once, so it must be goroutine-safe.
	doneBytes  atomic.Int64
	onProgress func(doneBytes int64)

	// onFile is told the archive path of each file as its extraction starts
	// (the restore card's "current file" line). Same goroutine-safety rule
	// as onProgress.
	onFile func(path string)

	// hashFiles makes the extractors SHA-256 every file payload as it is
	// written (PXARExtractedFile.SHA256), for the optional verify-after-restore
	// pass. Off by default so a normal restore pays nothing.
	hashFiles bool

	// restoreOwner applies each entry's recorded owner and full permission
	// bits (setuid, setgid, sticky) after it is written. Only meaningful on
	// Linux, and ownership only changes when running as root.
	restoreOwner bool

	// ownerMap, when set, changes the recorded owners a restore applies
	// (SetOwnerMap). nil applies them as recorded.
	ownerMap *OwnerMap

	// keepNewTimes leaves extracted files with the time they were written
	// instead of the archive's modification time.
	keepNewTimes bool

	// fixedFileMode, when set, is the mode every restored file gets instead of
	// the recorded one, and no recorded owner is applied: for an archive whose
	// permissions and owners are not real (RecordsNoPermissions).
	fixedFileMode os.FileMode

	// createdLinks holds every symlink this extraction created. Entries whose
	// path runs through one are refused, so a hostile archive cannot plant a
	// link to /etc and then write "through" it. Touched only by the walking
	// goroutine.
	createdLinks map[string]struct{}
	// linkPlaces are their places on disk (placeOf), where a folder whose name
	// differs only in case may be the link (macOS).
	linkPlaces map[string]struct{}

	// pendingLinks are the links of a Windows restore, made after every file
	// and folder is in place (createPendingLinks). linkInfo, when set, gives
	// a link's recorded kind and names by archive path (the metadata record).
	pendingLinks []pendingLink
	linkInfo     func(archivePath string) *LinkMeta
	// fileInfo, when set, gives a file's recorded details (the metadata
	// record) by archive path: whether its content is a raw EFS export, and
	// whether it was sparse (see SetFileMetaInfo).
	fileInfo func(archivePath string) *FileMetaEntry
	// syno, when set, leaves entries that were in Synology ACL mode without a
	// chmod on a volume with Synology ACLs (SetSynoACL, filemeta_syno.go).
	syno *synoRestore
	// dirInit, when set, is called for each folder right after it is made and
	// before anything is created in it (see SetDirInit).
	dirInit func(archivePath, osPath string) string

	restoreNames
	// replaceThere: this extraction may overwrite, though with keepFiles only
	// links do (placeNamedEFS).
	replaceThere bool
	keepFiles    bool
	// keptThere: an entry was left out because something is at its place and its
	// kind may not be overwritten (OverwriteRewriter).
	keptThere bool
	// noPerms caches RecordsNoPermissions for the symlink extractor.
	noPermsOnce   sync.Once
	noPerms       bool
	madeOnWindows bool

	// lazyPayload defers a split archive's PXAR_PAYLOAD header check from the
	// walk to the first read of that file's content (see payloadSection).
	// The extractors and SelectionRanges set it for their own walk: checking
	// eagerly read 16 bytes of the payload stream for EVERY file passed,
	// selected or not, so a selective restore downloaded most of the payload
	// lying between its selections (found live 2026-10-07: 4 folders worth
	// 8.6 GB from a 480 GB snapshot fetched ~77 GB before it was stopped).
	// Listing keeps the eager check, so a bad reference still fails there.
	lazyPayload bool

	// metaOpts says which recorded details (extended attributes and ACLs,
	// file attributes) extraction applies; see SetRestoreDetails.
	metaOpts EntryMetaOptions

	// selectedProgress makes the extractors count progress as the content
	// bytes of selected files only (directories and unselected entries add
	// nothing), matching a total of SelectionRanges' selected bytes. Off, they
	// count each entry's Weight against the whole stream (or BST span).
	selectedProgress bool

	// selection is the set of the paths last selected, found where they are in
	// the archive, and limitedTo those the read-ahead is held to
	// (selection.go).
	selection *pathSelection
	found     *foundSpans
	limitedTo []string
}

// SetSelectedProgress switches extraction progress to "content bytes of
// selected files" (see the selectedProgress field). Call before Extract*.
func (pr *PXARReader) SetSelectedProgress(on bool) { pr.selectedProgress = on }

// progressWeight is what one walked entry adds to doneBytes once handled.
func (pr *PXARReader) progressWeight(e PXARTreeEntry, matched bool) int64 {
	if !pr.selectedProgress {
		return e.Weight
	}
	if !matched || e.IsDir || e.IsSymlink {
		return 0
	}
	return int64(e.Size)
}

// SetRestoreOwnership makes extraction restore recorded owners and full mode
// bits. Off by default: archives written on Windows carry a fixed 1000:1000
// and 0777, which must not be applied to a Linux restore unless asked for.
func (pr *PXARReader) SetRestoreOwnership(on bool) { pr.restoreOwner = on }

// SetOwnerMap makes extraction give restored entries other owners than the
// recorded ones (see OwnerMap). It matters where owners are restored at all:
// SetRestoreOwnership on, as root. nil turns it off.
func (pr *PXARReader) SetOwnerMap(m *OwnerMap) { pr.ownerMap = m }

// SetFixedPermissions makes extraction give every file recorded as 0777
// fileMode instead, and leave every owner as the restoring account; folders
// keep the mode they are created with. For an archive that records no real
// permissions (RecordsNoPermissions). 0 turns it off. Call before Extract*.
func (pr *PXARReader) SetFixedPermissions(fileMode os.FileMode) { pr.fixedFileMode = fileMode.Perm() }

// fileModeFor is the mode a restored file of recorded mode gets. With fixed
// permissions only the placeholder 0777 is replaced: a mode the writer did
// record (the backup's own read-only meta file, 0444) is kept.
func (pr *PXARReader) fileModeFor(mode uint32) os.FileMode {
	if pr.fixedFileMode != 0 && mode&0o777 == 0o777 {
		return pr.fixedFileMode
	}
	return os.FileMode(mode & 0o777)
}

// placedModeOwner gives a file put in its place its recorded owner and full
// mode (SetRestoreOwnership); keepACL (keepACLMode) leaves the mode out, so
// that it stays in Synology ACL mode.
func (pr *PXARReader) placedModeOwner(osp string, e PXARTreeEntry, keepACL bool) {
	if !pr.restoreOwner || pr.fixedFileMode != 0 {
		return
	}
	if keepACL {
		chownLink(osp, e.UID, e.GID)
		return
	}
	applyModeOwner(osp, e.Mode, e.UID, e.GID, true)
}

// RecordsNoPermissions reports whether the archive's permissions and owners
// are placeholders rather than real ones. Archives written on Windows, and
// on Linux by clients before 2.0 (such as 1.1.3), record every entry as 0777
// owned by uid and gid 1000 with a whole-second time; a restore that applied
// them made every file writable by everyone and, as root, gave it to
// whoever is uid 1000 on the computer. The archive's top folder says which:
// no real folder is 0777, owned by 1000:1000 and timed to the exact second
// by a client that records nanoseconds. A Windows client now records the full
// time (100 ns steps on NTFS, 10 ms on FAT), so a time in whole multiples of
// 100 ns counts as well; a Linux folder that is 0777, owned by 1000:1000 and
// timed to such a time is the one doubtful case, and the backup's own meta
// file settles it where the caller has it (PlaceholderFileMode).
func (pr *PXARReader) RecordsNoPermissions() bool {
	return pr.rootIsPlaceholder(false)
}

// rootIsPlaceholder reports whether the top folder has the placeholder mode and
// owner. anyTime accepts any recorded time (the archive is known to come from
// Windows); otherwise the time must be whole seconds or a multiple of 100 ns.
func (pr *PXARReader) rootIsPlaceholder(anyTime bool) bool {
	root, ok := pr.rootEntry()
	return ok && root.Mode&0o7777 == 0o777 && root.UID == 1000 && root.GID == 1000 &&
		(anyTime || pr.madeOnWindows || root.ModNanos%100 == 0)
}

// PlaceholderFileMode is the mode files get when a Unix restore reads an
// archive that records no real permissions or owners (RecordsNoPermissions):
// 0644 for one made on Windows (meta, when the caller has it, says so),
// whose files have no execute bit to keep, and 0755 otherwise, so the
// scripts and programs of an old Linux backup still run. Neither is writable
// by others, unlike the 0777 the archive records. 0 means the archive's own
// modes apply, and always on Windows, where they are not used. Pass it to
// SetFixedPermissions.
func (pr *PXARReader) PlaceholderFileMode(meta *BackupMeta) os.FileMode {
	if runtime.GOOS == "windows" {
		return 0
	}
	fromWindows := meta != nil && meta.OS == "windows"
	if !pr.rootIsPlaceholder(fromWindows) {
		return 0
	}
	if fromWindows {
		return 0o644
	}
	return 0o755
}

// SetRestoreDetails chooses which details recorded in the archive's own
// records extraction applies: o.Xattrs the extended attributes, POSIX ACLs
// and file capabilities, o.Attributes the file attributes (immutable,
// append-only and the others) and the quota project id. Off by default.
// Call before Extract*.
func (pr *PXARReader) SetRestoreDetails(o EntryMetaOptions) { pr.metaOpts = o }

// SetRestoreTimes switches setting each file's recorded modification time
// on (the default) or off. Off, files keep the time they were written.
func (pr *PXARReader) SetRestoreTimes(on bool) { pr.keepNewTimes = !on }

// underCreatedLink reports whether any parent directory of path is a symlink
// created earlier in this extraction.
func (pr *PXARReader) underCreatedLink(path string) bool {
	if len(pr.createdLinks) == 0 {
		return false
	}
	for p := filepath.Dir(path); ; {
		if pr.atCreatedLink(p) {
			return true
		}
		up := filepath.Dir(p)
		if up == p {
			return false
		}
		p = up
	}
}

func (pr *PXARReader) atCreatedLink(path string) bool {
	if _, ok := pr.createdLinks[path]; ok || len(pr.linkPlaces) == 0 {
		return ok
	}
	_, ok := pr.linkPlaces[pr.placeOf(path)]
	return ok
}

// noteLink records a symbolic link of the archive that is at fullPath now, made
// by this extraction or there already and kept.
// replaced: something else was there before.
func (pr *PXARReader) noteLink(fullPath string, replaced bool) {
	if pr.createdLinks == nil {
		pr.createdLinks = make(map[string]struct{})
	}
	pr.createdLinks[fullPath] = struct{}{}
	if caseFolds {
		if pr.linkPlaces == nil {
			pr.linkPlaces = make(map[string]struct{})
		}
		if replaced {
			pr.caseDirs = nil // one of them may have been reached through that
		}
		pr.linkPlaces[pr.placeOf(fullPath)] = struct{}{}
	}
}

// linkInPath says why the entry e cannot be made at fullPath when a symbolic
// link of the archive is above it, or, for a folder, in its place: "" when none
// is.
func (pr *PXARReader) linkInPath(e PXARTreeEntry, fullPath string) string {
	if pr.underCreatedLink(fullPath) {
		return "refused: path runs through a symlink restored from the archive"
	}
	if e.IsDir && !deferWindowsLinks && pr.atCreatedLink(fullPath) {
		if why := pr.caseClash(fullPath); why != "" {
			return why
		}
		return "refused: a symlink of the archive is at the folder's path"
	}
	return pr.placeRefused(e.Path, fullPath, e.IsDir)
}

// folderBefore says whether the folder about to be made at fullPath is there
// already, and whether it keeps its own time (folderKeepsOwnTime).
func (pr *PXARReader) folderBefore(archivePath, fullPath string, sel *pathSelection, overwrite bool) (existed, keepTime bool) {
	if pr.wroteBefore(fullPath) {
		return false, !sel.takes(archivePath)
	}
	_, err := os.Lstat(OSPath(fullPath))
	return err == nil, folderKeepsOwnTime(archivePath, fullPath, sel, overwrite)
}

// KeptThere reports whether the extraction left something out because a file or
// link is at its place and that kind may not be overwritten.
func (pr *PXARReader) KeptThere() bool { return pr.keptThere }

// SetLinkInfo gives a Windows restore each link's recorded kind (file or
// folder symbolic link, junction) and exact names, by archive path, from the
// backup's metadata record. Without it (or for a link it does not know) the
// kind follows from the target. Call before Extract*.
func (pr *PXARReader) SetLinkInfo(fn func(archivePath string) *LinkMeta) { pr.linkInfo = fn }

// SetLinkGuard makes the extraction ask guard about each symbolic link or
// junction met in the place of a folder below its destination, before
// anything is looked at or written through it (throughOtherLink), and about
// where a restored link without a recorded kind points before that place is
// looked at (Windows): "" lets it be followed, otherwise the entries below it
// are left out with that reason. Call before Extract*.
func (pr *PXARReader) SetLinkGuard(guard func(dir string) string) { pr.linkGuard = guard }

// SetPlaceGuard makes the extraction ask guard about the place of each file,
// folder and link before it is made there, after the names on the way have
// been looked at (placeRefused): "" lets it be made, otherwise it is left
// out with that reason. Call before Extract*.
func (pr *PXARReader) SetPlaceGuard(guard func(fullPath string) string) { pr.placeGuard = guard }

// pendingLink is a link a Windows restore makes last.
type pendingLink struct {
	e         PXARTreeEntry
	fullPath  string
	overwrite bool
}

// deferWindowsLinks: on Windows links are made after everything else, so no
// file is ever written through one and a junction's target folder exists by
// then when it is restored too.
const deferWindowsLinks = runtime.GOOS == "windows"

// createPendingLinks makes the links deferred during the walk, in archive
// order, and returns their results.
func (pr *PXARReader) createPendingLinks() []PXARExtractedFile {
	links := pr.pendingLinks
	pr.pendingLinks = nil
	out := make([]PXARExtractedFile, 0, len(links))
	for _, l := range links {
		if why := pr.linkInPath(l.e, l.fullPath); why != "" { // one of those just made
			out = append(out, PXARExtractedFile{Path: l.fullPath, Skipped: true, Ext: &PXARFileExtras{SkipReason: why}})
			continue
		}
		out = append(out, pr.createWindowsLink(l.e, l.fullPath, l.overwrite))
	}
	return out
}

// SetMadeOnWindows tells the reader the archive was made on Windows (the
// backup's meta file says so), so a Unix restore turns its link targets
// into Unix ones (unixTargetOfWindowsLink). Call before Extract*.
func (pr *PXARReader) SetMadeOnWindows(on bool) { pr.madeOnWindows = on }

// windowsMadeArchive reports whether the archive was made on Windows: said
// by SetMadeOnWindows, or seen from its records holding no real permissions
// (RecordsNoPermissions), which for an archive holding symbolic links means
// a Windows one.
func (pr *PXARReader) windowsMadeArchive() bool {
	if pr.madeOnWindows {
		return true
	}
	pr.noPermsOnce.Do(func() { pr.noPerms = pr.RecordsNoPermissions() })
	return pr.noPerms
}

// extractSymlink creates one symbolic link entry.
func (pr *PXARReader) extractSymlink(e PXARTreeEntry, fullPath string, overwrite bool) PXARExtractedFile {
	skip := func(reason string, expected bool) PXARExtractedFile {
		return PXARExtractedFile{Path: fullPath, Skipped: true, Expected: expected, Ext: &PXARFileExtras{SkipReason: reason}}
	}
	if runtime.GOOS == "windows" {
		return pr.createWindowsLink(e, fullPath, overwrite)
	}
	if pr.windowsMadeArchive() {
		// A Windows link: a relative target works here with forward
		// slashes; an absolute one (C:\x) means nothing on this system.
		t, ok, reason := unixTargetOfWindowsLink(e.LinkTarget)
		if !ok {
			return skip(reason, true)
		}
		e.LinkTarget = t
	}
	if why := LinkTargetRefused(pr.placeGuard, fullPath, e.LinkTarget); why != "" {
		return skip(why, false)
	}
	if err := pr.writableDir(filepath.Dir(fullPath)); err != nil {
		return skip(fmt.Sprintf("mkdir parent: %v", err), false)
	}
	mk, replaced := func() error { return os.Symlink(e.LinkTarget, fullPath) }, false
	// Asked whether or not something is there: a worker may still be writing it.
	if why := pr.caseClash(fullPath); why != "" {
		return skip(why, false)
	}
	if !pr.claimEFSName(fullPath) {
		return skip(efsNameClash(fullPath), false)
	}
	if fi, err := os.Lstat(fullPath); err == nil {
		if why, expected := pr.inTheWay(e.Path, fullPath, overwrite); why != "" {
			if expected && fi.Mode()&os.ModeSymlink != 0 {
				pr.noteLink(fullPath, false)
			}
			return skip(why, expected)
		}
		if fi.IsDir() {
			return skip("a directory already exists at the link path", false)
		}
		link := mk
		mk, replaced = func() error { return ReplaceWith(fullPath, link) }, true
	}
	if err := mk(); err != nil {
		return skip(fmt.Sprintf("symlink: %v", err), false)
	}
	pr.noteLink(fullPath, replaced)
	pr.noteCaseName(fullPath)
	if pr.restoreOwner {
		chownLink(fullPath, e.UID, e.GID)
	}
	setLinkTime(fullPath, e.ModTime, e.ModNanos)
	return PXARExtractedFile{
		Path: fullPath, ArchivePath: e.Path,
		Mode: os.ModeSymlink | 0777, ModTime: e.ModTime, ModNanos: e.ModNanos, ModTimeSet: e.ModTimeSet,
		Ext: extrasOf(PXARFileExtras{LinkTarget: e.LinkTarget}),
	}
}

// DropCache frees the chunks the reader's streams hold and stops their
// read-ahead (DIDXReaderAt.DropCache), once every file is written: the passes
// after the extraction need none of them. Reads still work afterwards.
func (pr *PXARReader) DropCache() {
	for _, ra := range []io.ReaderAt{pr.ra, pr.payloadRA} {
		if d, ok := ra.(interface{ DropCache() }); ok {
			d.DropCache()
		}
	}
}

// SetHashFiles turns per-file SHA-256 of the extracted payloads on or off.
// Call before Extract*.
func (pr *PXARReader) SetHashFiles(on bool) { pr.hashFiles = on }

// copyPayload copies a file payload to out, returning its SHA-256 when hashing
// is enabled (nil otherwise).
func (pr *PXARReader) copyPayload(out io.Writer, payload io.Reader) ([]byte, error) {
	if !pr.hashFiles {
		_, err := copyPooled(out, payload)
		return nil, err
	}
	h := sha256.New()
	_, err := copyPooled(io.MultiWriter(out, h), payload)
	return h.Sum(nil), err
}

// copyBufs are the blocks copyPooled copies through, shared by the
// extraction's workers.
var copyBufs = sync.Pool{New: func() any { b := make([]byte, 32<<10); return &b }}

// copyPooled is io.Copy through a block used again for the next file. io.Copy
// made a new 32 KiB block for each file (and so did os.File's ReadFrom, which
// copies through one of its own unless the source is a file or connection):
// 32 KiB allocated for every file restored, 160 GB for 5 million files.
func copyPooled(dst io.Writer, src io.Reader) (int64, error) {
	if f, ok := dst.(*os.File); ok {
		dst = struct{ io.Writer }{f} // its ReadFrom would use its own block
	}
	bp := copyBufs.Get().(*[]byte)
	defer copyBufs.Put(bp)
	return io.CopyBuffer(dst, src, *bp)
}

// SetFileCallback registers fn to be called with the archive path of each
// file as it starts being written. Call before Extract*.
func (pr *PXARReader) SetFileCallback(fn func(path string)) {
	pr.onFile = fn
}

// SetProgressCallback registers fn to be called with the cumulative archive
// bytes whose extraction has completed. Call before Extract*; not safe to
// change while an extraction is running.
func (pr *PXARReader) SetProgressCallback(fn func(doneBytes int64)) {
	pr.onProgress = fn
}

func (pr *PXARReader) entryDone(weight int64) {
	n := pr.doneBytes.Add(weight)
	if pr.onProgress != nil {
		pr.onProgress(n)
	}
}

// PXARReaderStats is a snapshot of where extraction's time went. For
// ExtractWithRewriter (sequential) these are real cumulative wall-clock time
// on the single extraction thread, directly comparable against the
// DIDXReaderAt's own FetchNanos. For ExtractWithRewriterParallel they are
// SUMMED across however many workers ran concurrently — see the copyNanos/
// fsOverheadNanos field doc for why that distinction matters in practice.
type PXARReaderStats struct {
	CopyNanos       int64 // time inside io.Copy (archive payload -> temp file, includes any cache-miss wait)
	FSOverheadNanos int64 // time in CreateTemp/Close/Rename/Chtimes, summed across every extracted file (and across workers, if the parallel path was used)
}

// Stats returns a snapshot of this reader's cumulative extraction time so far.
func (pr *PXARReader) Stats() PXARReaderStats {
	return PXARReaderStats{
		CopyNanos:       pr.copyNanos.Load(),
		FSOverheadNanos: pr.fsOverheadNanos.Load(),
	}
}

// PXARHeader represents a generic PXAR entry header.
type PXARHeader struct {
	Type uint64
	Size uint64
}

// PXARTreeEntry describes a file or directory found in a PXAR archive.
// Path uses forward slashes (archive style) and is relative to the archive root.
type PXARTreeEntry struct {
	Path    string
	IsDir   bool
	Size    uint64
	Mode    uint32
	ModTime int64
	// ModNanos is the sub-second part of ModTime (zero for classic archives
	// written on Windows before they recorded it). UID and GID are the
	// recorded owner.
	ModNanos uint32
	// ModTimeSet: ModTime came from the archive entry (so 0 is a real
	// 1970-01-01 mtime, not "unknown").
	ModTimeSet bool
	UID        uint32
	GID        uint32
	// IsSymlink marks a symbolic link; LinkTarget is where it points. Such an
	// entry has no payload.
	IsSymlink  bool
	LinkTarget string
	// Weight is the number of archive bytes this entry accounts for: from the
	// end of the previous emitted entry to the end of this one (headers,
	// filename, payload). Summed over a span it equals the span's size, which
	// is what lets extraction progress be measured against the same total
	// the download side reports. Only set by walkRange.
	Weight int64
	// PayloadOffset is, for a file in a split archive, the position of its
	// PXAR_PAYLOAD header in the payload stream (HasPayloadRef set).
	PayloadOffset uint64
	HasPayloadRef bool
	// Meta is the entry's flags and metadata records (extended attributes,
	// POSIX ACL, file capabilities, quota project id); nil when it has none.
	Meta *EntryMeta
	// IsHardlink marks a further name of a file recorded earlier in the
	// archive (a HARDLINK record); HardlinkTarget is that file's archive
	// path. Such an entry has no ENTRY, metadata or payload of its own.
	IsHardlink     bool
	HardlinkTarget string
	// Rdev is a device node's device number (Linux dev_t encoding, see
	// DevFromMajorMinor). FIFOs, sockets and device nodes are told apart by
	// Mode (IsSpecial); they have no payload.
	Rdev uint64
}

// IsSpecial reports whether the entry is a FIFO, socket or device node.
func (e PXARTreeEntry) IsSpecial() bool {
	switch uint64(e.Mode) & IFMT {
	case IFIFO, IFSOCK, IFCHR, IFBLK:
		return !e.IsDir && !e.IsSymlink && !e.IsHardlink
	}
	return false
}

// PXARExtractedFile represents an extracted file (or directory) with metadata.
//
// A restore keeps one for every file it writes until its last pass, so the
// record holds only what most files have. The details few files have (a skip
// reason, a hash, notes, link targets, EFS) are in Ext, which is nil when none
// is set: read them through the methods of the same name (SkipReason and so
// on), and set them through Extras.
type PXARExtractedFile struct {
	Path string
	// ArchivePath is the entry's path inside the archive (forward slashes,
	// relative to the archive root), as opposed to Path (its destination on
	// disk after the rewriter ran). Only set for entries actually written —
	// skipped entries leave it empty, since nothing needs it. Lets a caller
	// match a restored file back to archive-relative metadata (e.g. the NTFS
	// ACL/attributes side-car, keyed by this same relative path).
	ArchivePath string
	Size        uint64
	ModTime     int64
	Mode        os.FileMode
	// RawMode, UID and GID are the recorded st_mode (with setuid/setgid/sticky),
	// owner and group; ModNanos is the sub-second mtime.
	RawMode  uint32
	UID      uint32
	GID      uint32
	ModNanos uint32
	// PrevMode: see Unlocked.
	PrevMode os.FileMode
	// MetaOpts: see Meta.
	MetaOpts EntryMetaOptions
	// ModTimeSet: see PXARTreeEntry.ModTimeSet.
	ModTimeSet bool
	IsDir      bool
	Skipped    bool
	// Expected marks a deliberate, non-error skip (e.g. a file left untouched
	// because overwrite was disabled). Error skips (open/write/rename/mkdir
	// failures) leave this false so they still fail the restore.
	Expected bool
	// KeepOwnTime marks a folder whose own time the restore leaves as it is:
	// an ancestor created only to reach the selection, or a folder that was
	// already there when the restore may not overwrite. The pass that sets
	// folder times after the files are written (gui/restore_dirtimes.go)
	// skips it. False, the zero value, means the snapshot's time applies.
	KeepOwnTime bool
	// Existed marks a folder that was already there before the restore
	// created it; FinishDirs leaves the mode and owner of such a folder alone
	// when it also keeps its own time.
	Existed bool
	// TimesOnly marks the restore's top folder when it was already there and
	// may be overwritten (an in-place restore): only its times are put back,
	// by the last pass (ApplyFolderTimesLast). FixedPerms is set with it, so
	// no other step touches its mode, owner or permissions.
	TimesOnly bool
	// Unlocked marks a folder that was already there and that a restore not
	// run as root had to open (u+wx) to write into; PrevMode is its mode
	// before. FinishDirs applies the recorded mode from PrevMode, so the
	// folder is never left more open than it was.
	Unlocked bool
	// FixedPerms marks a folder from an archive that records no real
	// permissions or owner (SetFixedPermissions): FinishDirs leaves its mode
	// and owner as the restore created them.
	FixedPerms bool
	// KeepACLMode marks a file or folder that was in Synology ACL mode,
	// restored onto a volume with Synology ACLs (SetSynoACL): no step gives it
	// a mode, since any chmod there takes it out of ACL mode; its owner is put
	// back as for any other.
	KeepACLMode bool
	// SynoClosed marks an entry that was in Synology ACL mode, closed at once
	// by the extraction (synoDecide) rather than kept in ACL mode. The
	// side-car pass gives it its recorded bits, or when it only inherited in a
	// backup made before the bits were recorded, puts it in ACL mode,
	// inheriting; never inheriting from a folder in Linux mode.
	SynoClosed bool
	// Meta is the entry's recorded details (see PXARTreeEntry.Meta) and
	// MetaOpts which of them the restore applies (SetRestoreDetails). A
	// file's extended attributes and ACL are applied as it is written, a
	// folder's by FinishDirs, and file attributes such as immutable by
	// ApplyEntryFlags last. MetaNotes says what could not be applied.
	Meta *EntryMeta
	// Ext holds the details few files have; nil when none of them is set.
	Ext *PXARFileExtras
}

// PXARFileExtras holds the details of a PXARExtractedFile that few files have,
// so that a restore of millions of files does not keep room for them in every
// record. A field left at its zero value means the same as no PXARFileExtras.
type PXARFileExtras struct {
	Data       []byte
	SkipReason string
	// SHA256 is the hash of the payload as written, set only for files when
	// the reader was told to hash (SetHashFiles).
	SHA256 []byte
	// MetaNotes says what of Meta could not be applied.
	MetaNotes []string
	// DirNote says why a folder's recorded flag (case sensitive, Windows) could
	// not be put back, "" when it was or there was none.
	DirNote string
	// HardlinkTo is, for a hard link the restore made, the restored path of
	// the file it is another name of.
	HardlinkTo string
	// LinkTarget is, for a link the restore made, the target it was made
	// with; LinkKind is file, dir or junction for one made on Windows.
	LinkTarget string
	LinkKind   string
	// EFS is set for a file the backup recorded as a raw export of an
	// NTFS-encrypted (EFS) file: EFSRestored when it was recreated encrypted
	// for its original user, EFSSaved when it was written as "<name>.efs"
	// (Path is that name) because it cannot be recreated here. EFSNote says
	// why, or what the restoring account lacks (the certificate).
	EFS     string
	EFSNote string
}

// extrasOf returns x as a file's rare details, nil when none of them is set,
// so that a file with none keeps nothing for them.
func extrasOf(x PXARFileExtras) *PXARFileExtras {
	if x.Data == nil && x.SkipReason == "" && x.SHA256 == nil && x.MetaNotes == nil && x.DirNote == "" &&
		x.HardlinkTo == "" && x.LinkTarget == "" && x.LinkKind == "" && x.EFS == "" && x.EFSNote == "" {
		return nil
	}
	return &x
}

// Extras returns f's rare details for setting one, adding them first when f
// has none. A copy of a PXARExtractedFile shares them with the original.
func (f *PXARExtractedFile) Extras() *PXARFileExtras {
	if f.Ext == nil {
		f.Ext = &PXARFileExtras{}
	}
	return f.Ext
}

// The rare details of a PXARExtractedFile, each its zero value when f has none.

// Data returns f's Data.
func (f PXARExtractedFile) Data() []byte {
	if f.Ext == nil {
		return nil
	}
	return f.Ext.Data
}

// SkipReason returns why f was skipped, "" when it was not.
func (f PXARExtractedFile) SkipReason() string {
	if f.Ext == nil {
		return ""
	}
	return f.Ext.SkipReason
}

// SHA256 returns the hash of f's payload as written (see PXARFileExtras).
func (f PXARExtractedFile) SHA256() []byte {
	if f.Ext == nil {
		return nil
	}
	return f.Ext.SHA256
}

// MetaNotes returns what of f's Meta could not be applied.
func (f PXARExtractedFile) MetaNotes() []string {
	if f.Ext == nil {
		return nil
	}
	return f.Ext.MetaNotes
}

// DirNote returns why a folder's recorded flag could not be put back.
func (f PXARExtractedFile) DirNote() string {
	if f.Ext == nil {
		return ""
	}
	return f.Ext.DirNote
}

// HardlinkTo returns, for a hard link the restore made, the restored path of
// the file it is another name of.
func (f PXARExtractedFile) HardlinkTo() string {
	if f.Ext == nil {
		return ""
	}
	return f.Ext.HardlinkTo
}

// LinkTarget returns, for a link the restore made, the target it was made with.
func (f PXARExtractedFile) LinkTarget() string {
	if f.Ext == nil {
		return ""
	}
	return f.Ext.LinkTarget
}

// LinkKind returns file, dir or junction for a link made on Windows.
func (f PXARExtractedFile) LinkKind() string {
	if f.Ext == nil {
		return ""
	}
	return f.Ext.LinkKind
}

// EFS returns EFSRestored or EFSSaved for an NTFS-encrypted file, "" otherwise.
func (f PXARExtractedFile) EFS() string {
	if f.Ext == nil {
		return ""
	}
	return f.Ext.EFS
}

// EFSNote returns why an NTFS-encrypted file was saved rather than restored.
func (f PXARExtractedFile) EFSNote() string {
	if f.Ext == nil {
		return ""
	}
	return f.Ext.EFSNote
}

// Values of PXARExtractedFile.EFS.
const (
	EFSRestored = "restored"
	EFSSaved    = "saved"
)

// NewPXARReader creates a new PXAR reader from an in-memory byte slice. Kept for
// callers that already hold the whole archive in RAM (small archives, tests).
// Large archives should use NewPXARReaderAt with a file-backed reader.
func NewPXARReader(data []byte) *PXARReader {
	return &PXARReader{ra: bytes.NewReader(data), size: int64(len(data))}
}

// NewPXARReaderAt creates a PXAR reader over an arbitrary io.ReaderAt (e.g. an
// *os.File holding an assembled archive). size is the total archive length in
// bytes. The reader never buffers more than one entry header / payload window
// at a time, so memory stays bounded regardless of archive size.
func NewPXARReaderAt(ra io.ReaderAt, size int64) *PXARReader {
	pr := &PXARReader{ra: ra, size: size}
	pr.followReads(true)
	return pr
}

// NewSplitPXARReaderAt creates a reader for a split (format version 2)
// archive: meta is the metadata stream (.mpxar) and payload the payload
// stream (.ppxar). Both stream headers are checked up front so a mismatched
// or truncated pair fails here, not halfway through a restore.
func NewSplitPXARReaderAt(meta io.ReaderAt, metaSize int64, payload io.ReaderAt, payloadSize int64) (*PXARReader, error) {
	pr := &PXARReader{ra: meta, size: metaSize, payloadRA: payload, payloadSize: payloadSize}
	pr.followReads(true)
	var hdr [24]byte
	if metaSize < 24 {
		return nil, fmt.Errorf("pxar metadata stream too short (%d bytes)", metaSize)
	}
	if _, err := meta.ReadAt(hdr[:], 0); err != nil {
		return nil, fmt.Errorf("read pxar format version: %w", err)
	}
	if binary.LittleEndian.Uint64(hdr[0:8]) != PXAR_FORMAT_VERSION || binary.LittleEndian.Uint64(hdr[8:16]) != 24 {
		return nil, fmt.Errorf("pxar metadata stream does not start with a format version entry")
	}
	if v := binary.LittleEndian.Uint64(hdr[16:24]); v != 2 {
		return nil, fmt.Errorf("unsupported pxar format version %d", v)
	}
	if payloadSize < 16 {
		return nil, fmt.Errorf("pxar payload stream too short (%d bytes)", payloadSize)
	}
	if _, err := payload.ReadAt(hdr[:16], 0); err != nil {
		return nil, fmt.Errorf("read pxar payload start marker: %w", err)
	}
	if binary.LittleEndian.Uint64(hdr[0:8]) != PXAR_PAYLOAD_START_MARKER || binary.LittleEndian.Uint64(hdr[8:16]) != 16 {
		return nil, fmt.Errorf("pxar payload stream does not start with a payload start marker")
	}
	return pr, nil
}

// NewSplitMetadataReaderAt opens only the metadata stream of a split archive,
// for listing: file entries carry their payload reference (PayloadOffset) and
// no content. Metadata change detection uses it to learn where each file of
// the previous snapshot sits in that snapshot's payload stream without
// downloading the payload.
func NewSplitMetadataReaderAt(meta io.ReaderAt, metaSize int64) (*PXARReader, error) {
	pr := &PXARReader{ra: meta, size: metaSize, metaOnly: true}
	pr.followReads(true)
	var hdr [24]byte
	if metaSize < 24 {
		return nil, fmt.Errorf("pxar metadata stream too short (%d bytes)", metaSize)
	}
	if _, err := meta.ReadAt(hdr[:], 0); err != nil {
		return nil, fmt.Errorf("read pxar format version: %w", err)
	}
	if binary.LittleEndian.Uint64(hdr[0:8]) != PXAR_FORMAT_VERSION || binary.LittleEndian.Uint64(hdr[8:16]) != 24 {
		return nil, fmt.Errorf("pxar metadata stream does not start with a format version entry")
	}
	if v := binary.LittleEndian.Uint64(hdr[16:24]); v != 2 {
		return nil, fmt.Errorf("unsupported pxar format version %d", v)
	}
	return pr, nil
}

// IsSplit reports whether this reader is over a split (format version 2) archive.
func (pr *PXARReader) IsSplit() bool { return pr.payloadRA != nil || pr.metaOnly }

// payloadSection returns the content of the file a PXAR_PAYLOAD_REF points
// at. offset is the position of that file's PXAR_PAYLOAD header in the payload
// stream; the header must be a PXAR_PAYLOAD record of exactly size+16 bytes,
// which is what catches a reference into padding or a wrong payload stream.
//
// The bounds check costs nothing and always runs here. The header check reads
// the payload stream, so with lazyPayload set it runs on the first read of the
// returned section instead, and a file nobody reads is never fetched.
func (pr *PXARReader) payloadSection(offset, size uint64) (*io.SectionReader, error) {
	if pr.payloadRA == nil {
		return nil, fmt.Errorf("payload reference in an archive without a payload stream")
	}
	if offset > uint64(pr.payloadSize) || size > uint64(pr.payloadSize) || offset+16+size > uint64(pr.payloadSize) {
		return nil, fmt.Errorf("payload reference %d+%d is outside the %d-byte payload stream", offset, size, pr.payloadSize)
	}
	if pr.lazyPayload {
		return io.NewSectionReader(&checkedPayload{pr: pr, offset: offset, size: size}, int64(offset)+16, int64(size)), nil
	}
	if err := pr.checkPayloadHeader(offset, size); err != nil {
		return nil, err
	}
	return io.NewSectionReader(pr.payloadRA, int64(offset)+16, int64(size)), nil
}

func (pr *PXARReader) checkPayloadHeader(offset, size uint64) error {
	var raw [16]byte
	if _, err := pr.payloadRA.ReadAt(raw[:], int64(offset)); err != nil {
		return fmt.Errorf("read payload header at %d: %w", offset, err)
	}
	if binary.LittleEndian.Uint64(raw[0:8]) != PXAR_PAYLOAD || binary.LittleEndian.Uint64(raw[8:16]) != size+16 {
		return fmt.Errorf("payload reference %d+%d does not point at a matching payload header", offset, size)
	}
	return nil
}

// checkedPayload is the payload stream as seen by one file in lazyPayload
// mode: the first read checks that file's PXAR_PAYLOAD header, and every read
// fails if that check did, so a bad reference still never returns wrong bytes.
type checkedPayload struct {
	pr           *PXARReader
	offset, size uint64
	once         sync.Once
	err          error
}

func (c *checkedPayload) ReadAt(p []byte, off int64) (int, error) {
	c.once.Do(func() { c.err = c.pr.checkPayloadHeader(c.offset, c.size) })
	if c.err != nil {
		return 0, c.err
	}
	return c.pr.payloadRA.ReadAt(p, off)
}

func (pr *PXARReader) readHeader() (*PXARHeader, error) {
	if pr.offset+16 > pr.size {
		return nil, io.EOF
	}
	var raw [16]byte
	if _, err := pr.ra.ReadAt(raw[:], pr.offset); err != nil {
		return nil, err
	}
	return &PXARHeader{
		Type: binary.LittleEndian.Uint64(raw[0:8]),
		Size: binary.LittleEndian.Uint64(raw[8:16]),
	}, nil
}

func (pr *PXARReader) skip(n int64) { pr.offset += n }

// read returns the next n bytes and advances the cursor. Intended for small
// fixed-size sections (headers, filenames, entry structs). Payloads are NOT
// read this way — they are exposed as section readers to avoid buffering whole
// files in memory.
func (pr *PXARReader) read(n int64) ([]byte, error) {
	if pr.offset+n > pr.size {
		return nil, io.EOF
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(io.NewSectionReader(pr.ra, pr.offset, n), buf); err != nil {
		return nil, err
	}
	pr.offset += n
	return buf, nil
}

// reset rewinds the reader to the beginning so the same archive can be walked again.
func (pr *PXARReader) reset() { pr.offset = 0 }

// walkCallback is invoked for each file or directory entry encountered.
// payload is non-nil only for files — it is a section reader over the file's
// raw content. The callback may read it (e.g. to stream the file to disk) or
// ignore it; the walker advances past the payload either way.
type walkCallback func(entry PXARTreeEntry, payload *io.SectionReader) error

// walk iterates the entire PXAR archive, invoking cb for each entry.
// Correctly tracks the directory stack via PXAR_GOODBYE markers, so nested
// directories and empty directories are handled properly.
func (pr *PXARReader) walk(cb walkCallback) error {
	return pr.walkRange(cb, 0, pr.size, "", false)
}

// walkRange is walk's general form, added for the BST-based selective-restore
// fast path (ResolveArchivePathBST): once that resolves a target's byte span
// without visiting anything before it, walking the target's OWN subtree needs
// this exact same FILENAME/ENTRY/PAYLOAD/GOODBYE state machine, just starting
// partway into the stream instead of at true offset 0. Every existing caller
// goes through walk() above, which reproduces the original 0/size/""/false
// behavior exactly — this function changes nothing for them.
//
//   - startOffset/endOffset bound the scan to [startOffset, endOffset) instead
//     of the whole archive; reads never cross endOffset.
//   - initialPath seeds currentPath — the archive path of startOffset's
//     PARENT, so the first entry found (which HAS its own preceding FILENAME,
//     same as any normal nested entry) composes its path correctly via the
//     existing joinArchivePath(currentPath, pendingName) call below.
//   - rootSeen=true skips walk's own special-case for archive offset 0 (the
//     true root's ENTRY header has no preceding FILENAME and is never itself
//     emitted) — startOffset is never the true root in this function's actual
//     use, so every ENTRY found here is a normal, emitted, named entry.
func (pr *PXARReader) walkRange(cb walkCallback, startOffset, endOffset int64, initialPath string, rootSeen bool) error {
	pr.offset = startOffset
	var pathStack []string
	currentPath := initialPath
	pendingName := ""
	var pendingFileMode uint64
	var pendingFileMtime uint64
	var pendingUID, pendingGID, pendingNanos uint32
	hasPendingFile := false
	lastEmit := startOffset

	// A span resolved through a GOODBYE table holds exactly one top-level
	// entry. The official writer records a re-encoded file's GOODBYE size as
	// file size plus metadata size in split archives, so such a span runs past
	// the entry; stop at the next top-level FILENAME (or the parent's GOODBYE)
	// instead of trusting endOffset. For a classic archive the span is exact
	// and this never triggers.
	spanMode := rootSeen && startOffset > 0
	topLevelNames := 0
	// A whole-archive walk must end with the root folder's GOODBYE. Without
	// it the archive was cut short (a backup that stopped part way, such as
	// one made by 1.1.3 that met a link to a folder), and ending quietly would
	// report a restore of part of the backup as complete.
	wholeArchive := startOffset == 0 && endOffset == pr.size && !rootSeen
	rootClosed := false

	// pendingMeta collects the flags and metadata records of the entry whose
	// ENTRY was read last (they follow it, before its payload or its first
	// child). A folder is handed over once they are read, at the next
	// FILENAME or GOODBYE, so it carries them too.
	var pendingMeta *EntryMeta
	var pendingDir *PXARTreeEntry
	takeMeta := func() *EntryMeta {
		m := pendingMeta
		pendingMeta = nil
		if m.IsZero() {
			return nil
		}
		return m
	}
	flushDir := func() error {
		if pendingDir == nil {
			return nil
		}
		d := *pendingDir
		pendingDir = nil
		d.Meta = takeMeta()
		d.Weight = pr.offset - lastEmit
		lastEmit = pr.offset
		if err := cb(d, nil); err != nil {
			return err
		}
		pathStack = append(pathStack, currentPath)
		currentPath = d.Path
		return nil
	}
	// A FIFO or socket is an ENTRY and its records only; it is handed over
	// at the next FILENAME or GOODBYE (pxar decoder: InSpecialFile).
	flushSpecial := func() error {
		if !hasPendingFile {
			return nil
		}
		if k := pendingFileMode & IFMT; k != IFIFO && k != IFSOCK {
			return nil
		}
		hasPendingFile = false
		weight := pr.offset - lastEmit
		lastEmit = pr.offset
		err := cb(PXARTreeEntry{
			Path: joinArchivePath(currentPath, pendingName), Mode: uint32(pendingFileMode),
			ModTime: int64(pendingFileMtime), ModTimeSet: true, ModNanos: pendingNanos,
			UID: pendingUID, GID: pendingGID, Weight: weight, Meta: takeMeta(),
		}, nil)
		pendingName = ""
		return err
	}

walkLoop:
	for {
		if pr.offset >= endOffset {
			break
		}
		header, err := pr.readHeader()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read header at offset %d: %w", pr.offset, err)
		}
		if header.Size < 16 {
			return fmt.Errorf("invalid header size %d at offset %d", header.Size, pr.offset)
		}
		// header.Size is controlled by the archive bytes (corruption or a hostile
		// snapshot). Bound it to the bytes remaining, compared in uint64 to avoid
		// the int64 overflow that turns a huge size negative: otherwise contentSize
		// goes negative and a later make([]byte, n) panics, or a negative skip
		// rewinds the cursor into an infinite loop. Listing/search walk this
		// without a recover(), so an unbounded value here can crash or hang the GUI.
		remaining := uint64(pr.size - pr.offset)
		if header.Size > remaining {
			return fmt.Errorf("%w (an entry of %d bytes at offset %d, %d bytes left)", ErrArchiveIncomplete, header.Size, pr.offset, remaining)
		}
		contentSize := int64(header.Size) - 16

		switch header.Type {
		case PXAR_FILENAME:
			if err := flushSpecial(); err != nil {
				return err
			}
			if err := flushDir(); err != nil {
				return err
			}
			pendingMeta = nil
			if spanMode && len(pathStack) == 0 {
				topLevelNames++
				if topLevelNames > 1 {
					break walkLoop
				}
			}
			pr.skip(16)
			data, err := pr.read(contentSize)
			if err != nil {
				return fmt.Errorf("read filename: %w", err)
			}
			pendingName = string(bytes.TrimRight(data, "\x00"))

		case PXAR_ENTRY, PXAR_ENTRY_V1:
			pr.skip(16)
			data, err := pr.read(contentSize)
			if err != nil {
				return fmt.Errorf("read entry: %w", err)
			}
			mode, uid, gid, mtimeSecs, nanos := parseEntryFields(data)
			pendingMeta = &EntryMeta{Flags: entryFlagsField(data)}

			if mode&IFMT == IFDIR {
				// Directory entry. The first ENTRY in the archive is the root
				// (no preceding FILENAME) and is not emitted as its own entry.
				// Others are handed over once their records are read
				// (flushDir).
				if !rootSeen {
					rootSeen = true
				} else {
					pendingDir = &PXARTreeEntry{
						Path:    joinArchivePath(currentPath, pendingName),
						IsDir:   true,
						Mode:    uint32(mode),
						ModTime: int64(mtimeSecs), ModTimeSet: true,
						ModNanos: nanos,
						UID:      uid,
						GID:      gid,
					}
				}
				pendingName = ""
				hasPendingFile = false
			} else {
				// Regular file: defer emission until the matching PAYLOAD arrives.
				pendingFileMode = mode
				pendingFileMtime = mtimeSecs
				pendingUID, pendingGID, pendingNanos = uid, gid, nanos
				hasPendingFile = true
			}

		case PXAR_PAYLOAD:
			pr.skip(16)
			if pr.offset+contentSize > pr.size {
				return fmt.Errorf("read payload: %w", io.EOF)
			}
			if hasPendingFile {
				path := joinArchivePath(currentPath, pendingName)
				payload := io.NewSectionReader(pr.ra, pr.offset, contentSize)
				weight := pr.offset + contentSize - lastEmit
				lastEmit = pr.offset + contentSize
				if err := cb(PXARTreeEntry{
					Path:    path,
					IsDir:   false,
					Size:    uint64(contentSize),
					Mode:    uint32(pendingFileMode),
					ModTime: int64(pendingFileMtime), ModTimeSet: true,
					ModNanos: pendingNanos,
					UID:      pendingUID,
					GID:      pendingGID,
					Weight:   weight,
					Meta:     takeMeta(),
				}, payload); err != nil {
					return err
				}
				hasPendingFile = false
				pendingName = ""
			}
			pr.skip(contentSize)

		case PXAR_PAYLOAD_REF:
			pr.skip(16)
			data, err := pr.read(contentSize)
			if err != nil {
				return fmt.Errorf("read payload reference: %w", err)
			}
			if len(data) < 16 {
				return fmt.Errorf("payload reference too short (%d bytes) at offset %d", len(data), pr.offset)
			}
			if hasPendingFile {
				refOffset := binary.LittleEndian.Uint64(data[0:8])
				refSize := binary.LittleEndian.Uint64(data[8:16])
				var payload *io.SectionReader
				if !pr.metaOnly {
					payload, err = pr.payloadSection(refOffset, refSize)
					if err != nil {
						return fmt.Errorf("%s: %w", joinArchivePath(currentPath, pendingName), err)
					}
				}
				// Weight counts this entry's metadata bytes plus its content,
				// so progress still tracks the work done.
				weight := pr.offset - lastEmit + int64(refSize)
				lastEmit = pr.offset
				if err := cb(PXARTreeEntry{
					Path:    joinArchivePath(currentPath, pendingName),
					IsDir:   false,
					Size:    refSize,
					Mode:    uint32(pendingFileMode),
					ModTime: int64(pendingFileMtime), ModTimeSet: true,
					ModNanos: pendingNanos,
					UID:      pendingUID,
					GID:      pendingGID,
					Weight:   weight,

					PayloadOffset: refOffset,
					HasPayloadRef: true,
					Meta:          takeMeta(),
				}, payload); err != nil {
					return err
				}
				hasPendingFile = false
				pendingName = ""
			}

		case PXAR_SYMLINK:
			pr.skip(16)
			data, err := pr.read(contentSize)
			if err != nil {
				return fmt.Errorf("read symlink: %w", err)
			}
			if hasPendingFile && pendingFileMode&IFMT == IFLNK {
				weight := pr.offset - lastEmit
				lastEmit = pr.offset
				if err := cb(PXARTreeEntry{
					Path:    joinArchivePath(currentPath, pendingName),
					Mode:    uint32(pendingFileMode),
					ModTime: int64(pendingFileMtime), ModTimeSet: true,
					ModNanos:   pendingNanos,
					UID:        pendingUID,
					GID:        pendingGID,
					IsSymlink:  true,
					LinkTarget: string(bytes.TrimRight(data, "\x00")),
					Weight:     weight,
					Meta:       takeMeta(),
				}, nil); err != nil {
					return err
				}
				hasPendingFile = false
				pendingName = ""
			}

		case PXAR_XATTR, PXAR_ACL_USER, PXAR_ACL_GROUP, PXAR_ACL_GROUP_OBJ, PXAR_ACL_DEFAULT,
			PXAR_ACL_DEFAULT_USER, PXAR_ACL_DEFAULT_GROUP, PXAR_FCAPS, PXAR_QUOTA_PROJID:
			// The entry's metadata records (pxar_entrymeta.go).
			if contentSize > maxXattrLen {
				return fmt.Errorf("pxar metadata record of %d bytes at offset %d is too large", contentSize, pr.offset)
			}
			pr.skip(16)
			data, err := pr.read(contentSize)
			if err != nil {
				return fmt.Errorf("read metadata record: %w", err)
			}
			if pendingMeta != nil {
				if err := pendingMeta.parseRecord(header.Type, data); err != nil {
					return fmt.Errorf("%s: %w", joinArchivePath(currentPath, pendingName), err)
				}
			}

		case PXAR_HARDLINK:
			// FILENAME then HARDLINK, no ENTRY: the distance back to the
			// first name's FILENAME and that name's archive path (pxar
			// src/decoder/mod.rs, read_hardlink).
			if contentSize <= 8 || contentSize > 8+4096+1 {
				return fmt.Errorf("pxar hard link record of %d bytes at offset %d", contentSize, pr.offset)
			}
			pr.skip(16)
			data, err := pr.read(contentSize)
			if err != nil {
				return fmt.Errorf("read hard link: %w", err)
			}
			weight := pr.offset - lastEmit
			lastEmit = pr.offset
			if err := cb(PXARTreeEntry{
				Path:           joinArchivePath(currentPath, pendingName),
				IsHardlink:     true,
				HardlinkTarget: string(bytes.TrimRight(data[8:], "\x00")),
				Weight:         weight,
			}, nil); err != nil {
				return err
			}
			pendingName = ""
			hasPendingFile = false
			pendingMeta = nil

		case PXAR_DEVICE:
			if contentSize != 16 {
				return fmt.Errorf("pxar device record of %d bytes at offset %d", contentSize, pr.offset)
			}
			pr.skip(16)
			data, err := pr.read(contentSize)
			if err != nil {
				return fmt.Errorf("read device: %w", err)
			}
			if k := pendingFileMode & IFMT; hasPendingFile && (k == IFCHR || k == IFBLK) {
				weight := pr.offset - lastEmit
				lastEmit = pr.offset
				if err := cb(PXARTreeEntry{
					Path: joinArchivePath(currentPath, pendingName), Mode: uint32(pendingFileMode),
					ModTime: int64(pendingFileMtime), ModTimeSet: true, ModNanos: pendingNanos,
					UID: pendingUID, GID: pendingGID, Weight: weight, Meta: takeMeta(),
					Rdev: DevFromMajorMinor(binary.LittleEndian.Uint64(data[0:8]), binary.LittleEndian.Uint64(data[8:16])),
				}, nil); err != nil {
					return err
				}
				hasPendingFile = false
				pendingName = ""
			}

		case PXAR_GOODBYE:
			if err := flushSpecial(); err != nil {
				return err
			}
			if err := flushDir(); err != nil {
				return err
			}
			pendingMeta = nil
			if spanMode && len(pathStack) == 0 {
				// The parent directory's own GOODBYE: past the target.
				break walkLoop
			}
			pr.skip(int64(header.Size))
			if len(pathStack) > 0 {
				currentPath = pathStack[len(pathStack)-1]
				pathStack = pathStack[:len(pathStack)-1]
			} else {
				currentPath = ""
				rootClosed = true
			}

		default:
			// Records this reader does not use (the format version and
			// prelude of a split archive) are read past.
			pr.skip(int64(header.Size))
		}
	}
	if err := flushSpecial(); err != nil {
		return err
	}
	if err := flushDir(); err != nil {
		return err
	}
	if wholeArchive && rootSeen && !rootClosed {
		return fmt.Errorf("%w (it stops at offset %d of %d, before its last folder is closed)", ErrArchiveIncomplete, pr.offset, pr.size)
	}
	return nil
}

// ErrArchiveIncomplete: the archive ends before it should, so the backup is
// incomplete or damaged. Everything read before that point is still valid.
var ErrArchiveIncomplete = errors.New("the archive ends early, so this backup is incomplete or damaged")

// errBSTNotFound is returned internally when the GOODBYE binary-search-tree
// lookup can't find a requested child — either it genuinely doesn't exist,
// or something about the table didn't look as expected. Either way the
// caller (ResolveArchivePathBST's caller, walkSelective) falls back to a
// full linear walk() rather than treat this as fatal: this whole fast path
// is a pure optimization, never the only way to reach a file.
var errBSTNotFound = errors.New("pxar: entry not found via GOODBYE BST")

// siphashKey0/1 must match the exact keys WriteDir (pxar.go) hashes every
// filename with when building a directory's GOODBYE table — the BST search
// below only works if it's searching for the SAME hash the writer sorted by.
const (
	siphashKey0 = 0x83ac3f1cfbb450db
	siphashKey1 = 0xaa4f1b6879369fbd
)

// readGoodByeItem manually parses one 24-byte GoodByeItem (hash, offset, len,
// each a little-endian uint64, in that FIELD ORDER — see pxar.go's struct
// declaration) at an exact byte position. Deliberately not binary.Read on the
// struct: GoodByeItem's fields are unexported, and binary.Read needs to SET
// struct fields via reflection, which silently zeroes unexported ones
// regardless of caller package (binary.Write only needs to READ them, which
// has no such restriction — see WriteFile's own matching comment on
// PXARFileEntry for the same issue on the write... er, read side there).
func (pr *PXARReader) readGoodByeItem(pos int64) (hash, offset, length uint64, err error) {
	buf := make([]byte, 24)
	if _, err := pr.ra.ReadAt(buf, pos); err != nil {
		return 0, 0, 0, err
	}
	return binary.LittleEndian.Uint64(buf[0:8]),
		binary.LittleEndian.Uint64(buf[8:16]),
		binary.LittleEndian.Uint64(buf[16:24]),
		nil
}

// findChildSpan looks up name within the GOODBYE table of the directory
// whose content ends at spanEnd (spanEnd is always a directory's own
// exclusive end offset — see ResolveArchivePathBST), using the exact same
// balanced-BST array layout ca_make_bst (pxar.go) builds on write: a sorted
// array stored heap-style, root at index 0, children at 2i+1/2i+2, so a
// binary search by hash never needs to visit a sibling outside the search
// path. Returns [childStart, childEnd) — childStart is where the child's own
// FILENAME header begins, childEnd is the exclusive end of its entire span
// (its own content plus, if it's a directory, its own trailing GOODBYE
// table) — both computed the same way WriteDir itself tracks them on write.
func (pr *PXARReader) findChildSpan(spanEnd int64, name string) (childStart, childEnd int64, err error) {
	// The trailer is always the LAST 24 bytes of a directory's GOODBYE table,
	// and that table is always the last thing written within the directory's
	// own span — so it's always the 24 bytes immediately before spanEnd.
	trailerHash, _, goodbyeLen, err := pr.readGoodByeItem(spanEnd - 24)
	if err != nil {
		return 0, 0, fmt.Errorf("read trailer: %w", err)
	}
	if trailerHash != PXAR_GOODBYE_TAIL_MARKER {
		return 0, 0, fmt.Errorf("%w: no GOODBYE trailer at expected position", errBSTNotFound)
	}
	goodbyeHeaderPos := spanEnd - int64(goodbyeLen)
	if goodbyeHeaderPos < 0 {
		return 0, 0, fmt.Errorf("%w: GOODBYE header position negative", errBSTNotFound)
	}

	entryCount := (int64(goodbyeLen)-16)/24 - 1 // total entries minus the trailer itself
	if entryCount < 0 {
		return 0, 0, fmt.Errorf("%w: negative entry count", errBSTNotFound)
	}
	tableStart := goodbyeHeaderPos + 16 // past the 16-byte PXAR_GOODBYE header

	target := siphash.Hash(siphashKey0, siphashKey1, []byte(name))

	i := int64(0)
	for i < entryCount {
		itemPos := tableStart + i*24
		itemHash, itemOffset, itemLen, err := pr.readGoodByeItem(itemPos)
		if err != nil {
			return 0, 0, fmt.Errorf("read BST entry %d: %w", i, err)
		}
		switch {
		case target == itemHash:
			start := goodbyeHeaderPos - int64(itemOffset)
			return start, start + int64(itemLen), nil
		case target < itemHash:
			i = i*2 + 1
		default:
			i = i*2 + 2
		}
	}
	return 0, 0, fmt.Errorf("%w: %q", errBSTNotFound, name)
}

// ResolveArchivePathBST resolves an archive-relative path (forward slashes,
// no leading slash — same convention as PXARTreeEntry.Path) to its byte span
// using ONLY GOODBYE-table binary searches, one per path component — never
// visiting a sibling file/directory that isn't on the direct path to the
// target. Returns the target's own [start, end) span and the archive path of
// its PARENT (for walkRange's initialPath, so entries found while walking the
// target's own subtree compose correct full paths). Any failure (not found,
// or anything about a GOODBYE table not matching the expected shape) returns
// errBSTNotFound-wrapped — always meant to be a "fall back to the proven
// linear walk" signal, never a hard error surfaced to the user.
func (pr *PXARReader) ResolveArchivePathBST(path string) (targetStart, targetEnd int64, parentPath string, err error) {
	path = strings.Trim(path, "/")
	if path == "" {
		return 0, 0, "", fmt.Errorf("%w: empty path", errBSTNotFound)
	}
	components := strings.Split(path, "/")

	spanEnd := pr.size
	for idx, comp := range components {
		start, end, ferr := pr.findChildSpan(spanEnd, comp)
		if ferr != nil {
			return 0, 0, "", ferr
		}
		if idx == len(components)-1 {
			return start, end, strings.Join(components[:idx], "/"), nil
		}
		spanEnd = end
	}
	// unreachable (components is non-empty)
	return 0, 0, "", errBSTNotFound
}

// parseEntryFields reads a PXAR_ENTRY payload by byte offset. binary.Read on
// struct pointers is avoided because PXARFileEntry/MTime have unexported
// fields that reflect.Value cannot Set, which silently zeroes mtime.
// Layout: mode(u64) | flags(u64) | uid(u32) | gid(u32) | mtime.secs(u64) |
// mtime.nanos(u32) | mtime.padding(u32) = 40 bytes.
func parseEntryFields(data []byte) (mode uint64, uid, gid uint32, mtimeSecs uint64, nanos uint32) {
	mode, uid, gid, mtimeSecs, nanos = parseEntryFieldsOnly(data)
	return
}

// entryFlagsField is the ENTRY's flags (file attributes), at bytes 8 to 16.
func entryFlagsField(data []byte) uint64 {
	if len(data) >= 16 {
		return binary.LittleEndian.Uint64(data[8:16])
	}
	return 0
}

// metaAfter reads the metadata records that follow an ENTRY ending at off,
// up to the first record of another kind, without moving the walk cursor.
func (pr *PXARReader) metaAfter(off int64, flags uint64) *EntryMeta {
	m := &EntryMeta{Flags: flags}
	var raw [16]byte
	for off+16 <= pr.size {
		if _, err := pr.ra.ReadAt(raw[:], off); err != nil {
			break
		}
		typ := binary.LittleEndian.Uint64(raw[0:8])
		size := binary.LittleEndian.Uint64(raw[8:16])
		if !isMetaRecord(typ) || size < 16 || size-16 > maxXattrLen || size > uint64(pr.size-off) {
			break
		}
		data := make([]byte, size-16)
		if _, err := pr.ra.ReadAt(data, off+16); err != nil {
			break
		}
		if m.parseRecord(typ, data) != nil {
			break
		}
		off += int64(size)
	}
	if m.IsZero() {
		return nil
	}
	return m
}

func parseEntryFieldsOnly(data []byte) (mode uint64, uid, gid uint32, mtimeSecs uint64, nanos uint32) {
	if len(data) >= 32 {
		mode = binary.LittleEndian.Uint64(data[0:8])
		mtimeSecs = binary.LittleEndian.Uint64(data[24:32])
	}
	if len(data) >= 36 {
		uid = binary.LittleEndian.Uint32(data[16:20])
		gid = binary.LittleEndian.Uint32(data[20:24])
		nanos = binary.LittleEndian.Uint32(data[32:36])
	}
	return mode, uid, gid, mtimeSecs, nanos
}

// folderEntryAt reads the folder whose span starts at start (its FILENAME
// record, then its ENTRY) as the walk would emit it, with path as its archive
// path. It does not move the walk cursor.
func (pr *PXARReader) folderEntryAt(start int64, path string) (PXARTreeEntry, error) {
	var raw [16]byte
	off := start
	for _, want := range []uint64{PXAR_FILENAME, PXAR_ENTRY} {
		if off+16 > pr.size {
			return PXARTreeEntry{}, fmt.Errorf("%w: %s: record past the end", errBSTNotFound, path)
		}
		if _, err := pr.ra.ReadAt(raw[:], off); err != nil {
			return PXARTreeEntry{}, err
		}
		typ := binary.LittleEndian.Uint64(raw[0:8])
		size := binary.LittleEndian.Uint64(raw[8:16])
		if size < 16 || size > uint64(pr.size-off) {
			return PXARTreeEntry{}, fmt.Errorf("%w: %s: bad record size", errBSTNotFound, path)
		}
		if typ != want && !(want == PXAR_ENTRY && typ == PXAR_ENTRY_V1) {
			return PXARTreeEntry{}, fmt.Errorf("%w: %s: unexpected record", errBSTNotFound, path)
		}
		if want == PXAR_ENTRY {
			data := make([]byte, size-16)
			if _, err := pr.ra.ReadAt(data, off+16); err != nil {
				return PXARTreeEntry{}, err
			}
			mode, uid, gid, secs, nanos := parseEntryFields(data)
			if mode&IFMT != IFDIR {
				return PXARTreeEntry{}, fmt.Errorf("%w: %s is not a folder", errBSTNotFound, path)
			}
			return PXARTreeEntry{
				Path: path, IsDir: true, Mode: uint32(mode),
				ModTime: int64(secs), ModTimeSet: true, ModNanos: nanos, UID: uid, GID: gid,
				Meta: pr.metaAfter(off+int64(size), entryFlagsField(data)),
			}, nil
		}
		off += int64(size)
	}
	return PXARTreeEntry{}, errBSTNotFound // unreachable
}

// mergeRanges sorts [start,end) ranges and joins overlapping or touching ones.
func mergeRanges(in [][2]int64) [][2]int64 {
	if len(in) == 0 {
		return nil
	}
	sort.Slice(in, func(i, j int) bool { return in[i][0] < in[j][0] })
	out := [][2]int64{in[0]}
	for _, r := range in[1:] {
		last := &out[len(out)-1]
		if r[0] <= last[1] {
			if r[1] > last[1] {
				last[1] = r[1]
			}
			continue
		}
		out = append(out, r)
	}
	return out
}

// joinArchivePath joins archive paths with forward slashes, never producing
// a leading or duplicate slash.
func joinArchivePath(parent, child string) string {
	if parent == "" {
		return child
	}
	if child == "" {
		return parent
	}
	return parent + "/" + child
}

// ReadVirtualFile returns the payload of a file located at the archive root,
// matched by its exact name (e.g. ".proxmox_backup_client_meta.json"). Returns
// os.ErrNotExist if no such root-level file is present.
//
// Only root-level entries are considered — nested files of the same name are
// ignored. This matches how the writer injects sidecar files (always at root).
// Sidecar files are small, so reading the payload fully into memory is fine.
func (pr *PXARReader) ReadVirtualFile(name string) ([]byte, error) {
	var found []byte
	stopErr := errors.New("pxar: virtual file found")
	// Only the matching file's content is read, so a split archive's payload
	// headers are checked on that read, not for every file passed on the way
	// (an archive without the sidecar would otherwise fetch its whole payload).
	prevLazy := pr.lazyPayload
	pr.lazyPayload = true
	defer func() { pr.lazyPayload = prevLazy }()
	err := pr.walk(func(e PXARTreeEntry, payload *io.SectionReader) error {
		if e.IsDir || e.IsSymlink || payload == nil {
			return nil
		}
		// Root-level files have no slash in their archive path.
		if strings.Contains(e.Path, "/") {
			return nil
		}
		if e.Path == name {
			data, rerr := io.ReadAll(payload)
			if rerr != nil {
				return rerr
			}
			found = data
			return stopErr
		}
		return nil
	})
	if err != nil && !errors.Is(err, stopErr) {
		return nil, err
	}
	if found == nil {
		return nil, os.ErrNotExist
	}
	return found, nil
}

// ListEntries returns all files and directories in the archive without extracting
// any payload. Useful for displaying a navigable tree before restore.
func (pr *PXARReader) ListEntries() ([]PXARTreeEntry, error) {
	entries := make([]PXARTreeEntry, 0, 256)
	err := pr.walk(func(e PXARTreeEntry, _ *io.SectionReader) error {
		entries = append(entries, e)
		return nil
	})
	return entries, err
}

// ListEntriesLazy is ListEntries for a caller that reads no file content (the
// browse tree): a split archive's PXAR_PAYLOAD headers are not checked, so the
// payload stream is not read at all and a listing needs only the small
// metadata stream. ListEntries checks one header per file, which on a payload
// stream held in chunks downloads most of it (a listing of a 100 MB split
// snapshot fetched all 90 of its chunks). A reference outside the payload
// stream still fails here; one that points at a wrong header fails when that
// file is read, never returning wrong bytes. Same as ListEntries for a
// classic archive.
func (pr *PXARReader) ListEntriesLazy() ([]PXARTreeEntry, error) {
	entries := make([]PXARTreeEntry, 0, 256)
	err := pr.EachEntryLazy(func(e PXARTreeEntry) error {
		entries = append(entries, e)
		return nil
	})
	return entries, err
}

// EachEntryLazy hands the entries of ListEntriesLazy to fn one at a time, each
// folder followed by what is in it, without keeping them: a list of millions
// takes gigabytes (issue #180). An error of fn's stops it and is returned.
func (pr *PXARReader) EachEntryLazy(fn func(PXARTreeEntry) error) error {
	prevLazy := pr.lazyPayload
	pr.lazyPayload = true
	defer func() { pr.lazyPayload = prevLazy }()
	return pr.walk(func(e PXARTreeEntry, _ *io.SectionReader) error { return fn(e) })
}

// PathRewriter maps an archive-relative path (forward slash) to a filesystem
// path on the target host. Returning an empty string skips the entry silently
// — useful when a rewriter wants to drop entries outside the selection root in
// flat mode.
type PathRewriter func(archivePath string) string

// ExtractAll extracts the entire PXAR archive to destDir.
func (pr *PXARReader) ExtractAll(destDir string) ([]PXARExtractedFile, error) {
	return pr.ExtractFiltered(destDir, nil, false)
}

// ExtractFiltered extracts entries whose archive path matches one of includePaths
// to destDir, preserving the archive's directory layout below destDir.
//
// Equivalent to ExtractWithRewriter using the default "dest + archive_path"
// rewriter. Kept for backward compatibility — new callers should use
// ExtractWithRewriter directly when they need in-place or flat restores.
func (pr *PXARReader) ExtractFiltered(destDir string, includePaths []string, overwrite bool) ([]PXARExtractedFile, error) {
	rewriter := func(archivePath string) string {
		return filepath.Join(destDir, filepath.FromSlash(archivePath))
	}
	return pr.ExtractWithRewriter(rewriter, includePaths, overwrite)
}

// ExtractWithRewriter walks the archive once, runs include filtering, and for
// each matching entry asks the rewriter where to write it on disk. A rewriter
// returning "" tells the walker to drop that entry without recording a skip.
//
// File payloads are streamed straight from the archive to the destination file
// (io.Copy), so even multi-GB files restore with bounded memory.
//
// All filesystem decisions (mkdir parent, overwrite, mode bits, mtime) are
// centralized here so each restore mode only has to express its path policy.
func (pr *PXARReader) ExtractWithRewriter(rewriter PathRewriter, includePaths []string, overwrite bool) ([]PXARExtractedFile, error) {
	return sliceOfList(pr.ExtractList(rewriter, includePaths, overwrite))
}

// ExtractList is ExtractWithRewriter keeping its results in an ExtractedList,
// which a large restore keeps on disk rather than in memory (issue #180). The
// caller closes it when the restore is done with it. The list is returned
// with an error too (what was written before it), nil only when nothing was
// started.
func (pr *PXARReader) ExtractList(rewriter PathRewriter, includePaths []string, overwrite bool) (*ExtractedList, error) {
	res, err := pr.extractWithRewriter(rewriter, includePaths, overwrite)
	pr.settleUnlocks(res, err)
	pr.settleFlagUnlocks(res, err)
	if err == nil && res != nil {
		err = res.Err()
	}
	return res, err
}

// sliceOfList returns an extraction's list as a slice, for the callers that
// take one: the list's own records while it is in memory, a copy read from
// disk otherwise (and the file freed). A slice cannot carry the folders whose
// protective flags the extraction cleared (ExtractedList.relocks), so they
// get them back now, before the restore's last pass.
func sliceOfList(l *ExtractedList, err error) ([]PXARExtractedFile, error) {
	if l == nil {
		return nil, err
	}
	l.relockFolders()
	s, serr := l.Slice()
	if l.OnDisk() {
		_ = l.Close()
	}
	if err == nil {
		err = serr
	}
	return s, err
}

func (pr *PXARReader) extractWithRewriter(rewriter PathRewriter, includePaths []string, overwrite bool) (*ExtractedList, error) {
	if rewriter == nil {
		return nil, fmt.Errorf("path rewriter required")
	}
	includes := NormalizeIncludes(includePaths)
	sel := pr.selectionOf(includes)
	defer pr.readAheadFor(includes)()
	extracted := NewExtractedList()
	// The guard goes with the list, for the passes after (WithPlaceGuard).
	extracted.guard = pr.placeGuard
	var links []pendingHardlink // hard links, made once every file is written

	extractEntry := func(e PXARTreeEntry, payload *io.SectionReader) error {
		if !sel.matches(e.Path) {
			return nil
		}

		// Zip-slip guard: refuse any entry whose name could escape the restore
		// root once joined (absolute, drive-rooted, UNC, or containing "..").
		// rewriter(root + cleanRelative) cannot escape root, so validating the
		// entry path here protects all restore modes uniformly.
		if isUnsafeArchivePath(e.Path) {
			extracted.Append(PXARExtractedFile{
				Path: e.Path, IsDir: e.IsDir,
				Skipped: true, Ext: &PXARFileExtras{SkipReason: "unsafe archive path refused (possible traversal)"},
			})
			return nil
		}

		fullPath := rewriter(e.Path)
		if fullPath == "" {
			// Rewriter chose to drop this entry (e.g. ancestor of the flat
			// selection root). Not a skip — just not visible at the target.
			return nil
		}

		if why := pr.linkInPath(e, fullPath); why != "" {
			extracted.Append(PXARExtractedFile{
				Path: fullPath, IsDir: e.IsDir,
				Skipped: true, Ext: &PXARFileExtras{SkipReason: why},
			})
			return nil
		}
		if e.IsHardlink {
			links = append(links, pendingHardlink{e: e, fullPath: fullPath})
			return nil
		}
		if e.IsSpecial() {
			extracted.Append(pr.extractSpecial(e, fullPath, overwrite))
			return nil
		}
		if e.IsSymlink {
			if deferWindowsLinks {
				pr.pendingLinks = append(pr.pendingLinks, pendingLink{e, fullPath, overwrite})
				return nil
			}
			extracted.Append(pr.extractSymlink(e, fullPath, overwrite))
			return nil
		}

		// osp is fullPath as Windows must be given it: a name it takes for a
		// device (com1, nul.txt) is only reached in the \\?\ form. Messages
		// and the results keep fullPath.
		osp := OSPath(fullPath)

		if why := pr.shortNameInWay(e.Path, fullPath); why != "" {
			extracted.Append(PXARExtractedFile{
				Path: fullPath, Size: e.Size, IsDir: e.IsDir,
				Skipped: true, Ext: &PXARFileExtras{SkipReason: why},
			})
			return nil
		}
		if e.IsDir {
			existed, keepTime := pr.folderBefore(e.Path, fullPath, sel, overwrite)
			if err := pr.writableDir(osp); err != nil {
				extracted.Append(PXARExtractedFile{
					Path: fullPath, IsDir: true,
					Skipped: true, Ext: &PXARFileExtras{SkipReason: fmt.Sprintf("mkdir: %v", err)},
				})
				return nil
			}
			syno := pr.keepACLDir(e.Path, e.Mode, fullPath, existed)
			extracted.Append(PXARExtractedFile{
				Path: fullPath, ArchivePath: e.Path, IsDir: true,
				Mode: os.FileMode(e.Mode & 0777), ModTime: e.ModTime, ModNanos: e.ModNanos, ModTimeSet: e.ModTimeSet,
				RawMode: e.Mode, UID: e.UID, GID: e.GID, KeepOwnTime: keepTime, Existed: existed, FixedPerms: pr.fixedFileMode != 0,
				Meta: e.Meta, MetaOpts: pr.metaOpts, KeepACLMode: syno.keep, SynoClosed: syno.closed,
				Ext: extrasOf(PXARFileExtras{DirNote: pr.initDir(e.Path, fullPath), MetaNotes: syno.notes}),
			})
			return nil
		}

		// File: ensure parent dir exists (a parent might not have been
		// emitted yet if the user selected a deep path directly).
		if err := pr.writableDir(filepath.Dir(osp)); err != nil {
			extracted.Append(PXARExtractedFile{
				Path: fullPath, Size: e.Size,
				Skipped: true, Ext: &PXARFileExtras{SkipReason: fmt.Sprintf("mkdir parent: %v", err)},
			})
			return nil
		}

		if why, expected := pr.inTheWay(e.Path, fullPath, overwrite); why != "" {
			extracted.Append(PXARExtractedFile{
				Path: fullPath, Size: e.Size,
				Skipped: true, Expected: expected, Ext: &PXARFileExtras{SkipReason: why},
			})
			return nil
		}
		pr.noteCaseName(fullPath)

		// Write to a sibling temp file then atomically rename into place. The
		// existing target stays intact until the new content is fully written —
		// critical for in-place restore, where a mid-copy failure must not leave
		// the original truncated. os.Rename replaces the target on both Unix and
		// Windows (MOVEFILE_REPLACE_EXISTING).
		//
		// Use a RANDOM, exclusive temp name via os.CreateTemp (which opens with
		// O_EXCL) instead of the predictable "<file>.proxmox-part" opened with
		// O_TRUNC: a local attacker could otherwise pre-create/guess that path
		// (v2-H-08). NOTE: a symlink/reparse point in the destination's PARENT chain
		// can still redirect the write — confining the parent chain (no-follow /
		// Windows reparse handling) is a separate hardening. The place guard
		// is asked again here and before the rename (placeAgain), which
		// narrows that window to one entry.
		if why := pr.placeAgain(fullPath); why != "" {
			extracted.Append(PXARExtractedFile{
				Path: fullPath, Size: e.Size,
				Skipped: true, Ext: &PXARFileExtras{SkipReason: why},
			})
			return nil
		}
		fsStart := time.Now()
		out, err := createPartFile(filepath.Dir(osp), PartTempPattern(filepath.Base(fullPath)), &pr.flagUnlocks)
		pr.fsOverheadNanos.Add(int64(time.Since(fsStart)))
		if err != nil {
			extracted.Append(PXARExtractedFile{
				Path: fullPath, Size: e.Size,
				Skipped: true, Ext: &PXARFileExtras{SkipReason: fmt.Sprintf("open: %v", err)},
			})
			return nil
		}
		tmpPath := out.Name()
		notes := pr.beforeContent(out, e)
		syno := pr.keepACLMode(e.Path, e.Mode, fullPath)
		keepACL := syno.keep
		notes = append(notes, syno.notes...)
		placed := e // what it is given: closed, 000 whatever its recorded mode
		if syno.closed {
			placed.Mode = synoClosedMode(e.Mode)
		}
		if !keepACL {
			_ = out.Chmod(pr.fileModeFor(placed.Mode))
		}
		copyStart := time.Now()
		dst, finish, rawEFS := pr.contentOut(out, e, payload)
		sum, copyErr := pr.copyPayload(dst, payload)
		if copyErr == nil {
			copyErr = finish()
		}
		pr.copyNanos.Add(int64(time.Since(copyStart)))
		fsStart = time.Now()
		closeErr := out.Close()
		pr.fsOverheadNanos.Add(int64(time.Since(fsStart)))
		if copyErr != nil {
			_ = os.Remove(tmpPath)
			extracted.Append(PXARExtractedFile{
				Path: fullPath, Size: e.Size,
				Skipped: true, Ext: &PXARFileExtras{SkipReason: fmt.Sprintf("write: %v", copyErr)},
			})
			return nil
		}
		if closeErr != nil {
			_ = os.Remove(tmpPath)
			extracted.Append(PXARExtractedFile{
				Path: fullPath, Size: e.Size,
				Skipped: true, Ext: &PXARFileExtras{SkipReason: fmt.Sprintf("close: %v", closeErr)},
			})
			return nil
		}
		if why := pr.placeAgain(fullPath); why != "" {
			_ = os.Remove(tmpPath)
			extracted.Append(PXARExtractedFile{
				Path: fullPath, Size: e.Size,
				Skipped: true, Ext: &PXARFileExtras{SkipReason: why},
			})
			return nil
		}
		fsStart = time.Now()
		timed := pr.timeBeforePlacing(rawEFS, tmpPath, e)
		pl, renErr := pr.placeFile(rawEFS, tmpPath, osp, fullPath)
		pr.fsOverheadNanos.Add(int64(time.Since(fsStart)))
		if renErr != nil {
			_ = os.Remove(tmpPath)
			extracted.Append(PXARExtractedFile{
				Path: fullPath, Size: e.Size,
				Skipped: true, Ext: &PXARFileExtras{SkipReason: fmt.Sprintf("rename: %v", renErr)},
			})
			return nil
		}
		osp = pl.osp
		pr.placedModeOwner(osp, placed, keepACL)
		notes = append(notes, applyEntrySecurity(osp, e.Meta, pr.metaOpts)...)
		if !timed {
			fsStart = time.Now()
			notes = append(notes, pr.setFileTime(osp, e)...)
			pr.fsOverheadNanos.Add(int64(time.Since(fsStart)))
		}
		res := PXARExtractedFile{
			Path: pl.path, ArchivePath: e.Path, Size: e.Size,
			Mode: os.FileMode(e.Mode & 0777), ModTime: e.ModTime, ModNanos: e.ModNanos, ModTimeSet: e.ModTimeSet,
			RawMode: e.Mode, UID: e.UID, GID: e.GID,
			Meta: e.Meta, MetaOpts: pr.metaOpts, KeepACLMode: keepACL, SynoClosed: syno.closed,
			Ext: extrasOf(PXARFileExtras{SHA256: sum, MetaNotes: notes, EFS: pl.efs, EFSNote: pl.note}),
		}
		if pl.efs == EFSSaved {
			res.ArchivePath = "" // a saved export gets none of the file's recorded details
		}
		extracted.Append(res)
		return nil
	}

	// Every entry the walker hands over counts as done once extractEntry has
	// dealt with it (written, created or skipped), so progress reaches 100%
	// only when the last file is on disk.
	cb := func(e PXARTreeEntry, payload *io.SectionReader) error {
		matched := sel.matches(e.Path)
		if pr.onFile != nil && !e.IsDir && matched {
			pr.onFile(e.Path)
		}
		e.UID, e.GID = pr.ownerMap.Apply(e.UID, e.GID)
		if err := extractEntry(e, payload); err != nil {
			return err
		}
		pr.entryDone(pr.progressWeight(e, matched))
		return nil
	}

	// Payload headers are checked when a selected file is read, not as the
	// walk passes each file (see the lazyPayload field).
	prevLazy := pr.lazyPayload
	pr.lazyPayload = true
	defer func() { pr.lazyPayload = prevLazy }()

	// Fast path: every selection resolved directly via the archive's own
	// GOODBYE binary-search-tree index (ResolveArchivePathBST) and only those
	// subtrees walked, instead of linearly scanning every entry — see that
	// function's doc comment for why this is safe (it only ever trusts a
	// GOODBYE table shape it has actually verified) and pxar.go's ca_make_bst
	// for the index format this relies on. ANY failure (not found, unexpected
	// shape, I/O error) falls back to the proven full walk — this is a pure
	// optimization, never the only way a restore can succeed. A span walk
	// that fails partway restarts clean rather than return a partial,
	// possibly-confusing result.
	top := pr.noteTopFolder(rewriter, sel, overwrite)
	pr.replaceThere, pr.written = overwrite, nil
	pr.pendingLinks = nil
	pr.forgetNames()
	err := pr.walkIncludes(cb, includes, func() {
		pr.noteWritten(extracted)
		extracted.Reset()
		links = nil
		pr.pendingLinks = nil
		pr.forgetNames()
		pr.doneBytes.Store(0)
	})
	if err == nil {
		pr.makeHardlinks(links, extracted, overwrite)
		for _, f := range pr.createPendingLinks() {
			extracted.Append(f)
		}
		pr.followReads(true) // one record at the archive's start, nothing after it
		top.append(pr, extracted)
	}
	pr.pendingLinks = nil
	pr.forgetNames()
	return extracted, err
}

// pendingHardlink is a hard link found by the walk, made after the files.
type pendingHardlink struct {
	e        PXARTreeEntry
	fullPath string
}

// makeHardlinks makes the restore's hard links once every file is written,
// each to the restored file it is another name of (official: extract.rs
// extract_hardlink, linkat to the target's restored path). A link whose file
// is not part of the restore (not selected, or not restored) is not made and
// counts as failed: the official client stops the restore with an error
// there; this one reports it and goes on with the rest.
func (pr *PXARReader) makeHardlinks(links []pendingHardlink, extracted *ExtractedList, overwrite bool) {
	if len(links) == 0 {
		return
	}
	// The restored files the links are other names of: only those are kept,
	// not every file written.
	targets := make(map[string]bool, len(links))
	for _, l := range links {
		targets[l.e.HardlinkTarget] = true
	}
	written := make(map[string]PXARExtractedFile)
	readErr := extracted.Each(func(i int, f *PXARExtractedFile) bool {
		if targets[f.ArchivePath] && !f.Skipped && !f.IsDir && f.ArchivePath != "" && f.Mode&os.ModeSymlink == 0 && f.HardlinkTo() == "" && f.RawMode&uint32(IFMT) != uint32(IFIFO) {
			written[f.ArchivePath] = *f
			// What is done to a folder its other name is in reaches the file
			// too, so its attributes are always looked at in the last pass.
			extracted.flags.never(i)
		}
		return true
	})
	for _, l := range links {
		fail := func(reason string, expected bool) {
			extracted.Append(PXARExtractedFile{Path: l.fullPath, Skipped: true, Expected: expected, Ext: &PXARFileExtras{SkipReason: reason}})
		}
		osp := OSPath(l.fullPath)
		if why := pr.linkInPath(l.e, l.fullPath); why != "" { // also one after it in the archive
			fail(why, false)
			continue
		}
		if why := pr.shortNameInWay(l.e.Path, l.fullPath); why != "" {
			fail(why, false)
			continue
		}
		replace := false
		if fi, err := os.Lstat(osp); err == nil {
			// Never in the place of a file this restore just wrote.
			if why, expected := pr.inTheWay(l.e.Path, l.fullPath, overwrite); why != "" {
				fail(why, expected)
				continue
			}
			if fi.IsDir() {
				fail("a directory already exists at the hard link's path", false)
				continue
			}
			replace = true
		}
		t, ok := written[l.e.HardlinkTarget]
		if readErr != nil {
			fail(fmt.Sprintf("hard link not made: %v", readErr), false)
			continue
		}
		if !ok || isUnsafeArchivePath(l.e.HardlinkTarget) {
			fail(fmt.Sprintf("hard link not made: the file it is another name of, %s, is not part of this restore", l.e.HardlinkTarget), false)
			continue
		}
		if err := pr.writableDir(filepath.Dir(osp)); err != nil {
			fail(fmt.Sprintf("mkdir parent: %v", err), false)
			continue
		}
		// Asked again right before, for both names: a folder on the way to
		// either may have been swapped for a link since they were written.
		if why := pr.placeAgain(l.fullPath); why != "" {
			fail(why, false)
			continue
		}
		if why := pr.placeAgain(t.Path); why != "" {
			fail("hard link not made: "+why, false)
			continue
		}
		mk := func() error { return os.Link(OSPath(t.Path), osp) }
		if replace {
			link := mk
			mk = func() error { return ReplaceWith(osp, link) }
		}
		if err := mk(); err != nil {
			fail(fmt.Sprintf("hard link: %v", err), false)
			continue
		}
		pr.noteCaseName(l.fullPath)
		extracted.Append(PXARExtractedFile{
			Path: l.fullPath, ArchivePath: l.e.Path, Size: t.Size, Mode: t.Mode, RawMode: t.RawMode,
			UID: t.UID, GID: t.GID, ModTime: t.ModTime, ModNanos: t.ModNanos, ModTimeSet: t.ModTimeSet,
			Ext: &PXARFileExtras{HardlinkTo: t.Path},
		})
	}
}

// ArchiveTopPath is the ArchivePath of the archive's own top folder, the name
// the metadata collectors record it under.
const ArchiveTopPath = "."

// topFolder is the restore's top folder (where the archive's own root goes),
// as it was before the restore.
type topFolder struct {
	path     string
	existed  bool
	keepTime bool
}

// noteTopFolder records, before anything is written, where the archive's
// root goes and whether that folder was already there.
func (pr *PXARReader) noteTopFolder(rewriter PathRewriter, sel *pathSelection, overwrite bool) topFolder {
	top := rewriter("")
	if top == "" {
		return topFolder{}
	}
	_, err := os.Lstat(OSPath(top))
	pr.synoTopFolder(top, err == nil)
	return topFolder{path: top, existed: err == nil, keepTime: folderKeepsOwnTime("", top, sel, overwrite)}
}

// append adds the top folder to extracted with the archive root's recorded
// mode, owner and time, so the restore finishes it like any other folder
// (FinishDirs, the folder times pass). Only a top folder the restore
// created: one that was there before (the original folder of an in-place
// restore, the destination someone chose) is never touched. Before this, a
// restore into a new folder left it 0755, owned by the restoring account
// and timed now, whatever the backup recorded.
func (t topFolder) append(pr *PXARReader, extracted *ExtractedList) {
	// Only on Windows, where a restore is checked against the source down to
	// the folder times; elsewhere an existing top folder is left as it is.
	if t.path == "" || (t.existed && (t.keepTime || runtime.GOOS != "windows")) {
		return
	}
	if fi, err := os.Lstat(OSPath(t.path)); err != nil || !fi.IsDir() {
		return
	}
	root, ok := pr.rootEntry()
	if !ok {
		return
	}
	if t.existed {
		// A folder that was there and may be overwritten (the original folder
		// of an in-place restore): only its times are put back, last. Its mode,
		// owner and permissions are what they were.
		extracted.Append(PXARExtractedFile{
			Path: t.path, ArchivePath: ArchiveTopPath, IsDir: true, Existed: true, TimesOnly: true,
			Mode: os.FileMode(root.Mode & 0o777), ModTime: root.ModTime, ModNanos: root.ModNanos, ModTimeSet: root.ModTimeSet,
			FixedPerms: true,
		})
		return
	}
	root.UID, root.GID = pr.ownerMap.Apply(root.UID, root.GID)
	syno := pr.keepACLDir(ArchiveTopPath, root.Mode, t.path, false)
	extracted.Append(PXARExtractedFile{
		Path: t.path, ArchivePath: ArchiveTopPath, IsDir: true,
		Mode: os.FileMode(root.Mode & 0o777), ModTime: root.ModTime, ModNanos: root.ModNanos, ModTimeSet: root.ModTimeSet,
		RawMode: root.Mode, UID: root.UID, GID: root.GID, KeepOwnTime: t.keepTime, FixedPerms: pr.fixedFileMode != 0,
		Meta: root.Meta, MetaOpts: pr.metaOpts, KeepACLMode: syno.keep, SynoClosed: syno.closed,
		Ext: extrasOf(PXARFileExtras{MetaNotes: syno.notes}),
	})
}

// rootEntry reads the archive's own top folder entry (the first ENTRY, after
// any format records).
func (pr *PXARReader) rootEntry() (PXARTreeEntry, bool) {
	var raw [16]byte
	off := int64(0)
	for i := 0; i < 8 && off+16 <= pr.size; i++ {
		if _, err := pr.ra.ReadAt(raw[:], off); err != nil {
			return PXARTreeEntry{}, false
		}
		typ := binary.LittleEndian.Uint64(raw[0:8])
		size := binary.LittleEndian.Uint64(raw[8:16])
		if size < 16 || size > uint64(pr.size-off) {
			return PXARTreeEntry{}, false
		}
		if typ == PXAR_ENTRY || typ == PXAR_ENTRY_V1 {
			data := make([]byte, size-16)
			if _, err := pr.ra.ReadAt(data, off+16); err != nil {
				return PXARTreeEntry{}, false
			}
			mode, uid, gid, secs, nanos := parseEntryFields(data)
			if mode&IFMT != IFDIR {
				return PXARTreeEntry{}, false
			}
			return PXARTreeEntry{IsDir: true, Mode: uint32(mode), UID: uid, GID: gid,
				ModTime: int64(secs), ModTimeSet: true, ModNanos: nanos,
				Meta: pr.metaAfter(off+int64(size), entryFlagsField(data))}, true
		}
		off += int64(size)
	}
	return PXARTreeEntry{}, false
}

// ExtractWithRewriterParallel is ExtractWithRewriter's opt-in, experimental
// twin (added 2026-09-23 — see Config.ParallelRestore): same semantics, same
// zip-slip/overwrite/include rules, but each file's slow per-file filesystem
// work (CreateTemp/Copy/Close/Rename/Chtimes — measured as the dominant cost
// once chunk-fetch prefetch made network no longer the bottleneck) runs on a
// bounded worker pool instead of one file at a time.
//
// NOT confirmed to actually be faster: a real test on the test VM (2 vCPUs,
// virtualized storage) measured 28s wall-clock for this path vs 22s for the
// sequential one on the same archive — slower, not faster, most likely
// filesystem/lock contention from concurrent CreateTemp/Rename/Chtimes
// outweighing the parallelism gain on that specific environment. This is
// exactly why the setting defaults to off and exists as an opt-in rather
// than replacing the sequential path: it may help on different hardware
// (more cores, faster/non-virtualized storage) but should not be assumed to
// help in general.
//
// This is safe because each file's payload is an independent io.SectionReader
// over the archive's underlying io.ReaderAt (see the PXAR_PAYLOAD case in
// walk) — reading it later, from a different goroutine, doesn't depend on the
// walk's own position. When that underlying reader is a DIDXReaderAt (the
// restore path), concurrent ReadAt calls are already safe by design (the
// inflight map coalesces concurrent requests for the same chunk — see
// TestDIDXReaderAt_ConcurrentReadersCoalesce).
//
// Deliberately NOT sharing code with ExtractWithRewriter: the two are kept
// fully independent so enabling this can never change what the proven
// sequential path does, and disabling it always reverts to exactly that
// path's existing, unmodified behavior.
//
// Directory creation, the archive walk itself, and the overwrite-exists
// check all stay on the walking goroutine (cheap, and a file's parent
// directory must exist before a worker can write into it) — only the slow
// per-file work is handed to workers. workers <= 0 defaults to 4.
func (pr *PXARReader) ExtractWithRewriterParallel(rewriter PathRewriter, includePaths []string, overwrite bool, workers int) ([]PXARExtractedFile, error) {
	return sliceOfList(pr.ExtractListParallel(rewriter, includePaths, overwrite, workers))
}

// ExtractListParallel is ExtractWithRewriterParallel keeping its results in an
// ExtractedList (see ExtractList).
func (pr *PXARReader) ExtractListParallel(rewriter PathRewriter, includePaths []string, overwrite bool, workers int) (*ExtractedList, error) {
	res, err := pr.extractWithRewriterParallel(rewriter, includePaths, overwrite, workers)
	pr.settleUnlocks(res, err)
	pr.settleFlagUnlocks(res, err)
	if err == nil && res != nil {
		err = res.Err()
	}
	return res, err
}

func (pr *PXARReader) extractWithRewriterParallel(rewriter PathRewriter, includePaths []string, overwrite bool, workers int) (*ExtractedList, error) {
	if rewriter == nil {
		return nil, fmt.Errorf("path rewriter required")
	}
	if workers <= 0 {
		workers = 4
	}
	includes := NormalizeIncludes(includePaths)
	sel := pr.selectionOf(includes)
	defer pr.readAheadFor(includes)()

	type fileJob struct {
		entry    PXARTreeEntry
		fullPath string
		payload  *io.SectionReader
		weight   int64
	}

	var mu sync.Mutex
	extracted := NewExtractedList()
	// The guard goes with the list, for the passes after (WithPlaceGuard).
	extracted.guard = pr.placeGuard
	appendResult := func(r PXARExtractedFile) {
		mu.Lock()
		extracted.Append(r)
		mu.Unlock()
	}

	// The files' content is read by the workers, and from a classic archive by
	// the walker too. They share the cache's read-ahead out between those at
	// work, so that one large file has all of it.
	content := pr.payloadRA
	if content == nil {
		content = pr.ra
	}
	addReaders := func(int) {}
	if r, ok := content.(interface{ addReaders(int) }); ok {
		addReaders = r.addReaders
	}

	var jobs chan fileJob
	var wg sync.WaitGroup
	startPool := func() {
		jobs = make(chan fileJob, workers*2)
		wg.Add(workers)
		for i := 0; i < workers; i++ {
			go func(jobs chan fileJob) {
				defer wg.Done()
				// At work until no file is waiting, not file by file: the
				// shares would change all the time between small files.
				atWork := false
				for {
					var j fileJob
					ok := false
					select {
					case j, ok = <-jobs:
					default:
						if atWork {
							addReaders(-1)
							atWork = false
						}
						j, ok = <-jobs
					}
					if !ok {
						if atWork {
							addReaders(-1)
						}
						return
					}
					if !atWork {
						addReaders(1)
						atWork = true
					}
					if pr.onFile != nil {
						pr.onFile(j.entry.Path)
					}
					appendResult(pr.extractOneFileParallel(j.entry, j.fullPath, j.payload))
					pr.entryDone(j.weight)
				}
			}(jobs)
		}
	}
	stopPool := func() {
		close(jobs)
		wg.Wait()
	}
	startPool()

	var queued bool
	var links []pendingHardlink // hard links, made once every file is written (all workers done)
	extractEntry := func(e PXARTreeEntry, payload *io.SectionReader) error {
		if !sel.matches(e.Path) {
			return nil
		}
		if isUnsafeArchivePath(e.Path) {
			appendResult(PXARExtractedFile{
				Path: e.Path, IsDir: e.IsDir,
				Skipped: true, Ext: &PXARFileExtras{SkipReason: "unsafe archive path refused (possible traversal)"},
			})
			return nil
		}
		fullPath := rewriter(e.Path)
		if fullPath == "" {
			return nil
		}
		if why := pr.linkInPath(e, fullPath); why != "" {
			appendResult(PXARExtractedFile{
				Path: fullPath, IsDir: e.IsDir,
				Skipped: true, Ext: &PXARFileExtras{SkipReason: why},
			})
			return nil
		}
		if e.IsHardlink {
			links = append(links, pendingHardlink{e: e, fullPath: fullPath})
			return nil
		}
		if e.IsSpecial() {
			appendResult(pr.extractSpecial(e, fullPath, overwrite))
			return nil
		}
		if e.IsSymlink {
			if deferWindowsLinks {
				pr.pendingLinks = append(pr.pendingLinks, pendingLink{e, fullPath, overwrite})
				return nil
			}
			appendResult(pr.extractSymlink(e, fullPath, overwrite))
			return nil
		}
		osp := OSPath(fullPath) // the \\?\ form for a Windows device name (com1, nul.txt)
		if why := pr.shortNameInWay(e.Path, fullPath); why != "" {
			appendResult(PXARExtractedFile{
				Path: fullPath, Size: e.Size, IsDir: e.IsDir,
				Skipped: true, Ext: &PXARFileExtras{SkipReason: why},
			})
			return nil
		}
		if e.IsDir {
			existed, keepTime := pr.folderBefore(e.Path, fullPath, sel, overwrite)
			if err := pr.writableDir(osp); err != nil {
				appendResult(PXARExtractedFile{
					Path: fullPath, IsDir: true,
					Skipped: true, Ext: &PXARFileExtras{SkipReason: fmt.Sprintf("mkdir: %v", err)},
				})
				return nil
			}
			syno := pr.keepACLDir(e.Path, e.Mode, fullPath, existed)
			appendResult(PXARExtractedFile{
				Path: fullPath, ArchivePath: e.Path, IsDir: true,
				Mode: os.FileMode(e.Mode & 0777), ModTime: e.ModTime, ModNanos: e.ModNanos, ModTimeSet: e.ModTimeSet,
				RawMode: e.Mode, UID: e.UID, GID: e.GID, KeepOwnTime: keepTime, Existed: existed, FixedPerms: pr.fixedFileMode != 0,
				Meta: e.Meta, MetaOpts: pr.metaOpts, KeepACLMode: syno.keep, SynoClosed: syno.closed,
				Ext: extrasOf(PXARFileExtras{DirNote: pr.initDir(e.Path, fullPath), MetaNotes: syno.notes}),
			})
			return nil
		}
		if err := pr.writableDir(filepath.Dir(osp)); err != nil {
			appendResult(PXARExtractedFile{
				Path: fullPath, Size: e.Size,
				Skipped: true, Ext: &PXARFileExtras{SkipReason: fmt.Sprintf("mkdir parent: %v", err)},
			})
			return nil
		}
		if why, expected := pr.inTheWay(e.Path, fullPath, overwrite); why != "" {
			appendResult(PXARExtractedFile{
				Path: fullPath, Size: e.Size,
				Skipped: true, Expected: expected, Ext: &PXARFileExtras{SkipReason: why},
			})
			return nil
		}
		pr.noteCaseName(fullPath)
		queued = true
		jobs <- fileJob{entry: e, fullPath: fullPath, payload: payload, weight: pr.progressWeight(e, true)}
		return nil
	}
	// A queued file is counted by its worker once written; everything else
	// (directories, skips, filtered entries) is complete as soon as the
	// walker has handled it. The walker calls cb serially, so queued is not
	// shared across goroutines.
	cb := func(e PXARTreeEntry, payload *io.SectionReader) error {
		queued = false
		e.UID, e.GID = pr.ownerMap.Apply(e.UID, e.GID)
		if err := extractEntry(e, payload); err != nil {
			return err
		}
		if !queued {
			pr.entryDone(pr.progressWeight(e, sel.matches(e.Path)))
		}
		return nil
	}

	prevLazy := pr.lazyPayload
	pr.lazyPayload = true
	defer func() { pr.lazyPayload = prevLazy }()

	// Same GOODBYE-BST fast path as ExtractWithRewriter: the selections are
	// walked inside their own spans only. Without this, a selective restore
	// with parallel extraction scanned the ENTIRE archive after the selection
	// (found live 2026-10-01: 129,662-chunk walk of a 458GB snapshot for a
	// 1,698-chunk folder). Any failure falls back to the full walk.
	top := pr.noteTopFolder(rewriter, sel, overwrite)
	pr.replaceThere, pr.written = overwrite, nil
	pr.pendingLinks = nil
	pr.forgetNames()
	if pr.payloadRA == nil {
		addReaders(1) // the walker, until it is through
	}
	walkErr := pr.walkIncludes(cb, includes, func() {
		stopPool()
		mu.Lock()
		pr.noteWritten(extracted)
		extracted.Reset()
		mu.Unlock()
		links = nil
		pr.pendingLinks = nil
		pr.forgetNames()
		pr.doneBytes.Store(0)
		startPool()
	})
	if pr.payloadRA == nil {
		addReaders(-1)
	}

	stopPool()

	if walkErr == nil {
		// Every file is written (the pool is stopped): hard links and the
		// deferred symbolic links come last.
		pr.makeHardlinks(links, extracted, overwrite)
		for _, f := range pr.createPendingLinks() {
			extracted.Append(f)
		}
		pr.followReads(true) // one record at the archive's start, nothing after it
		top.append(pr, extracted)
	}
	pr.pendingLinks = nil
	pr.forgetNames()
	return extracted, walkErr
}

// extractOneFileParallel does the actual CreateTemp/Copy/Close/Rename/Chtimes
// work for one file, run concurrently by ExtractWithRewriterParallel's worker
// pool. Mirrors ExtractWithRewriter's own inline file-writing body exactly
// (same temp-then-rename safety, same zip-slip protections already applied by
// the caller) — duplicated rather than shared, deliberately (see
// ExtractWithRewriterParallel's doc comment).
func (pr *PXARReader) extractOneFileParallel(e PXARTreeEntry, fullPath string, payload *io.SectionReader) PXARExtractedFile {
	osp := OSPath(fullPath) // the \\?\ form for a Windows device name (com1, nul.txt)
	// The place guard asked again, as ExtractWithRewriter does.
	if why := pr.placeAgain(fullPath); why != "" {
		return PXARExtractedFile{Path: fullPath, Size: e.Size, Skipped: true, Ext: &PXARFileExtras{SkipReason: why}}
	}
	fsStart := time.Now()
	out, err := createPartFile(filepath.Dir(osp), PartTempPattern(filepath.Base(fullPath)), &pr.flagUnlocks)
	pr.fsOverheadNanos.Add(int64(time.Since(fsStart)))
	if err != nil {
		return PXARExtractedFile{
			Path: fullPath, Size: e.Size,
			Skipped: true, Ext: &PXARFileExtras{SkipReason: fmt.Sprintf("open: %v", err)},
		}
	}
	tmpPath := out.Name()
	notes := pr.beforeContent(out, e)
	syno := pr.keepACLMode(e.Path, e.Mode, fullPath)
	keepACL := syno.keep
	notes = append(notes, syno.notes...)
	placed := e // what it is given: closed, 000 whatever its recorded mode
	if syno.closed {
		placed.Mode = synoClosedMode(e.Mode)
	}
	if !keepACL {
		_ = out.Chmod(pr.fileModeFor(placed.Mode))
	}

	copyStart := time.Now()
	dst, finish, rawEFS := pr.contentOut(out, e, payload)
	sum, copyErr := pr.copyPayload(dst, payload)
	if copyErr == nil {
		copyErr = finish()
	}
	pr.copyNanos.Add(int64(time.Since(copyStart)))

	fsStart = time.Now()
	closeErr := out.Close()
	pr.fsOverheadNanos.Add(int64(time.Since(fsStart)))

	if copyErr != nil {
		_ = os.Remove(tmpPath)
		return PXARExtractedFile{
			Path: fullPath, Size: e.Size,
			Skipped: true, Ext: &PXARFileExtras{SkipReason: fmt.Sprintf("write: %v", copyErr)},
		}
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return PXARExtractedFile{
			Path: fullPath, Size: e.Size,
			Skipped: true, Ext: &PXARFileExtras{SkipReason: fmt.Sprintf("close: %v", closeErr)},
		}
	}

	if why := pr.placeAgain(fullPath); why != "" {
		_ = os.Remove(tmpPath)
		return PXARExtractedFile{Path: fullPath, Size: e.Size, Skipped: true, Ext: &PXARFileExtras{SkipReason: why}}
	}
	fsStart = time.Now()
	timed := pr.timeBeforePlacing(rawEFS, tmpPath, e)
	pl, renErr := pr.placeFile(rawEFS, tmpPath, osp, fullPath)
	pr.fsOverheadNanos.Add(int64(time.Since(fsStart)))
	if renErr != nil {
		_ = os.Remove(tmpPath)
		return PXARExtractedFile{
			Path: fullPath, Size: e.Size,
			Skipped: true, Ext: &PXARFileExtras{SkipReason: fmt.Sprintf("rename: %v", renErr)},
		}
	}
	osp = pl.osp
	pr.placedModeOwner(osp, placed, keepACL)
	notes = append(notes, applyEntrySecurity(osp, e.Meta, pr.metaOpts)...)
	if !timed {
		fsStart = time.Now()
		notes = append(notes, pr.setFileTime(osp, e)...)
		pr.fsOverheadNanos.Add(int64(time.Since(fsStart)))
	}
	res := PXARExtractedFile{
		Path: pl.path, ArchivePath: e.Path, Size: e.Size,
		Mode: os.FileMode(e.Mode & 0777), ModTime: e.ModTime, ModNanos: e.ModNanos, ModTimeSet: e.ModTimeSet,
		RawMode: e.Mode, UID: e.UID, GID: e.GID,
		Meta: e.Meta, MetaOpts: pr.metaOpts, KeepACLMode: keepACL, SynoClosed: syno.closed,
		Ext: extrasOf(PXARFileExtras{SHA256: sum, MetaNotes: notes, EFS: pl.efs, EFSNote: pl.note}),
	}
	if pl.efs == EFSSaved {
		res.ArchivePath = "" // a saved export gets none of the file's recorded details
	}
	return res
}

// beforeContent applies, to a new restored file that is still empty and
// the restoring account's, the details that must come first: its extended
// attributes (a read-only mode set next would stop a restore that does not
// run as root from adding them) and the file attributes that only take
// effect on an empty file (metadata.rs apply_initial_flags).
func (pr *PXARReader) beforeContent(f *os.File, e PXARTreeEntry) []string {
	if e.Meta == nil {
		return nil
	}
	applyEntryInitialFlags(f, e.Meta, pr.metaOpts)
	return applyEntryXattrs(f.Name(), e.Meta, pr.metaOpts)
}

// isUnsafeArchivePath reports whether a PXAR entry path could escape the restore
// destination (zip-slip). Archive paths are normalised forward-slash relative
// paths; anything absolute (unix root, UNC \\server), a Windows drive (C:/...),
// or containing a ".." segment is refused so rewriter(root + path) stays inside
// root.
func isUnsafeArchivePath(p string) bool {
	if p == "" {
		return false
	}
	q := strings.ReplaceAll(p, "\\", "/")
	if strings.HasPrefix(q, "/") {
		return true // unix-absolute, or UNC \\server\share
	}
	if len(q) >= 2 && q[1] == ':' {
		return true // windows drive-absolute, e.g. C:/...
	}
	for _, seg := range strings.Split(q, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// NormalizeIncludes converts user-supplied include paths to the archive form
// expected by the reader: forward slashes, no leading/trailing slash, empty
// strings dropped. Exported so callers (e.g. flat-mode rewriters) can derive
// helpers from the same normalized list the walker sees.
func NormalizeIncludes(in []string) []string {
	out := make([]string, 0, len(in))
	for _, p := range in {
		p = strings.ReplaceAll(p, "\\", "/")
		p = strings.Trim(p, "/")
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// folderKeepsOwnTime reports whether a restored folder keeps its own time
// (see PXARExtractedFile.KeepOwnTime): an ancestor of the selection does, and
// so does a folder that is already there when the restore may not overwrite.
// Call it before the folder is created, or every folder looks existing.
func folderKeepsOwnTime(archivePath, fullPath string, sel *pathSelection, overwrite bool) bool {
	if !sel.takes(archivePath) {
		return true
	}
	if overwrite {
		return false
	}
	_, err := os.Lstat(OSPath(fullPath))
	return !os.IsNotExist(err)
}
