//go:build windows

package main

import (
	"os"

	"golang.org/x/sys/windows"
	"pbscommon"
)

// systemPlacedLink is false on Windows: no link above a set's folder is
// accepted. Windows places none above the folders people keep their files
// in, and the owner of a junction says nothing of who may change it (one an
// administrator made in a user's folder takes that user's rights, so the
// user can point it elsewhere, or rename another into its place).
func systemPlacedLink(string, os.FileInfo) bool { return false }

// readFolderID is the identity of dir itself (never what it leads to): its
// volume serial number and file index, read from a handle opened on it,
// with link set, and no identity, when it is a junction or symbolic link.
func readFolderID(dir string) (id folderID, link bool, err error) {
	fi, err := os.Lstat(pbscommon.OSPath(dir))
	if err != nil {
		return folderID{}, false, err
	}
	if pbscommon.IsLinkEntry(dir, fi) {
		return folderID{}, true, nil
	}
	name, err := windows.UTF16PtrFromString(pbscommon.OSPath(dir))
	if err != nil {
		return folderID{}, false, err
	}
	// The reparse point itself if one was put there since the Lstat: its
	// identity is then not the folder's.
	h, err := windows.CreateFile(name, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return folderID{}, false, err
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return folderID{}, false, err
	}
	return folderID{volume: uint64(info.VolumeSerialNumber), file: uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)}, false, nil
}
