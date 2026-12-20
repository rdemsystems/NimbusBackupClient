package main

import (
	"path/filepath"

	"golang.org/x/sys/windows"

	"pbscommon"
)

// finalPath is the existing file or folder p as Windows reaches it: every
// symbolic link and junction followed (filepath.EvalSymlinks has not
// followed junctions since Go 1.23), short (8.3) names made long and the
// capitals as they are on disk. It opens p (attributes only), so call it
// only for a way the link check has allowed.
func finalPath(p string) (string, error) {
	name, err := windows.UTF16PtrFromString(pbscommon.LongPath(p))
	if err != nil {
		return "", err
	}
	h, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	const volumeNameDOS = 0
	buf := make([]uint16, 512)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), volumeNameDOS)
		if err != nil {
			return "", err
		}
		if int(n) < len(buf) {
			return filepath.Clean(plainPath(windows.UTF16ToString(buf[:n]))), nil
		}
		buf = make([]uint16, n+1)
	}
}
