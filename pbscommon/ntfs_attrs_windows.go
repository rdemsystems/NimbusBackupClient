//go:build windows

package pbscommon

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	fsctlSetSparse      = 0x900C4
	fsctlSetCompression = 0x9C040
	compressionNone     = 0 // COMPRESSION_FORMAT_NONE
	compressionDefault  = 1 // COMPRESSION_FORMAT_DEFAULT
)

// markSparse marks an open, still empty file as sparse (FSCTL_SET_SPARSE) so
// that NTFS leaves a hole wherever a restore skips over zeros. It reports
// whether the file system took it (NTFS, ReFS; not FAT or exFAT).
func markSparse(f *os.File) bool {
	var n uint32
	return windows.DeviceIoControl(windows.Handle(f.Fd()), fsctlSetSparse, nil, 0, nil, 0, &n, nil) == nil
}

// ApplyCompression turns NTFS compression on for the file or folder at path
// (FSCTL_SET_COMPRESSION, the default format), as it was when backed up. A
// folder's setting is what files made in it later start with. Nothing is done
// when it is compressed already. A read-only file is made writable for the
// moment.
func ApplyCompression(path string) (bool, error) {
	return setCompression(path, true)
}

// ClearCompression turns NTFS compression off for the file or folder at path
// (COMPRESSION_FORMAT_NONE), for one that was not compressed when backed up and
// started compressed because the folder it was restored into is (a file made
// in a compressed folder is compressed). Nothing is done when it is not
// compressed.
func ClearCompression(path string) (bool, error) {
	return setCompression(path, false)
}

func setCompression(path string, on bool) (bool, error) {
	op := APIPath(path)
	p, err := windows.UTF16PtrFromString(op)
	if err != nil {
		return false, err
	}
	attrs, err := windows.GetFileAttributes(p)
	if err != nil {
		return false, err
	}
	if (attrs&windows.FILE_ATTRIBUTE_COMPRESSED != 0) == on {
		return false, nil
	}
	if attrs&windows.FILE_ATTRIBUTE_READONLY != 0 {
		_ = windows.SetFileAttributes(p, attrs&^windows.FILE_ATTRIBUTE_READONLY)
		defer windows.SetFileAttributes(p, attrs)
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(h)
	format := uint16(compressionNone)
	if on {
		format = compressionDefault
	}
	var n uint32
	if err := windows.DeviceIoControl(h, fsctlSetCompression, (*byte)(unsafe.Pointer(&format)), 2, nil, 0, &n, nil); err != nil {
		return false, err
	}
	return true, nil
}
