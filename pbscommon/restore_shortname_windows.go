//go:build windows

package pbscommon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// A file may really be called longfi~1.txt, which is also the short (8.3) name
// Windows gives longfilename.txt by itself. Both lead to the same place, so
// restoring the first would silently replace the second, and a folder progra~1
// would be taken for Program Files and its files mixed with those. The short
// name is taken away from a file this restore made (the recorded ones are put
// back at the end, see shortNames); anything else that has the name, and any
// folder, stays as it is and the entry is reported as failed.

// How long a file that another thread has open for a moment is tried again.
const (
	busyTries = 25
	busyWait  = 20 * time.Millisecond
)

// whileBusy calls fn until it fails for another reason than a file in use.
func whileBusy(fn func() error) error {
	var err error
	for try := 0; try < busyTries; try++ {
		if err = fn(); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			return err
		}
		time.Sleep(busyWait)
	}
	return err
}

// isShortNameOfAnother reports whether path leads to a file or folder of
// another name, which has the last name of path as its short name.
func isShortNameOfAnother(path string) bool {
	base := filepath.Base(path)
	if !strings.Contains(base, "~") {
		return false
	}
	there := nameOnDisk(path)
	if there == "" {
		return false
	}
	_, _, fold := folderOnDisk(filepath.Dir(path))
	return fold(there) != fold(base)
}

// shortNameInWay makes the names of the entry free where one of them is the
// short name of something else, or says why the entry cannot be restored. Only
// names that come from the archive are looked at: the destination itself may be
// given by a short name. Called from the walk, never from a worker.
func (pr *restoreNames) shortNameInWay(archivePath, fullPath string) string {
	if !strings.Contains(archivePath, "~") {
		return ""
	}
	names := strings.Split(archivePath, "/")
	var paths []string
	for p, i := fullPath, len(names)-1; i >= 0 && filepath.Base(p) == names[i]; i-- {
		if strings.Contains(names[i], "~") {
			paths = append(paths, p)
		}
		p = filepath.Dir(p)
	}
	if len(paths) == 0 {
		return ""
	}
	// No worker places a file meanwhile: it may be the one that has the name.
	pr.placing.Lock()
	defer pr.placing.Unlock()
	for i := len(paths) - 1; i >= 0; i-- { // from the top
		if err := freeShortName(paths[i], "", func(holder string) bool {
			if pr.caseNames == nil {
				return false
			}
			v, noted := pr.caseNames[pr.casePlace(holder)]
			return noted && v&caseKept == 0
		}); err != nil {
			return err.Error()
		}
	}
	return ""
}

// freeShortName takes the name of path from a file that has it as its short
// name, when mine says that file may lose it. The file called tmp is the one
// about to be given that name: its having it does no harm.
func freeShortName(path, tmp string, mine func(holder string) bool) error {
	if !isShortNameOfAnother(path) {
		return nil
	}
	base, there := filepath.Base(path), nameOnDisk(path)
	if there == tmp {
		return nil
	}
	inUse := fmt.Sprintf("%s is also the short (8.3) name of %s, which is in the same folder", base, there)
	holder := filepath.Join(filepath.Dir(path), there)
	fi, err := os.Lstat(OSPath(holder))
	if err != nil || fi.IsDir() || !mine(holder) {
		return fmt.Errorf("%s and was not changed: restore to another folder", inUse)
	}
	err = whileBusy(func() error { return applyShortName(holder, "") })
	if err == nil && isShortNameOfAnother(path) {
		err = errors.New("it still has it")
	}
	if err != nil {
		return fmt.Errorf("%s and it could not be taken away (%v): restore one of them to another folder, or run the restore as administrator", inUse, err)
	}
	return nil
}

// putInPlace gives a written temporary file its final name, in the place of the
// file that has it, but never of one that only has it as its short name. The
// walk has looked at that already (shortNameInWay) unless looked is false; a
// file another worker has placed since may have been given it. Other files wait
// while such a name is looked at and taken.
func (pr *restoreNames) putInPlace(tmp, osp, fullPath string, looked bool) error {
	if !strings.Contains(filepath.Base(fullPath), "~") {
		pr.placing.RLock()
		defer pr.placing.RUnlock()
		return replaceFile(tmp, osp)
	}
	pr.placing.Lock()
	defer pr.placing.Unlock()
	if err := freeShortName(fullPath, filepath.Base(tmp), func(string) bool { return looked }); err != nil {
		return err
	}
	return replaceFile(tmp, osp)
}

// timeBeforePlacing sets the modification time of a written file while it has
// its temporary name, and reports whether it did. Afterwards another thread may
// have the file open to change its short name, and setting the time would fail.
// An encrypted (EFS) file is made anew when it is placed and gets it then.
func (pr *PXARReader) timeBeforePlacing(rawEFS bool, tmp string, e PXARTreeEntry) bool {
	return !rawEFS && len(pr.setFileTime(tmp, e)) == 0
}

// setFileTime gives a restored file its recorded modification time; the note
// says why it could not.
func (pr *PXARReader) setFileTime(osp string, e PXARTreeEntry) []string {
	if pr.keepNewTimes || !e.ModTimeSet && e.ModTime == 0 { // 0 from the archive = 1970-01-01; negative = pre-1970
		return nil
	}
	t := time.Unix(e.ModTime, int64(e.ModNanos))
	if err := whileBusy(func() error { return setTimesShared(osp, t) }); err != nil {
		return []string{fmt.Sprintf("modification time not put back: %v", err)}
	}
	return nil
}

// setTimesShared is os.Chtimes with a handle that lets the file be renamed and
// deleted meanwhile. Go's own opens it without, and over a network share Windows
// may keep that handle a moment after it is closed: the file could then not be
// given its name ("Access is denied").
func setTimesShared(osp string, t time.Time) error {
	p, err := windows.UTF16PtrFromString(LongPath(osp))
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.FILE_WRITE_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return &os.PathError{Op: "chtimes", Path: osp, Err: err}
	}
	defer windows.CloseHandle(h)
	ft := windows.NsecToFiletime(t.UnixNano())
	return windows.SetFileTime(h, nil, &ft, &ft)
}
