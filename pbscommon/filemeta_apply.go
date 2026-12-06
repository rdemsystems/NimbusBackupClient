package pbscommon

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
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
// is open on. A snapshot without one (made before it existed, by the official
// client, or with nothing to record) gives nil and no error.
func (pbs *PBSClient) DownloadFileMeta() (*CombinedBackupFileMeta, error) {
	raw, err := pbs.DownloadBlob(FileMetaBlobName)
	if err != nil {
		return nil, nil
	}
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	defer func() { _ = gz.Close() }()
	payload, err := io.ReadAll(gz)
	if err != nil {
		return nil, err
	}
	var meta CombinedBackupFileMeta
	if err := json.Unmarshal(payload, &meta); err != nil {
		return nil, err
	}
	AttachStreamStores(pbs, &meta)
	return &meta, nil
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
	for i := range meta.Entries {
		if l := meta.Entries[i].Link; l != nil {
			links[meta.Entries[i].Path] = l
		}
	}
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
func FileMetaItems(meta *BackupFileMeta, files []PXARExtractedFile) []FileMetaItem {
	if meta == nil {
		return nil
	}
	idx := make(map[string]FileMetaEntry, len(meta.Entries))
	for _, e := range meta.Entries {
		idx[e.Path] = e
	}
	var top, rest []FileMetaItem
	for _, f := range files {
		if f.Skipped || f.ArchivePath == "" || f.TimesOnly || (f.IsDir && f.Existed && f.KeepOwnTime) {
			continue
		}
		entry, ok := idx[f.ArchivePath]
		if !ok {
			continue
		}
		// An entry that carries its details in the archive's own records
		// gets those from there (the reader applies them): from the side-car
		// only the attributes the archive cannot carry, such as the SELinux
		// label. Older backups have no such records and keep all of them.
		if f.Meta != nil && len(entry.Xattrs) > 0 {
			kept := make(map[string][]byte, len(entry.Xattrs))
			for name, v := range entry.Xattrs {
				if !XattrInArchive(name) {
					kept[name] = v
				}
			}
			entry.Xattrs = kept
		}
		it := FileMetaItem{Path: f.Path, Entry: entry, SDDLs: meta.SDDLs, File: f, OpenStore: meta.OpenStore}
		if f.ArchivePath == ArchiveTopPath {
			top = append(top, it)
		} else {
			rest = append(rest, it)
		}
	}
	return append(top, rest...)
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
	// archive; macOS: the file flags).
	Attrs bool
	// Streams: alternate data streams and NTFS extended attributes (Windows).
	Streams bool
	// Created: the creation time (Windows) or birth time (macOS).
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
	Errors  []string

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
}

// applyNotes are the counts one apply keeps for its once-only lines.
type applyNotes struct {
	saclApplied, saclSkipped, saclFailed atomic.Int64
	saclErr                              atomic.Value // string: the first failure
	labelApplied, labelFailed            atomic.Int64
	labelErr                             atomic.Value // string: the first failure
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
	return ApplyFileMetaItems(FileMetaItems(meta, files), opt)
}

// ApplyFileMetaItems puts the recorded details back on items (FileMetaItems).
// Each failure is counted and logged and never stops the rest: the files'
// contents are already safely on disk. The only error is ErrFileMetaCancelled.
func ApplyFileMetaItems(items []FileMetaItem, opt FileMetaApplyOptions) (FileMetaApplyResult, error) {
	var res FileMetaApplyResult
	if len(items) == 0 {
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
			opt.Progress(pass, passes, n, len(items))
		}
	}
	for n, it := range items {
		if cancelled() {
			return res, ErrFileMetaCancelled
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
		if it.File.DirNote != "" {
			res.DirNotes++
			if res.DirNotes <= fileMetaLogLimit {
				logf("Folder flag not put back on %s: %s", it.Path, it.File.DirNote)
			}
		}
		// The short name, object ID and encrypted flag of a folder: the file
		// is in place, and nothing has yet made it read-only.
		applyDetails(it, opt, &res)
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
	}
	if opt.security() {
		for n, it := range items {
			if cancelled() {
				return res, ErrFileMetaCancelled
			}
			err := ApplySidecarSecurity(it.Path, it.Entry, it.SDDLs, opt)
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
		}
	}
	if opt.Created {
		logf("Creation and last access times: applied %d, failed %d", res.CreatedApplied, res.CreatedFailed)
	}
	res.SACLApplied, res.SACLSkipped, res.SACLFailed = int(opt.notes.saclApplied.Load()), int(opt.notes.saclSkipped.Load()), int(opt.notes.saclFailed.Load())
	res.SACLErr, _ = opt.notes.saclErr.Load().(string)
	res.LabelApplied, res.LabelFailed = int(opt.notes.labelApplied.Load()), int(opt.notes.labelFailed.Load())
	res.LabelErr, _ = opt.notes.labelErr.Load().(string)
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
	if opt.security() && runtime.GOOS != "darwin" {
		// What a macOS backup recorded that only macOS can put back.
		for _, it := range items {
			if d := MacOnlyDetails(it.Entry); d != "" {
				res.MacOnly++
				if res.MacOnly <= fileMetaLogLimit {
					logf("Not restored on %s, macOS only: %s of %s", runtime.GOOS, d, it.Path)
				}
			}
		}
		if res.MacOnly > 0 {
			logf("macOS details (ACLs, file flags, extended attributes kept in the metadata) left out on %d files: only a restore on macOS puts them back", res.MacOnly)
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
			s += fmt.Sprintf(", not on %d (%s; a volume with 8.3 names switched off, or a restore without the Restore privilege, cannot hold them)", r.ShortNamesFailed, r.ShortNameErr)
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
	return out
}

// IsPOSIXACLXattr reports whether an extended attribute's name is one of
// the two that hold a POSIX ACL.
func IsPOSIXACLXattr(name string) bool {
	return name == "system.posix_acl_access" || name == "system.posix_acl_default"
}
