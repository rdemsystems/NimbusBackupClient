//go:build darwin

package main

import (
	"fmt"
	"strings"

	"pbscommon"
)

// applyCreationTime: not put back on macOS yet.
func applyCreationTime(destPath string, created int64) error { return nil }

// applyNTFSMetadata puts back what the macOS collector recorded for one file
// or folder (the name is shared with Windows and Linux): its extended ACL.
// A Linux backup's extended attributes are not written here: their names
// carry Linux namespaces (user., system., security.) macOS does not have.
func applyNTFSMetadata(destPath string, entry FileMetaEntry, sddls []string) error {
	var errs []string
	if entry.MacACL != "" {
		if err := pbscommon.ApplyMacACL(destPath, entry.MacACL); err != nil {
			errs = append(errs, err.Error())
		}
	}
	if len(entry.Xattrs) > 0 {
		errs = append(errs, fmt.Sprintf("%d Linux extended attributes not restored on macOS", len(entry.Xattrs)))
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}
