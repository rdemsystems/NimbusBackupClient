package pbscommon

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// The metadata side-car (FileMetaBlobName) put back on restored files. Every
// restore uses this one path: the app's (gui/restore_inline.go, which
// Undelete and Roll back also run), the text window's and the command
// line's. The order follows what each detail needs: alternate data streams
// and the side-car's extended attributes first while the file is writable,
// the creation (birth) time, the file attributes, and the permissions last in
// a second pass, because a folder's permissions reach what inherits from it at
// once and may take away the right to change the rest.

// DownloadFileMeta reads the side-car of the snapshot the reader session pbs
// is open on: the blob, or the store (FileMetaStoreName) when the details were
// too large for a blob. A snapshot without one (made before it existed, by the
// official client, or with nothing to record) gives nil and no error.
// A restore of part of a snapshot keeps less with DownloadFileMetaFor.
func (pbs *PBSClient) DownloadFileMeta() (*CombinedBackupFileMeta, error) {
	return pbs.DownloadFileMetaFor(nil)
}

// decodeFileMetaBlob decodes the details blob as stored: gzipped JSON, read as
// it is unpacked (filemeta_decode.go), keeping the entries sel selects.
func decodeFileMetaBlob(raw []byte, sel FileMetaSelection) (*CombinedBackupFileMeta, error) {
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	defer func() { _ = gz.Close() }()
	return decodeFileMetaStream(gz, true, sel)
}

// LinkInfoFor returns the lookup a restore hands the reader (SetLinkInfo) to
// make each Windows link again as the kind it was, from one archive's
// metadata record (nil when the record has no links: older backups, other
// systems).
func LinkInfoFor(meta *BackupFileMeta) func(string) *LinkMeta {
	if meta == nil {
		return nil
	}
	links := map[string]*LinkMeta{}
	_ = meta.EachEntry(func(e *FileMetaEntry) bool {
		if e.Link != nil {
			links[e.Path] = e.Link
		}
		return true
	})
	if len(links) == 0 {
		return nil
	}
	return func(p string) *LinkMeta { return links[p] }
}

// FileMetaItem is one restored file or folder and what the side-car recorded
// for it.
type FileMetaItem struct {
	Path  string
	Entry FileMetaEntry
	SDDLs []string
	File  PXARExtractedFile
	// OpenStore opens the snapshot's stream stores (alternate data streams too
	// large for the details file); nil when the archive has none.
	OpenStore func(name string) (io.ReaderAt, error)
}

// IsLink reports whether the item is a link the restore made: its own
// attributes and permissions are set, never its target's.
func (it FileMetaItem) IsLink() bool {
	return it.Entry.Link != nil || it.File.Mode&os.ModeSymlink != 0
}

// FileMetaItems lists what one archive's recorded metadata is put back on,
// the archive's top folder first: files inherit from it.
//
// Entries that were not written are left out, and so is a folder that was
// already there and keeps its own time (an ancestor of the selection, or a
// folder the restore may not overwrite), as in FinishDirs: restoring one file
// must not change the permissions of the folders above it, which on Windows
// also changes what everything else in them inherits.
//
// FileMetaList holds the same items without a copy of each file and entry,
// which is what a restore of millions of files needs.
func FileMetaItems(meta *BackupFileMeta, files []PXARExtractedFile) []FileMetaItem {
	var l FileMetaList
	l.Add(meta, files)
	if l.Len() == 0 {
		return nil
	}
	items := make([]FileMetaItem, 0, l.Len())
	_ = l.each(func(_ int, it FileMetaItem) bool {
		items = append(items, it)
		return true
	})
	return items
}

// FileMetaList is the list FileMetaItems makes, of one archive or several in
// turn, kept as the restore's own lists of files (which may be on disk,
// ExtractedList) and the archives' details, which are looked up by path as
// each item is made. Only the item at hand is in memory: a copy of the file
// and entry for each of millions of files took more memory than the details
// themselves, and so did a map of the details by path. The lists of files and
// the details must stay as they are while the list is in use. The zero value
// is an empty list.
type FileMetaList struct {
	parts []fileMetaPart
	n     int
	// syno: a file was kept in or closed out of Synology ACL mode (synoPass).
	syno bool
	// guard is the place guard of the restore (WithPlaceGuard): each item is
	// asked about right before its details are put back.
	guard func(fullPath string) string

	at recordPlace // of the item each is at
}

