//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"syscall"
)

// fileOwnerUID is the user id that owns p (fi its Lstat); false when the
// system does not say. A variable so the tests can give owners they cannot
// make.
var fileOwnerUID = func(_ string, fi os.FileInfo) (uint32, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return 0, false
	}
	return st.Uid, true
}

// systemPlacedLink reports whether the symbolic link p (fi its Lstat) is the
// system's, where no other user can change it: owned by root, in a folder
// owned by root that only root may write to, or that has the sticky bit (no
// one but root then removes or replaces a link of root's there). Fedora
// Silverblue's /home (to var/home), FreeBSD's /home (to usr/home) and macOS's
// /tmp and /var (to private) are such links.
func systemPlacedLink(p string, fi os.FileInfo) bool {
	if uid, ok := fileOwnerUID(p, fi); !ok || uid != 0 {
		return false
	}
	parent := filepath.Dir(p)
	pfi, err := os.Lstat(parent)
	if err != nil || !pfi.IsDir() {
		return false
	}
	if uid, ok := fileOwnerUID(parent, pfi); !ok || uid != 0 {
		return false
	}
	return pfi.Mode().Perm()&0o022 == 0 || pfi.Mode()&os.ModeSticky != 0
}
