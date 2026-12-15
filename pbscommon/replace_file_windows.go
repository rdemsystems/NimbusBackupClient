//go:build windows

package pbscommon

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows"
)

// replaceFile moves the finished temporary file over the restore target.
//
// Windows will not replace a file that has the read-only attribute (the
// rename fails with "Access is denied"), so a second restore over an earlier
// one, or a Roll back, failed on every read-only file, including the
// read-only .proxmox_backup_client_meta.json in each backup. When the plain
// rename fails and the target is a read-only regular file, the attribute is
// cleared and the rename tried once more; if that still fails the attribute
// is put back, so the old file is left as it was. The attributes recorded in
// the backup are applied to the new file afterwards, as for any other file.
//
// Nor will it replace a file that is open, and over a network share it may
// keep a file open for a moment after this restore has closed it: there the
// rename is tried again for about a second (renameRetried counts it). On a
// local disk a refusal stays a refusal, so it is not waited for: a file held
// open by a program, or one that may not be deleted, fails at once.
//
// placeRename and placeOnAShare are variables for the tests.
func replaceFile(tmp, dst string) error {
	err := renameWhileHeld(tmp, dst)
	if err == nil {
		return nil
	}
	fi, lerr := os.Lstat(dst)
	if lerr != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o200 != 0 {
		return err // not a read-only file: a different problem
	}
	if os.Chmod(dst, 0o666) != nil {
		return err
	}
	if rerr := renameWhileHeld(tmp, dst); rerr != nil {
		_ = os.Chmod(dst, fi.Mode().Perm())
		return rerr
	}
	return nil
}

// renameRetried counts the renames that succeeded only when tried again.
var renameRetried atomic.Int64

var (
	placeRename   = os.Rename
	placeOnAShare = func(dir string) bool {
		p, _, _ := folderOnDisk(dir)
		return strings.HasPrefix(p, `\Device\Mup\`)
	}
)

func renameWhileHeld(tmp, dst string) error {
	err := placeRename(tmp, dst)
	if err == nil || !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return err
	}
	if fi, lerr := os.Lstat(dst); lerr != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o200 == 0 {
		return err // nothing there, not a file, or read-only: the caller's case
	}
	if !placeOnAShare(filepath.Dir(dst)) {
		return err
	}
	for try := 0; try < 2*busyTries; try++ {
		time.Sleep(busyWait)
		if err = placeRename(tmp, dst); err == nil {
			renameRetried.Add(1)
			return nil
		}
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return err
		}
	}
	return err
}

func removeAside(aside string) error {
	fi, lerr := os.Lstat(aside)
	clearReadOnlyAttr(aside)
	err := os.Remove(aside)
	if err != nil && lerr == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o200 == 0 {
		_ = os.Chmod(aside, fi.Mode().Perm()) // it goes back as it was
	}
	return err
}

// createPartFile makes the temporary file a restored file's content goes to,
// in dir (replace_file_other.go clears protective folder flags on Unix;
// Windows folders have none that stop it).
func createPartFile(dir, pattern string, _ *flagUnlocks) (*os.File, error) {
	return os.CreateTemp(dir, pattern)
}