// fileMetaPart is one archive's part of a FileMetaList.
type fileMetaPart struct {
	meta  *BackupFileMeta
	files RestoredFiles
	find  *entryFinder
	// top are the records of the archive's own top folder that get details:
	// they come first (files inherit from it).
	top []PXARExtractedFile
	n   int
}

// getsDetails reports whether a restored file can get recorded details: it
// was written, and is not a folder that was already there and keeps its own
// time, nor the top folder of an in-place restore, whose times alone are put
// back.
func getsDetails(f *PXARExtractedFile) bool {
	return !f.Skipped && f.ArchivePath != "" && !f.TimesOnly && !(f.IsDir && f.Existed && f.KeepOwnTime)
}

// Add appends what one archive's recorded metadata is put back on, as
// FileMetaItems lists it.
func (l *FileMetaList) Add(meta *BackupFileMeta, files []PXARExtractedFile) {
	_ = l.AddFiles(meta, FileSlice(files))
}

// AddFiles is Add for any list of files; the error is one reading the list
// back from disk, and nothing is added then.
func (l *FileMetaList) AddFiles(meta *BackupFileMeta, files RestoredFiles) error {
	if meta == nil || meta.EntryCount() == 0 || files == nil || files.Len() == 0 {
		return nil
	}
	p := fileMetaPart{meta: meta, files: files, find: newEntryFinder(meta)}
	err := files.Each(func(_ int, f *PXARExtractedFile) bool {
		if !getsDetails(f) || !p.find.maybe(f.ArchivePath) {
			return true
		}
		p.n++
		if f.KeepACLMode || f.SynoClosed {
			l.syno = true
		}
		if f.ArchivePath == ArchiveTopPath {
			p.top = append(p.top, *f)
		}
		return true
	})
	if err != nil || p.n == 0 {
		return err
	}
	if l.guard == nil {
		l.guard = placeGuardOf(files)
	}
	l.parts = append(l.parts, p)
	l.n += p.n
	return nil
}

// Len is the number of items. For details kept on disk it is counted by the
// hash of each path, so in the rarest case (two paths with the same 64-bit
// hash) it may count one that is not there; the items themselves are always
// matched by the whole path.
func (l *FileMetaList) Len() int { return l.n }

// Item makes item i, 0 <= i < Len(), reading the list up to it: for tests and
// small lists (each reads the list once).
func (l *FileMetaList) Item(i int) FileMetaItem {
	var got *FileMetaItem
	_ = l.each(func(n int, it FileMetaItem) bool {
		if n == i {
			got = &it
			return false
		}
		return true
	})
	if got == nil {
		panic("pbscommon: FileMetaList index out of range")
	}
	return *got
}

// each makes the items in order, numbered from 0, until fn returns false.
func (l *FileMetaList) each(fn func(n int, it FileMetaItem) bool) error {
	n := 0
	for pi := range l.parts {
		p := &l.parts[pi]
		stop := false
		var ferr error
		list, _ := p.files.(*ExtractedList)
		yield := func(i int, f *PXARExtractedFile) bool {
			it, ok, err := p.item(f)
			if err != nil {
				ferr = err
				return false
			}
			if !ok {
				return true
			}
			l.at = recordPlace{}
			if i >= 0 {
				l.at = recordPlace{list, i}
			}
			if !fn(n, it) {
				stop = true
				return false
			}
			n++
			return true
		}
		for i := range p.top {
			if !yield(-1, &p.top[i]) {
				break
			}
		}
		if ferr != nil || stop {
			return ferr
		}
		err := p.files.Each(func(i int, f *PXARExtractedFile) bool {
			if !getsDetails(f) || f.ArchivePath == ArchiveTopPath {
				return true
			}
			return yield(i, f)
		})
		if ferr != nil {
			return ferr
		}
		if err != nil || stop {
			return err
		}
	}
	return nil
}

func (l *FileMetaList) place() recordPlace { return l.at }

func (l *FileMetaList) synoWork() bool { return l.syno }

func (l *FileMetaList) placeGuard() func(string) string { return l.guard }

