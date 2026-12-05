//go:build darwin

package pbscommon

import (
	"fmt"
	"strings"
)

// ApplyCreationTime sets the birth time from a FILETIME (a Windows backup's
// creation time, 100 ns units). A macOS backup's own birth times go through
// applyEntryCreationTime, which also has their last nanoseconds.
func ApplyCreationTime(destPath string, created int64) error {
	if created <= 0 {
		return nil
	}
	return SetMacBirthTime(destPath, CreatedToUnixNano(created, 0))
}

// applyEntryCreationTime puts back the recorded birth (creation) time.
func applyEntryCreationTime(destPath string, e FileMetaEntry) error {
	if e.Created <= 0 {
		return nil
	}
	return SetMacBirthTime(destPath, CreatedToUnixNano(e.Created, e.CreatedNs))
}

// ApplyFileAttributes: Windows file attributes have no meaning here (the
// macOS file flags are set by ApplySidecarSecurity).
func ApplyFileAttributes(string, uint32) {}

// ApplyLinkAttributes: as ApplyFileAttributes.
func ApplyLinkAttributes(string, uint32) {}

// ApplySidecarSecurity puts back what the macOS collector recorded for one
// file or folder: the extended attributes kept in the side-car (opt.Xattrs),
// its extended ACL (opt.ACLs), then its file flags (opt.Attrs), last, because
// uchg and schg stop every later change. Flags only root may set are left out
// of a restore not run as root, and flags the system sets (compressed,
// tracked, restricted) are never set. A Linux backup's extended attributes are
// not written here: their names carry Linux namespaces (user., system.,
// security.) macOS does not have.
func ApplySidecarSecurity(destPath string, entry FileMetaEntry, sddls []string, opt FileMetaApplyOptions) error {
	var errs []string
	// Extended attributes the archive did not carry first, while nothing
	// stops writing them (a deny entry of the ACL, uchg).
	if opt.Xattrs {
		errs = append(errs, ApplyMacSidecarXattrs(destPath, entry.MacXattrs)...)
		if len(entry.MacXattrsLeft) > 0 {
			errs = append(errs, "extended attributes too large to back up, not restored: "+strings.Join(entry.MacXattrsLeft, ", "))
		}
	}
	if opt.ACLs && entry.MacACL != "" {
		if err := ApplyMacACL(destPath, entry.MacACL); err != nil {
			errs = append(errs, err.Error())
		}
	}
	if (opt.ACLs || opt.Xattrs) && len(entry.Xattrs) > 0 {
		errs = append(errs, fmt.Sprintf("%d Linux extended attributes not restored on macOS", len(entry.Xattrs)))
	}
	if opt.Attrs && entry.Flags != 0 {
		left, err := ApplyMacFlags(destPath, entry.Flags)
		if err != nil {
			errs = append(errs, err.Error())
		}
		if left&MacRootFlags != 0 {
			errs = append(errs, "file flags "+MacFlagNames(left&MacRootFlags)+" need a restore run as root")
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}
