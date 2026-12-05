//go:build darwin

package main

import (
	"fmt"
	"strings"

	"pbscommon"
)

// applyCreationTime sets the birth time from a FILETIME (a Windows backup's
// creation time, 100 ns units). A macOS backup's own birth times go through
// applyEntryCreationTime, which also has their last nanoseconds.
func applyCreationTime(destPath string, created int64) error {
	if created <= 0 {
		return nil
	}
	return pbscommon.SetMacBirthTime(destPath, pbscommon.CreatedToUnixNano(created, 0))
}

// applyEntryCreationTime puts back the recorded birth (creation) time.
func applyEntryCreationTime(destPath string, e FileMetaEntry) error {
	if e.Created <= 0 {
		return nil
	}
	return pbscommon.SetMacBirthTime(destPath, pbscommon.CreatedToUnixNano(e.Created, e.CreatedNs))
}

// applyNTFSMetadata puts back what the macOS collector recorded for one file
// or folder (the name is shared with Windows and Linux): the extended
// attributes kept in the side-car, its extended ACL, then its file flags, last, because uchg and schg stop every later change.
// Flags only root may set are left out of a restore not run as root, and
// flags the system sets (compressed, tracked, restricted) are never set.
// A Linux backup's extended attributes are not written here: their names
// carry Linux namespaces (user., system., security.) macOS does not have.
func applyNTFSMetadata(destPath string, entry FileMetaEntry, sddls []string) error {
	var errs []string
	// Extended attributes the archive did not carry first, while nothing
	// stops writing them (a deny entry of the ACL, uchg).
	errs = append(errs, pbscommon.ApplyMacSidecarXattrs(destPath, entry.MacXattrs)...)
	if len(entry.MacXattrsLeft) > 0 {
		errs = append(errs, "extended attributes too large to back up, not restored: "+strings.Join(entry.MacXattrsLeft, ", "))
	}
	if entry.MacACL != "" {
		if err := pbscommon.ApplyMacACL(destPath, entry.MacACL); err != nil {
			errs = append(errs, err.Error())
		}
	}
	if len(entry.Xattrs) > 0 {
		errs = append(errs, fmt.Sprintf("%d Linux extended attributes not restored on macOS", len(entry.Xattrs)))
	}
	if entry.Flags != 0 {
		left, err := pbscommon.ApplyMacFlags(destPath, entry.Flags)
		if err != nil {
			errs = append(errs, err.Error())
		}
		if left&pbscommon.MacRootFlags != 0 {
			errs = append(errs, "file flags "+pbscommon.MacFlagNames(left&pbscommon.MacRootFlags)+" need a restore run as root")
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}
