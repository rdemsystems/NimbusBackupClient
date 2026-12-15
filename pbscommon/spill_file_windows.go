//go:build windows

package pbscommon

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// createSpillFile makes a temporary file in dir ("" for the system's) that
// Windows deletes when its last handle is closed, which it also does for a
// process that stops or crashes: nothing is left behind.
func createSpillFile(dir string) (*os.File, error) {
	if dir == "" {
		dir = os.TempDir()
	}
	for try := 0; ; try++ {
		var rnd [8]byte
		if _, err := rand.Read(rnd[:]); err != nil {
			return nil, err
		}
		name := filepath.Join(dir, "salvanza-restore-"+hex.EncodeToString(rnd[:])+".tmp")
		p, err := windows.UTF16PtrFromString(APIPath(name))
		if err != nil {
			return nil, err
		}
		h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
			windows.CREATE_NEW, windows.FILE_ATTRIBUTE_TEMPORARY|windows.FILE_FLAG_DELETE_ON_CLOSE, 0)
		if err != nil {
			if errors.Is(err, windows.ERROR_FILE_EXISTS) && try < 10 {
				continue
			}
			return nil, &os.PathError{Op: "create", Path: name, Err: err}
		}
		return os.NewFile(uintptr(h), name), nil
	}
}