// item makes the item of the restored file f, ok false when the details
// record nothing for it.
func (p *fileMetaPart) item(f *PXARExtractedFile) (FileMetaItem, bool, error) {
	entry, ok, err := p.find.find(f.ArchivePath)
	if err != nil || !ok {
		return FileMetaItem{}, false, err
	}
	// An entry that carries its details in the archive's own records gets
	// those from there (the reader applies them): from the side-car only the
	// attributes the archive cannot carry, such as the SELinux label. Older
	// backups have no such records and keep all of them.
	if f.Meta != nil && len(entry.Xattrs) > 0 {
		kept := make(map[string][]byte, len(entry.Xattrs))
		for name, v := range entry.Xattrs {
			if !XattrInArchive(name) {
				kept[name] = v
			}
		}
		entry.Xattrs = kept
	}
	return FileMetaItem{Path: f.Path, Entry: entry, SDDLs: p.meta.SDDLs, File: *f, OpenStore: p.meta.OpenStore}, true, nil
}

// fileMetaItems is a list of items to put the details back on: a FileMetaList,
// or the items themselves (itemSlice).
type fileMetaItems interface {
	Len() int
	each(fn func(n int, it FileMetaItem) bool) error
	// place is where the record of the item each is at can be marked.
	place() recordPlace
	// synoWork reports whether an item was kept in or closed out of Synology
	// ACL mode by the extraction (synoPass).
	synoWork() bool
	// placeGuard is the restore's place guard (WithPlaceGuard), nil when
	// none.
	placeGuard() func(string) string
}

type itemSlice []FileMetaItem

func (s itemSlice) Len() int { return len(s) }

func (s itemSlice) placeGuard() func(string) string { return nil }

func (s itemSlice) place() recordPlace { return recordPlace{} }

func (s itemSlice) synoWork() bool {
	for i := range s {
		if s[i].File.KeepACLMode || s[i].File.SynoClosed {
			return true
		}
	}
	return false
}

func (s itemSlice) each(fn func(n int, it FileMetaItem) bool) error {
	for i := range s {
		if !fn(i, s[i]) {
			break
		}
	}
	return nil
}

// FileMetaApplyOptions say which of the recorded details a restore puts back.
type FileMetaApplyOptions struct {
	// ACLs: the NTFS owner, group and access list (Windows), the POSIX ACLs
	// recorded in the side-car (Linux), the ACL (macOS).
	ACLs bool
	// Xattrs: the side-car's other extended attributes (Linux, such as the
	// SELinux label; macOS, those too large for the archive).
	Xattrs bool
	// Attrs: the file attributes (Windows: read-only, hidden, system,
	// archive; macOS, FreeBSD, NetBSD: the file flags; Solaris: the system
	// attributes).
	Attrs bool
	// Streams: alternate data streams and NTFS extended attributes (Windows).
	Streams bool
	// Created: the creation time (Windows, Solaris crtime) or birth time
	// (macOS).
	Created bool
	// KeepNewTimes leaves the modification time a stream write changed as it
	// is (the restore was asked not to put times back).
	KeepNewTimes bool

	// notes collects, across one apply, what is reported once rather than per
	// file (set by ApplyFileMetaItems).
	notes *applyNotes

	// Ctx, when set, stops the apply between files once it is done.
	Ctx context.Context
	// Progress, when set, is called after each item of each pass: pass is 0
	// or 1, of passes; n the item's index, of total.
	Progress func(pass, passes, n, total int)
	// Log, when set, receives the per-file messages and the summary lines.
	Log func(string)
}

// security reports whether the second pass (permissions, file attributes,
// side-car attributes) runs.
func (o FileMetaApplyOptions) security() bool { return o.ACLs || o.Xattrs || o.Attrs }

