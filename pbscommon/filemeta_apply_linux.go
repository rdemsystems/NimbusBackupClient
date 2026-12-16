//go:build linux

package pbscommon

import (
	"fmt"
	"sort"

	"golang.org/x/sys/unix"
)

// ApplySidecarSecurity sets the extended attributes the side-car recorded for
// one restored file or folder: the POSIX ACL ones (system.posix_acl_access,
// system.posix_acl_default, set like any other attribute) when opt.ACLs, the
// others (such as the SELinux label) when opt.Xattrs. Lsetxattr sets a
// symbolic link's own attributes, never its target's. One failure (a
// security.* attribute that needs a capability the restore does not hold)
// does not stop the others; all of them are returned together.
func ApplySidecarSecurity(destPath string, entry FileMetaEntry, sddls []string, opt FileMetaApplyOptions) error {
	if len(entry.Xattrs) == 0 {
		return nil
	}
	names := make([]string, 0, len(entry.Xattrs))
	for n := range entry.Xattrs {
		names = append(names, n)
	}
	sort.Strings(names)
	var errs []string
	tried := 0
	for _, n := range names {
		if n == SynoACLXattr {
			continue // a Synology ACL is put back with its archive bits (applySynoOS)
		}
		if IsPOSIXACLXattr(n) {
			if !opt.ACLs {
				continue
			}
		} else if !opt.Xattrs {
			continue
		}
		tried++
		if err := unix.Lsetxattr(destPath, n, entry.Xattrs[n], 0); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", n, err))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%d of %d xattrs failed: %v", len(errs), tried, errs)
	}
	return nil
}

// ApplyCreationTime: Linux has no settable creation (birth) time, so a
// Windows or macOS snapshot restored here keeps the time the file was written.
func ApplyCreationTime(string, int64) error { return nil }

func applyEntryCreationTime(string, FileMetaEntry) error { return nil }

// ApplyFileAttributes: Windows file attributes have no meaning here.
func ApplyFileAttributes(string, uint32) {}

// ApplyLinkAttributes: as ApplyFileAttributes.
func ApplyLinkAttributes(string, uint32) {}
