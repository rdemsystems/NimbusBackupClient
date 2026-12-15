package imagefs

import (
	"errors"
	"os"
	"path/filepath"
)

// Names keeps the files of one restore out of each other's way. On Windows two
// names of a Linux volume may differ only in case, and one file's name may be
// another's short (8.3) name.
type Names interface {
	// Folder says why the folder archivePath (a path in the volume) cannot be
	// restored as dest, before it is made; "" when it can.
	Folder(archivePath, dest string) string
	// Claim makes the folder a file or link goes into and takes dest for it, or
	// says why not (expected: something is there already and is kept).
	Claim(archivePath, dest string, overwrite bool) (why string, expected bool)
	// Drop gives up a claimed name whose file or link was not made.
	Drop(dest string)
	// Place gives a written temporary file the name it claimed.
	Place(tmp, dest string) error
}

// NewNames and ReplaceWith are set by the app, like OSPath: to
// pbscommon.RestoreNames, and to pbscommon.ReplaceWith, which makes a link with
// mk in the place of what is at osp and puts that back when mk fails.
var (
	NewNames    = func() Names { return plainNames{} }
	ReplaceWith = func(osp string, mk func() error) error {
		if err := os.Remove(osp); err != nil {
			return err
		}
		return mk()
	}
)

type plainNames struct{}

func (plainNames) Folder(string, string) string { return "" }

func (plainNames) Claim(_, dest string, overwrite bool) (why string, expected bool) {
	osd := OSPath(dest)
	if fi, err := os.Lstat(osd); err == nil && !overwrite {
		if fi.IsDir() {
			return "a folder already exists at this path", false
		}
		return "already exists", true
	}
	if err := os.MkdirAll(filepath.Dir(osd), 0o755); err != nil {
		return err.Error(), false
	}
	return "", false
}

func (plainNames) Drop(string) {}

func (plainNames) Place(tmp, dest string) error {
	osd := OSPath(dest)
	if _, err := os.Lstat(osd); err == nil {
		_ = os.Chmod(osd, 0o644) // a read-only file blocks the rename on Windows
	}
	return os.Rename(tmp, osd)
}

// MakeLink makes the link dest with mk, in the place of a file or link that is
// there (the caller has asked Claim), never of a folder.
func MakeLink(dest string, mk func() error) error {
	osd := OSPath(dest)
	fi, err := os.Lstat(osd)
	if err != nil {
		return mk()
	}
	if fi.IsDir() {
		return errors.New("a folder already exists at the link path")
	}
	return ReplaceWith(osd, mk)
}