// FileMetaApplyResult counts what was put back, and the failures with the
// first few messages.
type FileMetaApplyResult struct {
	Applied, Failed, OwnerKept     int
	CreatedApplied, CreatedFailed  int
	StreamsWritten, StreamsSkipped int
	StreamsFailed, EAFiles         int
	// CompressApplied counts the files and folders put back as NTFS
	// compressed, CompressFailed those it could not (a drive that cannot
	// compress, such as FAT or ReFS).
	CompressApplied, CompressFailed int
	// CompressCleared counts the files and folders that were not compressed
	// when backed up and had started compressed (made in a compressed
	// folder), put back as they were.
	CompressCleared int
	// MacOnly counts the entries with details only a restore on macOS puts
	// back (a macOS backup restored elsewhere).
	MacOnly int
	// OtherSystemOnly counts the entries with file flags or system attributes
	// only a restore on FreeBSD, NetBSD or Solaris puts back (such a backup
	// restored elsewhere).
	OtherSystemOnly int
	Errors          []string

	// Windows details put back (and those that could not be), each with the
	// first failure, which the summary lines quote.
	ShortNames, ShortNamesFailed         int
	ObjectIDs, ObjectIDsFailed           int
	EncryptedDirs, EncryptedDirsFailed   int
	DirNotes                             int
	ShortNameErr, ObjectIDErr, SACLErr   string
	EncryptedDirErr                      string
	SACLApplied, SACLSkipped, SACLFailed int
	// Integrity labels (Windows: Low, Medium, High), counted apart from the
	// audit lists above: Windows reads and writes them separately.
	LabelApplied, LabelFailed int
	LabelErr                  string

	// Synology ACLs (Linux, filemeta_syno.go): the files and folders put back
	// in ACL mode with their archive bits and ACL, those that could not be
	// (also counted in Failed), and those that were in ACL mode but are
	// restored onto a volume without Synology ACLs. SynoUnsupported: onto a
	// Synology volume whose calls did not answer as expected (no call made);
	// SynoOtherCPU: onto one on a processor whose calls are not known (ARM).
	SynoApplied, SynoFailed, SynoElsewhere int
	SynoUnsupported, SynoOtherCPU          int

	// Refused counts the times the restore's place guard (WithPlaceGuard)
	// refused a file or folder right before its details were put back: it
	// is in a place the restore may not change (a folder swapped for a link
	// meanwhile). Its details are left out; each pass asks again.
	Refused int
}

// refused asks the place guard of items about it right before its details
// are put back; true when it refuses, counted and logged.
func (r *FileMetaApplyResult) refused(items fileMetaItems, it FileMetaItem, logf func(string, ...any)) bool {
	why := guardAsk(items.placeGuard(), it.Path)
	if why == "" {
		return false
	}
	r.Refused++
	r.note(it.Path, errors.New(why))
	if r.Refused <= fileMetaLogLimit {
		logf("Details not put back on %s: %s", it.Path, why)
	}
	return true
}

// applyNotes are the counts one apply keeps for its once-only lines.
type applyNotes struct {
	saclApplied, saclSkipped, saclFailed atomic.Int64
	saclErr                              atomic.Value // string: the first failure
	labelApplied, labelFailed            atomic.Int64
	labelErr                             atomic.Value // string: the first failure
	// Synology ACLs (FileMetaApplyResult.SynoApplied and the others).
	synoApplied, synoFailed, synoElsewhere atomic.Int64
	synoUnsupported, synoOtherCPU          atomic.Int64
	// synoDirs: whether folders are in Synology ACL mode, as last read or set
	// by this apply (linuxApplySyno), a few thousand at most.
	synoMu   sync.Mutex
	synoDirs map[string]bool

	// Of the item at hand: the attributes it has now, when they were read or
	// set after everything else done to it, and whether its permissions were
	// set.
	attrsNow    uint32
	attrsKnown  bool
	securitySet bool
}

func (r *FileMetaApplyResult) fail(path string, err error) {
	r.Failed++
	r.note(path, err)
}

func (r *FileMetaApplyResult) note(path string, err error) {
	if len(r.Errors) < 20 {
		r.Errors = append(r.Errors, path+": "+err.Error())
	}
}

// ErrFileMetaOwnerKept is an apply that put the permissions back but not the
// owner, which this computer could not set (not elevated, or an account it
// does not know).
var ErrFileMetaOwnerKept = errors.New("owner not restored")

// ErrFileMetaCancelled is returned when Ctx ends during the apply.
var ErrFileMetaCancelled = errors.New("restore cancelled while applying ACLs")

