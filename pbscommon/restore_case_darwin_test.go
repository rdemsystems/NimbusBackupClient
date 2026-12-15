//go:build darwin

package pbscommon

import "golang.org/x/sys/unix"

func init() {
	namesKnown = func(dir string) bool {
		var st unix.Statfs_t
		return unix.Statfs(dir, &st) == nil && unix.ByteSliceToString(st.Fstypename[:]) == "apfs"
	}
}
