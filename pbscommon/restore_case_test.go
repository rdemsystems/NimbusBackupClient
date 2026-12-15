package pbscommon

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// caseEntry is an entry of caseArchive: a file, or a folder (name ending in /),
// a symbolic link or a hard link to another entry.
type caseEntry struct{ name, link, hard string }

// caseArchive makes an archive whose names may differ only in case, on a disk
// that need not keep them apart: it is made with other names of the same length,
// which are then replaced. A file holds "in " and its path. Each name is at
// least five bytes, and the entries come in the order given.
func caseArchive(t *testing.T, entries []caseEntry) []byte {
	t.Helper()
	src := t.TempDir()
	var real, fake []string
	stand := func(path string) string {
		parts := strings.Split(strings.TrimSuffix(path, "/"), "/")
		for i, p := range parts {
			k := -1
			for j, r := range real {
				if r == p {
					k = j
				}
			}
			if k < 0 {
				if len(p) < 5 {
					t.Fatalf("%q is too short", p)
				}
				k = len(real)
				real = append(real, p)
				fake = append(fake, fmt.Sprintf("q%02dq", k)+strings.Repeat("z", len(p)-4))
			}
			parts[i] = fake[k]
		}
		return filepath.Join(src, filepath.Join(parts...))
	}
	for _, e := range entries {
		p := stand(e.name)
		var err error
		switch {
		case e.link != "":
			if err = os.Symlink(e.link, p); err != nil {
				t.Skipf("no symbolic links here: %v", err)
			}
		case e.hard != "":
			if err = os.Link(stand(e.hard), p); err != nil {
				t.Skipf("no hard links here: %v", err)
			}
		case strings.HasSuffix(e.name, "/"):
			err = os.MkdirAll(p, 0o755)
		default:
			if err = os.MkdirAll(filepath.Dir(p), 0o755); err == nil {
				err = os.WriteFile(p, []byte("in "+e.name), 0o644)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	archive, _ := writeTestArchive(t, src, false)
	for i := range real {
		if !bytes.Contains(archive, []byte(fake[i])) {
			t.Fatalf("%s is not in the archive", fake[i])
		}
		archive = bytes.ReplaceAll(archive, []byte(fake[i]), []byte(real[i]))
	}
	return archive
}

// oneName reports whether a and b are one name in dir.
func oneName(t *testing.T, dir, a, b string) bool {
	t.Helper()
	d, err := os.MkdirTemp(dir, "probe")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(d)
	writeFiles(t, d, map[string]string{a: "x"})
	_, err = os.Lstat(filepath.Join(d, b))
	return err == nil
}

// namesKnown reports whether the restore knows exactly which names are one on
// the disk dir is on; a test for macOS says otherwise for some.
var namesKnown = func(dir string) bool { return true }

// Every file is written when it has a place of its own and reported when it
// has not, on every run, and none takes the place of another. How many places
// there are is asked of the system, by making the same files in a second folder.
func TestNamesThatAreOneHere(t *testing.T) {
	for name, files := range map[string][]string{
		"names":           {"READ.txt", "Read.txt", "read.txt"},
		"folders":         {"Folder/a.txt", "folder/a.txt", "folder/b.txt"},
		"two levels":      {"Folder/Below/a.txt", "Folder/below/a.txt", "folder/Below/a.txt", "folder/below/a.txt"},
		"accents":         {"café.txt", "café.txt", "CAFÉ.txt"},
		"accented folder": {"café/a.txt", "café/a.txt"},
		"two accents":     {"ạ̇.txt", "ạ̇.txt", "ạ̇.txt"},
		"greek":           {"ΟΔΟΣ.txt", "οδος.txt", "οδοσ.txt"},
		"sharp s":         {"straße.txt", "strasse.txt", "STRASSE.txt", "straẞe.txt"},
		"k, s and i":      {"k.txt", "K.txt", "K.txt", "s.txt", "ſ.txt", "i.txt", "I.txt", "İ.txt", "ı.txt"},
		"ligature":        {"ﬁle.txt", "file.txt", "FILE.txt"},
		"other alphabets": {"Ж.txt", "ж.txt", "Ա.txt", "ա.txt", "가.txt", "가.txt", "\U00010400.txt", "\U00010428.txt"},
	} {
		var entries []caseEntry
		for _, f := range files {
			// A name of at least five bytes each, "a.txt" included.
			entries = append(entries, caseEntry{name: f})
		}
		archive := caseArchive(t, entries)
		for _, parallel := range []bool{false, true} {
			for _, overwrite := range []bool{false, true} {
				dest, twin, places := t.TempDir(), t.TempDir(), 0
				for _, f := range files {
					p := filepath.Join(twin, filepath.FromSlash(f))
					if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
						t.Fatal(err)
					}
					if h, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644); err == nil {
						places++
						_ = h.Close()
					} else if !os.IsExist(err) {
						t.Fatal(err)
					}
				}
				for run := 1; run <= 2; run++ {
					there, failed := 0, 0
					for _, f := range extractWith(t, archive, dest, parallel, overwrite, nil) {
						if f.IsDir {
							continue
						}
						if f.Skipped && !f.Expected {
							failed++
							if why := f.SkipReason(); !strings.Contains(why, "only in case") && !strings.Contains(why, "accents") {
								t.Errorf("%s: %s: %s", name, f.Path, why)
							}
							continue
						}
						there++
						rel, err := filepath.Rel(dest, f.Path)
						if err != nil {
							t.Fatal(err)
						}
						if b, err := os.ReadFile(f.Path); err != nil || string(b) != "in "+filepath.ToSlash(rel) {
							t.Errorf("%s: %+q holds %+q (%v)", name, rel, b, err)
						}
					}
					// Never more than there are places: that is a file lost. Fewer
					// only on the disks whose rules are not known to the letter.
					if there > places || there+failed != len(files) || (there < places && namesKnown(dest)) {
						t.Errorf("%s parallel=%v overwrite=%v run %d: %d there and %d reported, want %d and %d", name, parallel, overwrite, run, there, failed, places, len(files)-places)
					}
				}
			}
		}
	}
}

// With names that differ only in case, of a file and a folder too, the second is
// reported on every run, whatever kinds may be overwritten.
func TestCaseClashWhenTheFirstIsThere(t *testing.T) {
	archive := caseArchive(t, []caseEntry{{name: "Abcde"}, {name: "Build/inside"}, {name: "abcde"}, {name: "build"}})
	want := ""
	if oneName(t, t.TempDir(), "Abcde", "abcde") {
		want = "abcde build"
	}
	for _, parallel := range []bool{false, true} {
		for _, kinds := range []*OverwriteKinds{nil, {Symlinks: true}, {Files: true}} {
			dest := t.TempDir()
			for run := 1; run <= 3; run++ {
				files := extractWith(t, archive, dest, parallel, false, kinds)
				if got := failedNames(files); got != want {
					t.Errorf("parallel=%v %+v run %d: reported %q, want %q", parallel, kinds, run, got, want)
				}
				if b, err := os.ReadFile(filepath.Join(dest, "Abcde")); err != nil || string(b) != "in Abcde" {
					t.Errorf("parallel=%v %+v run %d: Abcde holds %q (%v)", parallel, kinds, run, b, err)
				}
			}
		}
	}
}

// A symbolic or hard link whose name is a file's here never replaces it, nor the
// file the link, also while a worker is still writing the file.
func TestCaseClashOfLinksAndFiles(t *testing.T) {
	one := oneName(t, t.TempDir(), "Abcde", "abcde")
	for name, entries := range map[string][]caseEntry{
		"link after file":      {{name: "Abcde"}, {name: "abcde", link: "other"}},
		"link before file":     {{name: "Abcde", link: "other"}, {name: "abcde"}},
		"hard link after file": {{name: "0other"}, {name: "Abcde"}, {name: "abcde", hard: "0other"}},
		"hard link and link":   {{name: "0other"}, {name: "Abcde", link: "nothing"}, {name: "abcde", hard: "0other"}},
	} {
		t.Run(name, func(t *testing.T) {
			archive := caseArchive(t, entries)
			for round := 0; round < 10; round++ {
				for _, parallel := range []bool{false, true} {
					for _, overwrite := range []bool{false, true} {
						dest := t.TempDir()
						files := extractWith(t, archive, dest, parallel, overwrite, nil)
						made, failed := 0, 0
						for _, f := range files {
							if f.IsDir { // the destination itself
								continue
							}
							if f.Skipped {
								failed++
								continue
							}
							made++
							fi, err := os.Lstat(f.Path)
							if err != nil {
								t.Fatal(err)
							}
							if link := fi.Mode()&os.ModeSymlink != 0; link != (f.LinkTarget() != "") {
								t.Errorf("parallel=%v overwrite=%v: %s is a link: %v", parallel, overwrite, f.Path, link)
							} else if b, err := os.ReadFile(f.Path); !link && f.HardlinkTo() == "" && (err != nil || string(b) != "in "+filepath.Base(f.Path)) {
								t.Errorf("parallel=%v overwrite=%v: %s holds %q (%v)", parallel, overwrite, f.Path, b, err)
							}
						}
						left := len(strings.Fields(dirNames(t, dest)))
						if (failed == 1) != one || made != left || made+failed != len(entries) {
							t.Errorf("parallel=%v overwrite=%v: %d made, %d reported, %d there; one name here: %v", parallel, overwrite, made, failed, left, one)
						}
					}
				}
			}
		})
	}
}

// A folder whose name is here that of a symbolic link of the backup: nothing is
// written through the link, and what the link leads to is left as it is, on the
// first run and later, whatever may be overwritten.
func TestFolderThatIsALinkHere(t *testing.T) {
	outside := t.TempDir()
	archive := caseArchive(t, []caseEntry{{name: "Folder", link: outside}, {name: "folder/inside"}, {name: "folder/below/inside"}})
	if runtime.GOOS != "windows" {
		if err := os.Chmod(outside, 0o711); err != nil {
			t.Fatal(err)
		}
	}
	before, err := os.Stat(outside)
	if err != nil {
		t.Fatal(err)
	}
	one := oneName(t, t.TempDir(), "Folder", "folder")
	for _, parallel := range []bool{false, true} {
		for _, kinds := range []OverwriteKinds{{}, {Files: true}, {Symlinks: true}, OverwriteAll()} {
			dest := t.TempDir()
			for run := 1; run <= 3; run++ {
				files := extractWith(t, archive, dest, parallel, false, &kinds)
				if names := dirNames(t, outside); names != "" {
					t.Fatalf("parallel=%v %+v run %d: written outside the destination: %s", parallel, kinds, run, names)
				}
				after, err := os.Stat(outside)
				if err != nil {
					t.Fatal(err)
				}
				if after.Mode() != before.Mode() || !after.ModTime().Equal(before.ModTime()) {
					t.Errorf("parallel=%v %+v run %d: the folder the link leads to was %v %v, is %v %v", parallel, kinds, run, before.Mode(), before.ModTime(), after.Mode(), after.ModTime())
				}
				if one && failedNames(files) == "" {
					t.Errorf("parallel=%v %+v run %d: nothing reported: %+v", parallel, kinds, run, files)
				}
			}
		}
	}
}
