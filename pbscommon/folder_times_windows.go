//go:build windows

package pbscommon

import (
	"fmt"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// setFolderTimes sets a folder's modification time and, when given (FILETIME,
// 0 = leave), its creation and last access time, in one call through a handle
// that opens the folder itself (never a link's target).
func setFolderTimes(osp string, mod time.Time, created, accessed int64) error {
	p, err := windows.UTF16PtrFromString(APIPath(osp))
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.FILE_WRITE_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return fmt.Errorf("open for folder times: %w", err)
	}
	defer windows.CloseHandle(h)
	ft := syscall.NsecToFiletime(mod.UnixNano())
	wt := windows.Filetime{LowDateTime: ft.LowDateTime, HighDateTime: ft.HighDateTime}
	var ct, at *windows.Filetime
	if created > 0 {
		ct = &windows.Filetime{LowDateTime: uint32(created), HighDateTime: uint32(created >> 32)}
	}
	if accessed > 0 {
		at = &windows.Filetime{LowDateTime: uint32(accessed), HighDateTime: uint32(accessed >> 32)}
	}
	if err := windows.SetFileTime(h, ct, at, &wt); err != nil {
		return fmt.Errorf("SetFileTime: %w", err)
	}
	return nil
}
