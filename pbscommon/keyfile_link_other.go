//go:build !windows

package pbscommon

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

// readKeyFileNoFollow opens path without following a symbolic link at its
// last name (O_NOFOLLOW fails with ELOOP there) and reads it.
func readKeyFileNoFollow(path string) ([]byte, error) {
	if fi, err := os.Lstat(path); err == nil && isLinkEntry(path, fi) {
		return nil, keyFileLinkError(path)
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) // #nosec G304 -- the key file the settings name
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, keyFileLinkError(path)
		}
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a plain file", path)
	}
	return io.ReadAll(f)
}
