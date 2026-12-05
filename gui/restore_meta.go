package main

import "pbscommon"

// The side-car's details (NTFS permissions, attributes and creation times,
// Windows links' own; Linux extended attributes; macOS ACLs, flags, birth
// times and large attributes) are put back by pbscommon (filemeta_apply*.go),
// the one path every restore uses. These names are the app's own callers'
// (disk image restore, tests).

// errOwnerKept: a file's permissions were restored but not its recorded
// owner, which stays the restoring account.
var errOwnerKept = pbscommon.ErrFileMetaOwnerKept

// aclItem is one restored file or folder and the metadata recorded for it.
type aclItem = pbscommon.FileMetaItem

// aclItems lists what one archive's recorded metadata is put back on, the
// archive's top folder first (pbscommon.FileMetaItems).
func aclItems(meta *BackupFileMeta, files []pbscommon.PXARExtractedFile) []aclItem {
	return pbscommon.FileMetaItems(meta, files)
}

// applyCreationTime sets a restored file's or folder's creation time (birth
// time on macOS) from a FILETIME; 0 leaves it alone.
func applyCreationTime(destPath string, created int64) error {
	return pbscommon.ApplyCreationTime(destPath, created)
}

// applyNTFSMetadata puts back one entry's permissions, attributes and the
// side-car's extended attributes, as a restore with permissions does.
func applyNTFSMetadata(destPath string, entry FileMetaEntry, sddls []string) error {
	return pbscommon.ApplySidecarSecurity(destPath, entry, sddls, pbscommon.FileMetaApplyOptions{ACLs: true, Xattrs: true, Attrs: true})
}

// applyFileAttributes sets read-only, hidden, system and archive (Windows).
func applyFileAttributes(path string, attrs uint32) { pbscommon.ApplyFileAttributes(path, attrs) }

// applyLinkAttributes sets the attributes of a link itself, not its target.
func applyLinkAttributes(path string, attrs uint32) { pbscommon.ApplyLinkAttributes(path, attrs) }