// fileMetaLogLimit is how many files of each kind of failure are named in the
// log; the counts cover all of them.
const fileMetaLogLimit = 50

// ApplyFileMeta puts one archive's recorded details back on the files a
// restore wrote (files, as the extraction returned them).
func ApplyFileMeta(meta *BackupFileMeta, files []PXARExtractedFile, opt FileMetaApplyOptions) (FileMetaApplyResult, error) {
	return ApplyFileMetaOf(meta, FileSlice(files), opt)
}

// ApplyFileMetaOf is ApplyFileMeta for any list of files.
func ApplyFileMetaOf(meta *BackupFileMeta, files RestoredFiles, opt FileMetaApplyOptions) (FileMetaApplyResult, error) {
	var l FileMetaList
	if err := l.AddFiles(meta, files); err != nil {
		return FileMetaApplyResult{}, err
	}
	return applyFileMeta(&l, opt)
}

// ApplyFileMetaItems puts the recorded details back on items (FileMetaItems).
// Each failure is counted and logged and never stops the rest: the files'
// contents are already safely on disk. The only error is ErrFileMetaCancelled,
// or, for a list kept on disk, a failure to read it back.
func ApplyFileMetaItems(items []FileMetaItem, opt FileMetaApplyOptions) (FileMetaApplyResult, error) {
	return applyFileMeta(itemSlice(items), opt)
}

// ApplyFileMetaList is ApplyFileMetaItems for the items of l.
func ApplyFileMetaList(l *FileMetaList, opt FileMetaApplyOptions) (FileMetaApplyResult, error) {
	return applyFileMeta(l, opt)
}

