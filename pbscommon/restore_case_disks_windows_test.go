//go:build windows

package pbscommon

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func init() {
	namesKnown = func(dir string) bool {
		fs := fsOfDir(dir)
		return (fs == "NTFS" || fs == "ReFS") && !onAShare(dir)
	}
}

// Which names count as one on each kind of disk, whatever disk this is.
func TestFoldNameOfEachDisk(t *testing.T) {
	for _, c := range []struct {
		a, b             string
		ntfs, exfat, fat bool
	}{
		{"a.txt", "A.TXT", true, true, true},
		{"a.txt", "b.txt", false, false, false},
		// The Greek final sigma, then the Kelvin sign; σ and Σ are one everywhere.
		{"ΟΔΟΣ.txt", "οδος.txt", false, true, true},
		{"ΟΔΟΣ.txt", "οδοσ.txt", true, true, true},
		{"k.txt", "K.txt", false, true, true},
		{"a file with a long name İ", "a file with a long name I", false, false, false},
		{"a.b.c", "A.B.C", true, true, true},
		{"", "", true, true, true},
	} {
		for disk, f := range map[string]struct {
			fold func(string) string
			one  bool
		}{"NTFS": {foldName, c.ntfs}, "exFAT": {foldNameExFAT, c.exfat}, "FAT": {foldNameFAT, c.fat}} {
			if got := f.fold(c.a) == f.fold(c.b); got != f.one {
				t.Errorf("%s: %+q and %+q one name: %v", disk, c.a, c.b, got)
			}
		}
	}
	for name, want := range map[string]bool{"a.txt": true, "a": true, "longername.txt": false, "a.html": false, "a b.txt": false, "a.b.c": false, ".txt": false, "": false} {
		if fits83(name) != want {
			t.Errorf("%q fits 8.3: %v", name, !want)
		}
	}
}

// No two letters or digits a person types count as one by the old code page,
// whichever it is here.
func TestPlainLettersStayApart(t *testing.T) {
	seen := map[string]rune{}
	for _, c := range "abcdefghijklmnopqrstuvwxyz0123456789_-" {
		f := foldNameFAT(string(c))
		if o, ok := seen[f]; ok {
			t.Errorf("%c and %c count as one", o, c)
		}
		seen[f] = c
	}
}

// For every letter of the scripts with upper and lower case: when the disk says
// that a name is there already, the rule of that disk says the same. Otherwise
// one file would silently take the place of another.
func TestEveryLetterOnThisDisk(t *testing.T) {
	var letters []rune
	for _, r := range [][2]rune{{0x21, 0x7e}, {0xa1, 0x24f}, {0x250, 0x2af}, {0x370, 0x58f}, {0x10a0, 0x10ff}, {0x1d79, 0x1d7d}, {0x1e00, 0x1fff}, {0x2100, 0x218f}, {0x24b6, 0x24e9}, {0x2c00, 0x2d2f}, {0xa640, 0xa7ff}, {0xff21, 0xff5a}} {
		for c := r[0]; c <= r[1]; c++ {
			letters = append(letters, c)
		}
	}
	for _, form := range []string{"x%cx.t", "%c, a name that does not fit"} {
		dir := t.TempDir()
		_, _, fold := folderOnDisk(OSPath(dir))
		made, holder, refused, more, full := 0, map[string]string{}, 0, 0, 0
		for _, c := range letters {
			name := fmt.Sprintf(form, c)
			p := filepath.Join(dir, name)
			if filepath.Base(p) != name || c == ':' {
				continue
			}
			h, err := os.OpenFile(OSPath(p), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
			if err == nil {
				_ = h.Close()
				made++
				if o := holder[fold(name)]; o != "" {
					more++
					if namesKnown(dir) {
						t.Errorf("%+q and %+q are two names here and count as one", o, name)
					}
				}
				holder[fold(name)] = name
				continue
			}
			if !os.IsExist(err) {
				refused++ // not allowed in a name
				continue
			}
			there := nameOnDisk(OSPath(p))
			if there == "" {
				// The lookup finds a name by its short name too: nothing found is
				// FAT with no short name left to give, not a name that is one.
				full++
				continue
			}
			if fold(there) != fold(name) {
				t.Errorf("%+q is %+q here and they count as two", name, there)
			}
		}
		t.Logf("%s%s, %q: %d names made of %d letters, %d not allowed, %d refused for want of a short name, %d with a place of their own count as one with another", fsOfDir(dir), map[bool]string{true: " share"}[onAShare(dir)], form, made, len(letters), refused, full, more)
		if made < 1000 {
			t.Errorf("only %d names made", made)
		}
	}
}

func fsOfDir(dir string) string {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return ""
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	return fsOf(h)
}

func onAShare(dir string) bool {
	path, _, _ := folderOnDisk(OSPath(dir))
	return strings.HasPrefix(path, `\Device\Mup\`)
}
