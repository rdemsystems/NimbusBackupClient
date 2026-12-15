//go:build darwin

package pbscommon

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// pathSeps are the characters that separate the names of a path.
const pathSeps = "/"

// pcCaseSensitive is _PC_CASE_SENSITIVE of <sys/unistd.h>.
const pcCaseSensitive = 11

// folderOnDisk returns what tells the folder at osp from every other, the same
// by whatever case or link it was reached ("" when it cannot be asked), and
// whether its volume is case sensitive (macOS has no such setting for a folder;
// the disk of a new Mac is not).
func folderOnDisk(osp string) (id string, sensitive bool, fold func(string) string) {
	fi, err := os.Stat(osp)
	if err != nil {
		return "", false, foldName
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return "", false, foldName
	}
	v, err := unix.Pathconf(osp, pcCaseSensitive)
	return fmt.Sprintf("%d:%d", st.Dev, st.Ino), err == nil && v == 1, foldName
}

// nameOnDisk returns the name, as it is stored, of the file or folder osp
// leads to, "" when there is none. It reads the folder: only for messages.
func nameOnDisk(osp string) string {
	if _, err := os.Lstat(osp); err != nil {
		return ""
	}
	d, err := os.Open(filepath.Dir(osp))
	if err != nil {
		return ""
	}
	defer d.Close()
	names, err := d.Readdirnames(-1)
	if err != nil {
		return ""
	}
	base, folded := filepath.Base(osp), ""
	stored, fold := storedForm(base), foldName(base)
	for _, n := range names {
		if storedForm(n) == stored {
			return n
		}
		if foldName(n) == fold {
			folded = n
		}
	}
	return folded
}

// storedForm returns a text that is the same for all spellings of a name that
// are one name even on a case-sensitive volume: macOS takes an accented letter
// stored as one character and as a letter with its accent as the same.
func storedForm(name string) string {
	if isASCII(name) {
		return name
	}
	return norm.NFD.String(name)
}

// foldName returns a text that is the same for all names that are one name on
// a volume that is not case sensitive. It is for comparing only. These are the
// rules of APFS. HFS+, exFAT and FAT keep a few more names apart (one with ß
// and one with ss): there the second is reported though it would have fitted.
func foldName(name string) string {
	if isASCII(name) {
		return strings.ToLower(name)
	}
	return norm.NFD.String(cases.Fold().String(norm.NFD.String(name)))
}

// widestFold is the rule for a folder that cannot be asked: foldName already
// takes in the rules of every disk a Mac writes to.
func widestFold(name string) string { return foldName(name) }

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// spelledFolder returns dir with its names as they are stored.
func spelledFolder(dir, _ string) string {
	up := filepath.Dir(dir)
	if up == dir {
		return dir
	}
	name := filepath.Base(dir)
	if n := nameOnDisk(dir); n != "" {
		name = n
	}
	return filepath.Join(spelledFolder(up, ""), name)
}

// caseElse is what else can be done about two names that differ only in case.
func caseElse(string) string { return ", or to a case-sensitive disk" }
