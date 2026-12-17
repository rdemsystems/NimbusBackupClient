//go:build unix

package api

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

// keepFileOwner gives tmp, which is to replace path, path's mode, owner and
// group: a root shell's edit of the service's settings leaves them the
// service's (on a system where it runs as a user of its own, too). With no
// file at path, tmp is 0600 and this process's.
func keepFileOwner(tmp *os.File, path string) error {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return tmp.Chmod(0o600)
	}
	if err != nil {
		return err
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		// #nosec G115 -- ids the system gave, which fit an int
		if err := tmp.Chown(int(st.Uid), int(st.Gid)); err != nil {
			return err
		}
	}
	return tmp.Chmod(info.Mode().Perm())
}
