//go:build windows

package main

import (
	"encoding/binary"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
	"pbscommon"
)

// systemPlacedLink is false on Windows: no link above a set's folder is
// accepted. Windows places none above the folders people keep their files
// in, and the owner of a junction says nothing of who may change it (one an
// administrator made in a user's folder takes that user's rights, so the
// user can point it elsewhere, or rename another into its place).
func systemPlacedLink(string, os.FileInfo) bool { return false }

// Classes of GetFileInformationByHandleEx (FILE_INFO_BY_HANDLE_CLASS).
const (
	fileAttributeTagInfoClass = 9  // FileAttributeTagInfo
	fileIDInfoClass           = 18 // FileIdInfo
)

// reparseNameSurrogate is the bit of a reparse tag that says it names
// another place: junctions and symbolic links have it (pbscommon.IsLinkEntry).
const reparseNameSurrogate = 0x20000000

// readFolderID is the identity of dir itself (never what it leads to): its
// volume serial number and file ID, read from a handle opened on it, with
// link set, and no identity, when it is a junction or symbolic link (looked
// at both by name and on the handle, as one can be put there between the
// two). The 128 bit file ID of FILE_ID_INFO, with the volume's 64 bit serial
// number, where the file system gives it (ReFS has file IDs no 64 bit index
// holds); the 64 bit file index otherwise.
func readFolderID(dir string) (id folderID, link bool, err error) {
	fi, err := os.Lstat(pbscommon.OSPath(dir))
	if err != nil {
		return folderID{}, false, err
	}
	if pbscommon.IsLinkEntry(dir, fi) {
		return folderID{}, true, nil
	}
	return openedFolderID(dir)
}

// openedFolderID is readFolderID's look at the handle: dir opened itself
// (a reparse point in its place is opened, not followed), refused as a link
// when the handle is a junction or symbolic link (a name surrogate tag).
func openedFolderID(dir string) (id folderID, link bool, err error) {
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
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		tag, err := handleReparseTag(h)
		if err != nil {
			return folderID{}, false, err
		}
		if tag&reparseNameSurrogate != 0 {
			return folderID{}, true, nil
		}
	}
	var fid struct {
		VolumeSerialNumber uint64
		FileID             [16]byte
	}
	if windows.GetFileInformationByHandleEx(h, fileIDInfoClass, (*byte)(unsafe.Pointer(&fid)), uint32(unsafe.Sizeof(fid))) == nil {
		return folderID{
			volume: fid.VolumeSerialNumber,
			file:   binary.LittleEndian.Uint64(fid.FileID[:8]),
			fileHi: binary.LittleEndian.Uint64(fid.FileID[8:]),
		}, false, nil
	}
	return folderID{volume: uint64(info.VolumeSerialNumber), file: uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)}, false, nil
}

// handleReparseTag is the reparse tag of the file open as h
// (FileAttributeTagInfo).
func handleReparseTag(h windows.Handle) (uint32, error) {
	var info struct{ FileAttributes, ReparseTag uint32 }
	if err := windows.GetFileInformationByHandleEx(h, fileAttributeTagInfoClass, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		return 0, err
	}
	return info.ReparseTag, nil
}
