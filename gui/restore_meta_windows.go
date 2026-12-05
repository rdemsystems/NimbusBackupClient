//go:build windows

package main

import "pbscommon"

// errOwnerKept: a file's permissions were restored but not its recorded
// owner, which stays the restoring account.
var errOwnerKept = pbscommon.ErrFileMetaOwnerKept

// applyNTFSMetadata puts back one entry's permissions and attributes, as a
// restore with permissions does (the disk image restore's owner fallback,
// tests).
func applyNTFSMetadata(destPath string, entry FileMetaEntry, sddls []string) error {
	return pbscommon.ApplySidecarSecurity(destPath, entry, sddls, pbscommon.FileMetaApplyOptions{ACLs: true, Xattrs: true, Attrs: true})
}
