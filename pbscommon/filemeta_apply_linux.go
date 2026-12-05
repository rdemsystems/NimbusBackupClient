//go:build linux

package pbscommon

import (
	"fmt"
	"sort"

	"golang.org/x/sys/unix"
)

// applyXattrs sets the recorded extended attributes of one restored file:
// the POSIX ACL ones when acls is true, the others when other is true. Lsetxattr
// sets a symlink's own attributes, not its target's. One failure does not stop
// the others.
func applyXattrs(path string, xattrs map[string][]byte, acls, other bool) error {
	names := make([]string, 0, len(xattrs))
	for n := range xattrs {
		names = append(names, n)
	}
	sort.Strings(names)
	var errs []string
	tried := 0
	for _, n := range names {
		if IsPOSIXACLXattr(n) {
			if !acls {
				continue
			}
		} else if !other {
			continue
		}
		tried++
		if err := unix.Lsetxattr(path, n, xattrs[n], 0); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", n, err))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%d of %d extended attributes not set: %v", len(errs), tried, errs)
	}
	return nil
}

func applyCreationTime(string, int64) error { return nil }

func applyFileAttrs(string, uint32) {}

func applySecurity(string, FileMetaEntry, []string) error { return errNoSecurity }