func applyFileMeta(items fileMetaItems, opt FileMetaApplyOptions) (FileMetaApplyResult, error) {
	var res FileMetaApplyResult
	total := items.Len()
	if total == 0 {
		return res, nil
	}
	opt.notes = &applyNotes{}
	logf := func(format string, a ...any) {
		if opt.Log != nil {
			opt.Log(fmt.Sprintf(format, a...))
		}
	}
	cancelled := func() bool { return opt.Ctx != nil && opt.Ctx.Err() != nil }
	passes := 1
	if opt.security() {
		passes = 2
	}
	progress := func(pass, n int) {
		if opt.Progress != nil {
			opt.Progress(pass, passes, n, total)
		}
	}
	// Each pass reads the items once, in order (the list may be on disk).
	// What only another system puts back is counted in the first pass too: a
	// pass of its own each read every item's details again, a lookup in the
	// details file for each (issue #180: an hour each for 5 million files).
	countMac := opt.security() && runtime.GOOS != "darwin"
	var macLines, otherLines []string
	systems := map[string]bool{}
	names := newShortNames(&res, cancelled)
	names.setGuard(items.placeGuard())
	stopped := false
	err := items.each(func(n int, it FileMetaItem) bool {
		if cancelled() {
			stopped = true
			return false
		}
		if res.refused(items, it, logf) {
			progress(0, n)
			return true
		}
		if countMac {
			if d := MacOnlyDetails(it.Entry); d != "" {
				res.MacOnly++
				if res.MacOnly <= fileMetaLogLimit {
					macLines = append(macLines, fmt.Sprintf("Not restored on %s, macOS only: %s of %s", runtime.GOOS, d, it.Path))
				}
			}
		}
		if opt.Attrs {
			if sys, d := OtherSystemDetails(it.Entry, runtime.GOOS); d != "" {
				res.OtherSystemOnly++
				systems[sys] = true
				if res.OtherSystemOnly <= fileMetaLogLimit {
					otherLines = append(otherLines, fmt.Sprintf("Not restored on %s, %s only: %s of %s", runtime.GOOS, sys, d, it.Path))
				}
			}
		}
		// Alternate data streams and extended attributes first, while the
		// file is still writable (the attributes and ACL come after).
		// Writing a stream changes the modification time, so it is set
		// again from the backup.
		if opt.Streams && (len(it.Entry.Streams) > 0 || len(it.Entry.EAs) > 0) {
			w, sk, err := WriteStreamsAndEAsFrom(it.Path, it.Entry.Streams, it.Entry.EAs, it.OpenStore)
			res.StreamsWritten += w
			res.StreamsSkipped += sk
			if err != nil {
				res.StreamsFailed++
				res.note(it.Path, err)
				if res.StreamsFailed <= fileMetaLogLimit {
					logf("Alternate data streams or extended attributes not all restored on %s: %v", it.Path, err)
				}
			} else if len(it.Entry.EAs) > 0 {
				res.EAFiles++
			}
			if (w > 0 || len(it.Entry.EAs) > 0) && !opt.KeepNewTimes && (it.File.ModTimeSet || it.File.ModTime != 0) {
				mt := time.Unix(it.File.ModTime, int64(it.File.ModNanos))
				_ = os.Chtimes(OSPath(it.Path), mt, mt)
			}
		}
		if it.File.DirNote() != "" {
			res.DirNotes++
			if res.DirNotes <= fileMetaLogLimit {
				logf("Folder flag not put back on %s: %s", it.Path, it.File.DirNote())
			}
		}
		// The short name, object ID and encrypted flag of a folder: the file
		// is in place, and nothing has yet made it read-only. A short name that
		// is not right by itself is set once the pass has left the folder.
		applyDetails(it, opt, &res, names)
		// Creation and last access time next: the ACL applied after may take
		// away the right to change them.
		if opt.Created && (it.Entry.Created > 0 || it.Entry.Accessed > 0) {
			if err := applyEntryCreationTime(it.Path, it.Entry); err != nil {
				res.CreatedFailed++
				res.note(it.Path, err)
				if res.CreatedFailed <= fileMetaLogLimit {
					logf("Creation time not set on %s: %v", it.Path, err)
				}
			} else {
				res.CreatedApplied++
			}
		}
		// NTFS compression, as the file or folder had it (a folder's setting
		// is what files made in it later start with). Before the attributes:
		// a read-only file could not be compressed after them.
		if opt.Attrs && it.Entry.Attrs&attrCompressed != 0 && !it.IsLink() && !it.Entry.EFS && it.Entry.Attrs&attrEncrypted == 0 {
			if changed, err := ApplyCompression(it.Path); err != nil {
				res.CompressFailed++
				res.note(it.Path, err)
				if res.CompressFailed <= fileMetaLogLimit {
					logf("NTFS compression not set on %s: %v", it.Path, err)
				}
			} else if changed {
				res.CompressApplied++
			}
		}
		// The reverse: a file or folder that was not compressed, made inside a
		// folder that is (an in-place restore into one), starts compressed;
		// it is put back as it was.
		if opt.Attrs && it.Entry.Attrs != 0 && it.Entry.Attrs&attrCompressed == 0 && !it.IsLink() && !it.Entry.EFS && it.Entry.Attrs&attrEncrypted == 0 {
			if changed, err := ClearCompression(it.Path); err != nil {
				res.CompressFailed++
				res.note(it.Path, err)
				if res.CompressFailed <= fileMetaLogLimit {
					logf("NTFS compression not cleared on %s: %v", it.Path, err)
				}
			} else if changed {
				res.CompressCleared++
			}
		}
		if opt.Attrs && it.Entry.Attrs != 0 {
			if it.IsLink() {
				ApplyLinkAttributes(it.Path, it.Entry.Attrs)
			} else {
				ApplyFileAttributes(it.Path, it.Entry.Attrs)
			}
		}
		progress(0, n)
		return true
	})
	if stopped {
		return res, ErrFileMetaCancelled
	}
	if err != nil {
		return res, err
	}
	// Before the second pass: setting a short name can set a file's archive
	// attribute, which that pass puts back as recorded.
	if !names.finish() {
		return res, ErrFileMetaCancelled
	}
	if opt.security() {
		var marked []*ExtractedList // lists with marks of files done already
		err := items.each(func(n int, it FileMetaItem) bool {
			if cancelled() {
				stopped = true
				return false
			}
			opt.notes.attrsKnown, opt.notes.securitySet = false, false
			if res.refused(items, it, logf) {
				progress(1, n)
				return true
			}
			// Synology archive bits and ACL first (Linux): DSM refuses the ACL
			// before them, and the other attributes keep the ACL mode.
			var synoErr error
			if applySynoOS != nil {
				synoErr = applySynoOS(it, opt, opt.notes)
			}
			err := ApplySidecarSecurity(it.Path, it.Entry, it.SDDLs, opt)
			switch {
			case synoErr != nil && err != nil:
				err = fmt.Errorf("%w; %w", synoErr, err)
			case synoErr != nil:
				err = synoErr
			}
			marked = noteFlagsSet(marked, &it, items.place(), opt.notes)
			switch {
			case errors.Is(err, ErrFileMetaOwnerKept):
				res.Applied++
				res.OwnerKept++
				if res.OwnerKept <= fileMetaLogLimit {
					logf("Permissions restored on %s, but not its owner: %v", it.Path, err)
				}
			case err != nil:
				res.fail(it.Path, err)
				logf("NTFS metadata apply failed for %s: %v", it.Path, err)
			default:
				res.Applied++
			}
			progress(1, n)
			return true
		})
		if stopped {
			return res, ErrFileMetaCancelled
		}
		if err != nil {
			return res, err
		}
	} else if err := synoPass(items, opt, &res, cancelled, logf); err != nil {
		return res, err
	}
	if opt.Created {
		logf("Creation and last access times: applied %d, failed %d", res.CreatedApplied, res.CreatedFailed)
	}
	res.SACLApplied, res.SACLSkipped, res.SACLFailed = int(opt.notes.saclApplied.Load()), int(opt.notes.saclSkipped.Load()), int(opt.notes.saclFailed.Load())
	res.SACLErr, _ = opt.notes.saclErr.Load().(string)
	res.LabelApplied, res.LabelFailed = int(opt.notes.labelApplied.Load()), int(opt.notes.labelFailed.Load())
	res.LabelErr, _ = opt.notes.labelErr.Load().(string)
	res.SynoApplied, res.SynoFailed = int(opt.notes.synoApplied.Load()), int(opt.notes.synoFailed.Load())
	res.SynoElsewhere = int(opt.notes.synoElsewhere.Load())
	res.SynoUnsupported, res.SynoOtherCPU = int(opt.notes.synoUnsupported.Load()), int(opt.notes.synoOtherCPU.Load())
	for _, l := range res.DetailLines() {
		logf("%s", l)
	}
	if res.CompressApplied+res.CompressFailed > 0 {
		logf("NTFS compression: put back on %d files and folders, %d could not be", res.CompressApplied, res.CompressFailed)
	}
	if res.CompressCleared > 0 {
		logf("NTFS compression: switched off again on %d files and folders that were not compressed when backed up", res.CompressCleared)
	}
	if res.StreamsWritten+res.StreamsSkipped+res.StreamsFailed+res.EAFiles > 0 {
		logf("Alternate data streams: %d restored, %d recorded by name only (not restored); extended attributes restored on %d files; %d files failed",
			res.StreamsWritten, res.StreamsSkipped, res.EAFiles, res.StreamsFailed)
	}
	if countMac {
		// What a macOS backup recorded that only macOS can put back
		// (counted in the first pass).
		for _, l := range macLines {
			logf("%s", l)
		}
		if res.MacOnly > 0 {
			logf("macOS details (ACLs, file flags, extended attributes kept in the metadata) left out on %d files: only a restore on macOS puts them back", res.MacOnly)
		}
	}
	if opt.Attrs {
		// The file flags of a FreeBSD or NetBSD backup, and the system
		// attributes of a Solaris one, restored on another kind of system
		// (counted in the first pass).
		for _, l := range otherLines {
			logf("%s", l)
		}
		if res.OtherSystemOnly > 0 {
			names := make([]string, 0, len(systems))
			for s := range systems {
				names = append(names, s)
			}
			sort.Strings(names)
			logf("File flags and system attributes left out on %d files: only a restore on %s puts them back", res.OtherSystemOnly, strings.Join(names, " or "))
		}
	}
	if opt.security() {
		logf("NTFS ACLs/attributes: applied %d (owner kept as the restoring account on %d), failed %d", res.Applied, res.OwnerKept, res.Failed)
	}
	return res, nil
}

