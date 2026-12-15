//go:build windows

package pbscommon

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// shortNamedDir makes a folder with a long name in a new folder and returns
// its path by the long and by the short name ("" when there are none here).
func shortNamedDir(t *testing.T) (long, short string) {
	t.Helper()
	root := t.TempDir()
	long = filepath.Join(root, "a long folder name")
	if err := os.Mkdir(long, 0o755); err != nil {
		t.Fatal(err)
	}
	name := shortNameOf(long)
	if name == "" {
		// The volume makes none by itself: give it one.
		name = "ALONGF~1"
		if err := applyShortName(long, name); err != nil {
			t.Logf("no short names here: %v", err)
			return long, ""
		}
	}
	return long, filepath.Join(root, name)
}

// caseState is a folder made before the restore, with or without the
// case-sensitive flag (a folder made in one that has it starts with it).
type caseState struct {
	name      string
	sensitive bool
}

func makeCaseState(t *testing.T, dest string, state []caseState) {
	t.Helper()
	for _, d := range state {
		p := filepath.Join(dest, filepath.FromSlash(d.name))
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := setCaseSensitive(p, d.sensitive); err != nil {
			t.Fatal(err)
		}
	}
}

// Files whose paths differ only in case, restored into destinations that keep
// all, some or none of them apart. Each is written when it has a place of its
// own and reported when it has not, and none takes the place of another. How
// many places there are is asked of Windows: the same files made in a second
// folder with the same state, never over one that is there.
func TestCaseVariantsEachInItsPlace(t *testing.T) {
	two := []string{"Dir/a.txt", "dir/a.txt", "dir/A.txt"}
	levels := []string{"Dir/Sub/a.txt", "Dir/sub/a.txt", "dir/Sub/a.txt", "dir/sub/a.txt"}
	for _, c := range []struct {
		name  string
		files []string
		state []caseState
	}{
		{"all apart", two, []caseState{{".", true}}},
		{"folders apart, names not", two, []caseState{{".", true}, {"Dir", false}, {"dir", false}}},
		{"nothing apart", two, nil},
		{"nothing apart, dir there", two, []caseState{{"dir", false}}},
		{"nothing apart, DIR there", two, []caseState{{"DIR", false}}},
		{"names apart, folders not", two, []caseState{{"dir", true}}},
		{"two levels, all apart", []string{"Dir/Sub/a.txt", "dir/sub/a.txt"}, []caseState{{".", true}}},
		{"two levels, names not apart", []string{"Dir/Sub/a.txt", "dir/sub/a.txt", "dir/sub/A.txt"}, []caseState{{".", true}, {"Dir", false}, {"dir", false}}},
		{"two levels, one branch apart", levels, []caseState{{".", true}, {"Dir", true}, {"dir", false}}},
		{"two levels, the other apart", levels, []caseState{{".", true}, {"Dir", false}, {"dir", true}}},
		{"two levels, nothing apart", levels, nil},
		{"other letters", []string{"ΟΔΟΣ.txt", "οδος.txt", "οδοσ.txt", "É.txt", "é.txt", "K.txt", "K.txt", "k.txt", "İ.txt", "i.txt", "ı.txt", "ß.txt", "ẞ.txt", "ſ.txt", "s.txt"}, nil},
	} {
		src := t.TempDir()
		if err := setCaseSensitive(src, true); err != nil {
			t.Skipf("case-sensitive folders are not available here: %v", err)
		}
		for _, n := range c.files {
			p := filepath.Join(src, filepath.FromSlash(n))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("in "+n), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		archive, _ := writeTestArchive(t, src, false)

		twin, places := t.TempDir(), 0
		makeCaseState(t, twin, c.state)
		for _, n := range c.files {
			p := filepath.Join(twin, filepath.FromSlash(n))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644); err == nil {
				places++
				_ = f.Close()
			} else if !os.IsExist(err) {
				t.Fatal(err)
			}
		}

		for _, how := range []struct{ parallel, overwrite, short bool }{
			{false, true, false}, {true, true, false}, {false, false, false}, {true, false, false}, {false, true, true},
		} {
			t.Run(fmt.Sprintf("%s parallel=%v overwrite=%v short=%v", c.name, how.parallel, how.overwrite, how.short), func(t *testing.T) {
				long, short := shortNamedDir(t)
				dest := long
				if how.short {
					if dest = short; dest == "" {
						t.Skip("no short names here")
					}
				}
				makeCaseState(t, long, c.state)
				pr := NewPXARReader(archive)
				rw := func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) }
				var files []PXARExtractedFile
				var err error
				if how.parallel {
					files, err = pr.ExtractWithRewriterParallel(rw, nil, how.overwrite, 3)
				} else {
					files, err = pr.ExtractWithRewriter(rw, nil, how.overwrite)
				}
				if err != nil {
					t.Fatal(err)
				}
				written, failed := 0, 0
				for _, f := range files {
					if f.IsDir {
						continue
					}
					if f.Skipped {
						failed++
						if f.Expected || !strings.Contains(f.SkipReason(), "only in case") {
							t.Errorf("%s: %s (expected %v)", f.Path, f.SkipReason(), f.Expected)
						}
						continue
					}
					written++
					rel, err := filepath.Rel(dest, f.Path)
					if err != nil {
						t.Fatal(err)
					}
					if b, err := os.ReadFile(f.Path); err != nil || string(b) != "in "+filepath.ToSlash(rel) {
						t.Errorf("%s holds %q (%v)", rel, b, err)
					}
				}
				if written != places || failed != len(c.files)-places {
					t.Errorf("%d written and %d reported, want %d and %d", written, failed, places, len(c.files)-places)
					for _, f := range files {
						t.Logf("%s %s", f.Path, f.SkipReason())
					}
				}
			})
		}
	}
}

