//go:build !windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"pbscommon"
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
// owned by root that only root may write to (no group or other write bit).
// Fedora Silverblue's /home (to var/home), FreeBSD's /home (to usr/home) and
// macOS's /tmp and /var (to private) are such links. A folder with the
// sticky bit does not count, as its owner and the owners of what is in it
// still have their say. POSIX ACLs and other access lists are not read: a
// folder of root's that one of those opens to others still counts here.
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
	return pfi.Mode().Perm()&0o022 == 0
}

// readFolderID is the identity of dir itself (never what it leads to), with
// link set, and no identity, when it is a symbolic link.
func readFolderID(dir string) (id folderID, link bool, err error) {
	fi, err := os.Lstat(pbscommon.OSPath(dir))
	if err != nil {
		return folderID{}, false, err
	}
	if pbscommon.IsLinkEntry(dir, fi) {
		return folderID{}, true, nil
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return folderID{}, false, errors.New("the system gives no identity for it")
	}
	// Dev is not of the same type on every system.
	return folderID{volume: uint64(st.Dev), file: st.Ino}, false, nil
}