// DetailLines are the once-only lines on the Windows details a restore put
// back or could not: audit lists, short names, object IDs, encrypted folders
// and folder flags. Empty when the backup recorded none of them.
func (r FileMetaApplyResult) DetailLines() []string {
	var out []string
	if r.LabelApplied > 0 {
		out = append(out, fmt.Sprintf("Integrity labels (Low, Medium, High) put back on %d files and folders", r.LabelApplied))
	}
	if r.LabelFailed > 0 {
		out = append(out, fmt.Sprintf("Integrity labels (Low, Medium, High) could not be put back on %d files and folders (for example %s): restore as an administrator or the SYSTEM account; a label above this account's own level also needs the Relabel privilege", r.LabelFailed, r.LabelErr))
	}
	if r.SACLApplied > 0 {
		out = append(out, fmt.Sprintf("Audit lists (SACL) put back on %d files and folders", r.SACLApplied))
	}
	if r.SACLSkipped > 0 {
		out = append(out, fmt.Sprintf("Audit lists (SACL) recorded for %d files and folders were not put back: this account does not hold the Security privilege (restore as an administrator or the SYSTEM account)", r.SACLSkipped))
	}
	if r.SACLFailed > 0 {
		out = append(out, fmt.Sprintf("Audit lists (SACL) could not be put back on %d files and folders (for example %s)", r.SACLFailed, r.SACLErr))
	}
	if r.ShortNames+r.ShortNamesFailed > 0 {
		s := fmt.Sprintf("Short (8.3) names: put back on %d", r.ShortNames)
		if r.ShortNamesFailed > 0 {
			s += fmt.Sprintf(", not on %d (%s; a file that is not part of the restore keeps its short name, a volume with 8.3 names switched off is left without, and setting them needs the Restore privilege)", r.ShortNamesFailed, r.ShortNameErr)
		}
		out = append(out, s)
	}
	if r.ObjectIDs+r.ObjectIDsFailed > 0 {
		s := fmt.Sprintf("Object IDs: put back on %d", r.ObjectIDs)
		if r.ObjectIDsFailed > 0 {
			s += fmt.Sprintf(", not on %d (an ID already in use on this volume, or no Restore privilege: %s)", r.ObjectIDsFailed, r.ObjectIDErr)
		}
		out = append(out, s)
	}
	if r.EncryptedDirs+r.EncryptedDirsFailed > 0 {
		s := fmt.Sprintf("Encrypted folders: marked encrypted again on %d", r.EncryptedDirs)
		if r.EncryptedDirsFailed > 0 {
			s += fmt.Sprintf(", not on %d (%s)", r.EncryptedDirsFailed, r.EncryptedDirErr)
		}
		out = append(out, s)
	}
	if r.DirNotes > fileMetaLogLimit {
		out = append(out, fmt.Sprintf("Folder flags (case sensitive): %d folders in all could not be put back", r.DirNotes))
	}
	if r.SynoApplied+r.SynoFailed > 0 {
		s := fmt.Sprintf("Synology permissions (ACL mode and ACLs): put back on %d files and folders", r.SynoApplied)
		if r.SynoFailed > 0 {
			s += fmt.Sprintf(", not on %d", r.SynoFailed)
		}
		out = append(out, s)
	}
	const unixMode = "so they have their Unix mode, 000 as recorded (only root can open them) unless permissions were left out"
	if r.SynoElsewhere > 0 {
		out = append(out, fmt.Sprintf("Synology permissions of %d files and folders not put back: the target is not a Synology volume with ACLs, %s", r.SynoElsewhere, unixMode))
	}
	if r.SynoUnsupported > 0 {
		out = append(out, fmt.Sprintf("Synology permissions of %d files and folders not put back: the target is a Synology volume with ACLs, but its Synology system calls did not answer as expected (a DSM version this was not tested with) or could not be checked, so none were made, %s", r.SynoUnsupported, unixMode))
	}
	if r.SynoOtherCPU > 0 {
		out = append(out, fmt.Sprintf("Synology permissions of %d files and folders not put back: the target is a Synology volume with ACLs, but Synology permissions are not supported on this processor type yet (only x86_64), %s", r.SynoOtherCPU, unixMode))
	}
	return out
}

// IsPOSIXACLXattr reports whether an extended attribute's name is one of
// the two that hold a POSIX ACL.
func IsPOSIXACLXattr(name string) bool {
	return name == "system.posix_acl_access" || name == "system.posix_acl_default"
}