// Two folders that become one in the destination, with the case-sensitive flag
// of each put back as a restore does: the second does not change the flag under
// the files of the first, so its file is still seen to have no place.
func TestCaseVariantFoldersWithFlags(t *testing.T) {
	for _, flags := range [][2]bool{{true, false}, {false, true}, {true, true}} {
		src := t.TempDir()
		if err := setCaseSensitive(src, true); err != nil {
			t.Skipf("case-sensitive folders are not available here: %v", err)
		}
		for i, d := range []string{"Dir", "dir"} {
			makeCaseState(t, src, []caseState{{d, flags[i]}})
			if err := os.WriteFile(filepath.Join(src, d, "a.txt"), []byte("in "+d), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		archive, _, meta := backUp(t, src)
		init := DirInitFor(meta)
		if init == nil {
			t.Fatal("no case-sensitive folder recorded")
		}
		for i := 0; i < 20; i++ { // the workers may be ahead of the walk or behind
			for _, parallel := range []bool{false, true} {
				for _, overwrite := range []bool{false, true} {
					dest := t.TempDir()
					pr := NewPXARReader(archive)
					pr.SetDirInit(init)
					rw := func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) }
					var files []PXARExtractedFile
					var err error
					if parallel {
						files, err = pr.ExtractWithRewriterParallel(rw, nil, overwrite, 3)
					} else {
						files, err = pr.ExtractWithRewriter(rw, nil, overwrite)
					}
					if err != nil {
						t.Fatal(err)
					}
					written, reported, notes := 0, 0, 0
					for _, f := range files {
						switch {
						case f.IsDir:
							if f.DirNote() != "" {
								notes++
							}
						case f.Skipped && !f.Expected:
							reported++
						case !f.Skipped:
							written++
							if b, err := os.ReadFile(f.Path); err != nil || string(b) != "in "+filepath.Base(filepath.Dir(f.Path)) {
								t.Errorf("%s holds %q (%v)", f.Path, b, err)
							}
						}
					}
					if written != 1 || reported != 1 || notes != 1 {
						t.Fatalf("flags %v parallel=%v overwrite=%v: %d written, %d reported, %d folder notes, want one each", flags, parallel, overwrite, written, reported, notes)
					}
				}
			}
		}
	}
}

