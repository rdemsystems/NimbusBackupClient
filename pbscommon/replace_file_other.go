//go:build !windows

package pbscommon

import (
	"errors"
	"io/fs"
	"os"
)

// replaceFile moves the finished temporary file over the restore target. On
// Unix a rename replaces a read-only file (only the folder's permission
// matters). A target that is immutable, append only or may not be removed
// refuses the rename: its flags are cleared (unlockOS) and the rename tried
// once more; if that still fails they are put back, so the old file is left
// as it was. The flags recorded in the backup are applied to the new file
// afterwards, as for any other file. See replace_file_windows.go.
func replaceFile(tmp, dst string) error {
	err := os.Rename(tmp, dst)
	if err == nil || unlockOS == nil || !errors.Is(err, fs.ErrPermission) {
		return err
	}
	cleared, ok := unlockOS(dst)
	if !ok {
		return err
	}
	if rerr := os.Rename(tmp, dst); rerr != nil {
		relockOS(dst, cleared)
		return rerr
	}
	return nil
}

func removeAside(aside string) error { return os.Remove(aside) }

// createPartFile makes the temporary file a restored file's content goes to,
// in dir. A folder whose flags stop anything being written into it (an
// immutable folder from an earlier restore, a protected one restored over,
// such as the target itself) has them cleared, once per extraction (u), and
// the file made again. They are put back at the end of the restore
// (RelockFolderFlags), unless the backup's own flags for the folder, applied
// with its other details, protect it by then.
func createPartFile(dir, pattern string, u *flagUnlocks) (*os.File, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err == nil || u == nil || !errors.Is(err, fs.ErrPermission) || !u.open(dir) {
		return f, err
	}
	return os.CreateTemp(dir, pattern)
}
