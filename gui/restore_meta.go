package main

import "pbscommon"

// The side-car's details (NTFS permissions, attributes and creation times,
// Windows links' own; Linux extended attributes; macOS ACLs, flags, birth
// times and large attributes) are put back by pbscommon (filemeta_apply*.go),
// the one path every restore uses. These names are the app's own callers'
// (disk image restore, tests); the Windows-only ones are in
// restore_meta_windows.go.

// aclItem is one restored file or folder and the metadata recorded for it.
type aclItem = pbscommon.FileMetaItem

// detailsPass is what an archive with recorded details gets once extracted.
type detailsPass int

const (
	detailsNone     detailsPass = iota
	detailsAll                  // the details pass (ACLs, or details for what the restore created)
	detailsSynoOnly             // only the Synology part (pbscommon.ApplySynoList)
)

// detailsPassFor is the pass an archive with recorded details gets: all of
// them with ACLs on or for what the restore created; with neither, only the
// Synology part when the extraction kept entries in or closed them out of
// Synology ACL mode (synoActive, PXARReader.SynoActive), as salvanza-cli
// restore -ignore-acls; otherwise none.
func detailsPassFor(restoreACLs, restoreCreated, synoActive bool) detailsPass {
	switch {
	case restoreACLs || restoreCreated:
		return detailsAll
	case synoActive:
		return detailsSynoOnly
	}
	return detailsNone
}

// aclItems lists what one archive's recorded metadata is put back on, the
// archive's top folder first (pbscommon.FileMetaItems).
func aclItems(meta *BackupFileMeta, files []pbscommon.PXARExtractedFile) []aclItem {
	return pbscommon.FileMetaItems(meta, files)
}
