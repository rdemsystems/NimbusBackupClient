//go:build windows

package pbscommon

import (
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/windows"
)

// readKeyFileNoFollow opens path itself, not what a reparse point at its last
// name leads to (FILE_FLAG_OPEN_REPARSE_POINT), refuses a symbolic link or a
// junction (a name surrogate tag), and reads it. Other reparse points (a
// deduplicated file, a cloud placeholder) hold the file's own data and are
// read.
func readKeyFileNoFollow(path string) ([]byte, error) {
	p, err := windows.UTF16PtrFromString(APIPath(path))
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(h), path)
	defer f.Close()
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return nil, &os.PathError{Op: "stat", Path: path, Err: err}
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 && queryReparseTag(h)&0x20000000 != 0 {
		return nil, keyFileLinkError(path)
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
		return nil, fmt.Errorf("%s is not a plain file", path)
	}
	return io.ReadAll(f)
}