// The message names the two folders or files and the folder that would have to
// be case sensitive.
func TestCaseClashNamesBoth(t *testing.T) {
	dest := t.TempDir()
	for _, d := range []string{"Dir", "Both"} {
		if err := os.Mkdir(filepath.Join(dest, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	pr := NewPXARReader(nil)
	for _, c := range []struct{ first, then, want, folder string }{
		{`Dir\a.txt`, `dir\a.txt`, "dir and Dir differ only in case", dest},
		{`Dir\b.txt`, `Dir\B.txt`, "B.txt and b.txt differ only in case", filepath.Join(dest, "Dir")},
		{`both\c.txt`, `Both\c.txt`, "folders they go into are one here", ""},
	} {
		first, then := filepath.Join(dest, c.first), filepath.Join(dest, c.then)
		pr.noteCaseName(first)
		if err := os.WriteFile(first, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if why := pr.caseClash(first); why != "" {
			t.Errorf("%s clashes with itself: %s", c.first, why)
		}
		why := pr.caseClash(then)
		if !strings.Contains(why, c.want) || (c.folder != "" && !strings.Contains(why, "setCaseSensitiveInfo "+c.folder+" enable")) {
			t.Errorf("%s after %s: %s", c.then, c.first, why)
		}
	}
}

// A link whose name differs only in case from a restored file never replaces
// it, with or without overwriting.
func TestCaseClashLinkKeepsTheFile(t *testing.T) {
	src := t.TempDir()
	if err := setCaseSensitive(src, true); err != nil {
		t.Skipf("case-sensitive folders are not available here: %v", err)
	}
	// "0 other.txt" comes before A.txt, so A.txt is the hard link of the two.
	for _, n := range []string{"a.txt", "0 other.txt"} {
		if err := os.WriteFile(filepath.Join(src, n), []byte("in "+n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, kind := range []string{"symbolic", "hard"} {
		link := filepath.Join(src, "A.txt")
		_ = os.Remove(link)
		var err error
		if kind == "hard" {
			err = os.Link(filepath.Join(src, "0 other.txt"), link)
		} else {
			err = os.Symlink("0 other.txt", link)
		}
		if err != nil {
			t.Logf("no %s link tried: %v", kind, err)
			continue
		}
		archive, _, _ := backUp(t, src)
		for _, overwrite := range []bool{false, true} {
			dest := t.TempDir()
			pr := NewPXARReader(archive)
			files, err := pr.ExtractWithRewriter(func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) }, nil, overwrite)
			if err != nil {
				t.Fatal(err)
			}
			clashes := 0
			for _, f := range files {
				if f.Skipped && !f.Expected && strings.Contains(f.SkipReason(), "only in case") {
					clashes++
				} else if f.Skipped {
					t.Errorf("%s link, overwrite=%v: %s: %s", kind, overwrite, f.Path, f.SkipReason())
				} else if !f.IsDir && f.LinkTarget() == "" && f.HardlinkTo() == "" {
					name := filepath.Base(f.Path)
					if b, err := os.ReadFile(f.Path); err != nil || string(b) != "in "+name {
						t.Errorf("%s link, overwrite=%v: %s holds %q (%v)", kind, overwrite, name, b, err)
					}
				}
			}
			left := 0
			_ = filepath.WalkDir(dest, func(_ string, d fs.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					left++
				}
				return nil
			})
			if clashes != 1 || left != 2 {
				t.Errorf("%s link, overwrite=%v: %d clashes and %d files left, want 1 and 2", kind, overwrite, clashes, left)
			}
		}
	}
}
