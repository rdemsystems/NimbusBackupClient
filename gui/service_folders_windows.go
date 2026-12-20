package main

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// finalPath is the existing file or folder p as Windows reaches it: every
// symbolic link and junction followed (filepath.EvalSymlinks has not
// followed junctions since Go 1.23), short (8.3) names made long and the
// capitals as they are on disk. p is handed to Windows as it is given: the
// caller gives the form the write uses (resolvedPathAs), so the name Windows
// looks up is the same for the check and the write (a plain path loses a dot
// or space at the end of a name; the \\?\ form keeps it). It is opened for
// its attributes only, sharing read, write and delete, with backup
// semantics: a file another program holds open, and a folder the service
// may not list, are still followed, and nobody is kept from renaming or
// removing it meanwhile. One open and one lookup for each call. Call it only
// for a way the link check has allowed.
// driveNotReady reports whether err is Windows saying a drive is not ready:
// a card reader or DVD drive with nothing in it.
func driveNotReady(err error) bool {
	return errors.Is(err, windows.ERROR_NOT_READY)
}

func finalPath(p string) (string, error) {
	name, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return "", err
	}
	h, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", &os.PathError{Op: "open", Path: p, Err: err}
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
