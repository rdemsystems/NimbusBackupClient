//go:build windows

package pbscommon

import "golang.org/x/sys/windows"

// dirCaseSensitive reports whether the folder at osp is case sensitive (the
// Windows per-folder flag). A folder it cannot open or ask counts as not.
func dirCaseSensitive(osp string) bool {
	p, err := windows.UTF16PtrFromString(osp)
	if err != nil {
		return false
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	return queryCaseSensitive(h)
}
