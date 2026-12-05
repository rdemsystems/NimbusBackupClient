package pbscommon

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"
)

// The metadata side-car (FileMetaBlobName) put back on restored files by a
// restore that is not the app's: the command line's restore (salvanza-cli
// restore). It follows the app's own restore (gui/restore_inline.go, its ACL
// phase, and gui/restore_meta_*.go): streams and extended attributes first,
// the creation time, the file attributes, then the permissions in a second
// pass, because a folder's permissions reach what inherits from it at once.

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
	return &meta, nil
}

// FileMetaApplyOptions say which of the recorded details a restore puts back.
type FileMetaApplyOptions struct {
	ACLs    bool // POSIX ACLs (Linux), NTFS owner, group and DACL (Windows)
	Xattrs  bool // extended attributes other than ACLs (Linux), alternate data streams and NTFS extended attributes (Windows)
	Attrs   bool // Windows file attributes (read-only, hidden, system, archive)
	Created bool // Windows creation time
	// KeepNewTimes leaves the modification time a stream write changed as it
	// is (the restore was asked not to put times back).
	KeepNewTimes bool
}

// FileMetaApplyResult counts what was put back, and the failures with the
// first few messages.
type FileMetaApplyResult struct {
	Applied, Failed, OwnerKept int
	Errors                     []string
}

func (r *FileMetaApplyResult) fail(path string, err error) {
	r.Failed++
	if len(r.Errors) < 20 {
		r.Errors = append(r.Errors, path+": "+err.Error())
	}
}

// ErrFileMetaOwnerKept is an apply that put the permissions back but not the
// owner, which this computer could not set (not elevated, or an account it
// does not know).
var ErrFileMetaOwnerKept = errors.New("owner not restored")

// ApplyFileMeta puts the recorded details of one archive back on the files a
// restore wrote (files, as the extraction returned them). Entries not written,
// and a folder that was there before and keeps its own time (an ancestor of
// the selection), are left alone, as the app does.
func ApplyFileMeta(meta *BackupFileMeta, files []PXARExtractedFile, opt FileMetaApplyOptions) FileMetaApplyResult {
	var res FileMetaApplyResult
	if meta == nil {
		return res
	}
	idx := make(map[string]FileMetaEntry, len(meta.Entries))
	for _, e := range meta.Entries {
		idx[e.Path] = e
	}
	type item struct {
		path  string
		entry FileMetaEntry
		file  PXARExtractedFile
	}
	var top, rest []item
	for _, f := range files {
		if f.Skipped || f.ArchivePath == "" || (f.IsDir && f.Existed && f.KeepOwnTime) {
			continue
		}
		e, ok := idx[f.ArchivePath]
		if !ok {
			continue
		}
		it := item{path: f.Path, entry: e, file: f}
		if f.ArchivePath == ArchiveTopPath {
			top = append(top, it)
		} else {
			rest = append(rest, it)
		}
	}
	items := append(top, rest...)
	for _, it := range items {
		if opt.Xattrs && (len(it.entry.Streams) > 0 || len(it.entry.EAs) > 0) {
			w, _, err := WriteStreamsAndEAs(it.path, it.entry.Streams, it.entry.EAs)
			if err != nil {
				res.fail(it.path, err)
			}
			if (w > 0 || len(it.entry.EAs) > 0) && !opt.KeepNewTimes && (it.file.ModTimeSet || it.file.ModTime != 0) {
				mt := time.Unix(it.file.ModTime, int64(it.file.ModNanos))
				_ = os.Chtimes(OSPath(it.path), mt, mt)
			}
		}
		if opt.Created && it.entry.Created > 0 {
			if err := applyCreationTime(it.path, it.entry.Created); err != nil {
				res.fail(it.path, err)
			}
		}
		if opt.Attrs && it.entry.Attrs != 0 {
			applyFileAttrs(it.path, it.entry.Attrs)
		}
		if wantsXattrs(it.entry.Xattrs, opt) {
			if err := applyXattrs(it.path, it.entry.Xattrs, opt.ACLs, opt.Xattrs); err != nil {
				res.fail(it.path, err)
			} else {
				res.Applied++
			}
		}
	}
	if opt.ACLs {
		for _, it := range items {
			err := applySecurity(it.path, it.entry, meta.SDDLs)
			switch {
			case errors.Is(err, ErrFileMetaOwnerKept):
				res.Applied++
				res.OwnerKept++
			case errors.Is(err, errNoSecurity):
			case err != nil:
				res.fail(it.path, err)
			default:
				res.Applied++
			}
		}
	}
	return res
}

// wantsXattrs: the entry records an extended attribute the options put back.
func wantsXattrs(x map[string][]byte, opt FileMetaApplyOptions) bool {
	for n := range x {
		if IsPOSIXACLXattr(n) && opt.ACLs || !IsPOSIXACLXattr(n) && opt.Xattrs {
			return true
		}
	}
	return false
}

// errNoSecurity: nothing recorded to put back (not counted).
var errNoSecurity = errors.New("no security descriptor recorded")

// IsPOSIXACLXattr reports whether an extended attribute's name is one of
// the two that hold a POSIX ACL.
func IsPOSIXACLXattr(name string) bool {
	return name == "system.posix_acl_access" || name == "system.posix_acl_default"
}
