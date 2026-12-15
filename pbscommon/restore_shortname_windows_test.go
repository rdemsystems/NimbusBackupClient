//go:build windows

package pbscommon

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// aliasTime is the modification time of every file of aliasSource.
var aliasTime = time.Date(2021, 5, 6, 7, 8, 10, 0, time.UTC)

// aliasSource makes a folder with files and folders whose own names are what
// Windows calls others of them for short, and returns the files' paths. Those
// names are made first, or they would lead to the long named ones here too.
func aliasSource(t *testing.T) (src string, files []string) {
	t.Helper()
	src = t.TempDir()
	files = []string{
		"longfi~1.txt", "longfi~2.txt", "longfilename.txt",
		"ANOTHE~1.DOC", "Another long name.doc",
		"CAPITA~1.DOC", "CAPITALS ONLY.DOC",
		"progra~1/in short.txt", "progra~1/same.txt",
		"program things/in long.txt", "program things/same.txt",
	}
	for i := 1; i <= 4; i++ {
		files = append(files, fmt.Sprintf("many%02d~1.dat", i))
	}
	for i := 0; i < 40; i++ {
		files = append(files, fmt.Sprintf("many%02d long file name.dat", i))
	}
	for _, n := range files {
		p := filepath.Join(src, filepath.FromSlash(n))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("in "+n), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, aliasTime, aliasTime); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range files {
		if b, err := os.ReadFile(filepath.Join(src, filepath.FromSlash(n))); err != nil || string(b) != "in "+n {
			t.Fatalf("the source is not right: %s holds %q (%v)", n, b, err)
		}
	}
	return src, files
}

// needShortNames skips where Windows gives no short names by itself.
func needShortNames(t *testing.T) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "a long file name.text")
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if shortNameOf(p) == "" {
		t.Skip("Windows gives no short names on this volume")
	}
	if err := applyShortName(p, ""); err != nil {
		t.Skipf("short names cannot be taken away here: %v", err)
	}
}

func extractTo(t *testing.T, archive []byte, dest string, parallel, overwrite bool) []PXARExtractedFile {
	t.Helper()
	pr := NewPXARReader(archive)
	rw := func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) }
	var files []PXARExtractedFile
	var err error
	if parallel {
		files, err = pr.ExtractWithRewriterParallel(rw, nil, overwrite, 4)
	} else {
		files, err = pr.ExtractWithRewriter(rw, nil, overwrite)
	}
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// Every file is either in its own place with its own content or reported.
func TestRealNameThatIsAnotherFilesShortName(t *testing.T) {
	needShortNames(t)
	before := renameRetried.Load()
	defer func() { t.Logf("renames that needed another try: %d", renameRetried.Load()-before) }()
	src, names := aliasSource(t)
	archive, _ := writeTestArchive(t, src, false)
	for round := 0; round < 10; round++ {
		for _, parallel := range []bool{false, true} {
			for _, overwrite := range []bool{false, true} {
				dest := t.TempDir()
				reported := 0
				for _, f := range extractTo(t, archive, dest, parallel, overwrite) {
					if !f.Skipped {
						continue
					}
					reported++
					rel, _ := filepath.Rel(dest, f.Path)
					// A folder that another has the short name of is left out with
					// what is in it: a restore does not rename folders.
					if f.Expected || !strings.HasPrefix(rel, "progra~1") || !strings.Contains(f.SkipReason(), "short (8.3) name of program things") {
						t.Errorf("parallel=%v overwrite=%v: %s: %s", parallel, overwrite, rel, f.SkipReason())
					}
				}
				for _, n := range names {
					if strings.HasPrefix(n, "progra~1") && reported > 0 {
						continue
					}
					p := filepath.Join(dest, filepath.FromSlash(n))
					b, err := os.ReadFile(p)
					if err != nil || string(b) != "in "+n || nameOnDisk(p) != filepath.Base(p) {
						t.Errorf("parallel=%v overwrite=%v: %s holds %q as %s (%v)", parallel, overwrite, n, b, nameOnDisk(p), err)
					}
					if fi, err := os.Stat(p); err != nil || !fi.ModTime().Equal(aliasTime) {
						t.Errorf("parallel=%v overwrite=%v: %s has the time %v (%v)", parallel, overwrite, n, fi.ModTime(), err)
					}
				}
				if l, err := os.ReadDir(filepath.Join(dest, "program things")); err != nil || len(l) != 2 {
					t.Errorf("parallel=%v overwrite=%v: %d entries in the long named folder (%v)", parallel, overwrite, len(l), err)
				}
				// Again into the same place: nothing may change hands.
				for _, f := range extractTo(t, archive, dest, parallel, true) {
					if rel, _ := filepath.Rel(dest, f.Path); f.Skipped && !strings.HasPrefix(rel, "progra~1") {
						t.Errorf("second restore, parallel=%v: %s: %s", parallel, rel, f.SkipReason())
					}
				}
				for _, n := range names {
					if b, err := os.ReadFile(filepath.Join(dest, filepath.FromSlash(n))); !strings.HasPrefix(n, "progra~1") && (err != nil || string(b) != "in "+n) {
						t.Errorf("second restore, parallel=%v: %s holds %q (%v)", parallel, n, b, err)
					}
				}
				if t.Failed() {
					return
				}
			}
		}
	}
}

// A file that was there before the restore keeps its content and its short
// name, with overwriting on too.
func TestShortNameOfAFileThatWasThere(t *testing.T) {
	needShortNames(t)
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "longfi~1.txt"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	archive, _ := writeTestArchive(t, src, false)
	for _, parallel := range []bool{false, true} {
		for _, overwrite := range []bool{false, true} {
			dest := t.TempDir()
			old := filepath.Join(dest, "longfilename.txt")
			if err := os.WriteFile(old, []byte("old"), 0o644); err != nil {
				t.Fatal(err)
			}
			short := shortNameOf(old)
			if !strings.EqualFold(short, "longfi~1.txt") {
				t.Skipf("unexpected short name %q", short)
			}
			reported := 0
			for _, f := range extractTo(t, archive, dest, parallel, overwrite) {
				if f.Skipped && !f.Expected && strings.Contains(f.SkipReason(), "longfilename.txt") {
					reported++
				}
			}
			if b, err := os.ReadFile(old); reported != 1 || err != nil || string(b) != "old" || shortNameOf(old) != short {
				t.Errorf("parallel=%v overwrite=%v: %d reported, the old file holds %q, short name %q (%v)", parallel, overwrite, reported, b, shortNameOf(old), err)
			}
		}
	}
}

// A destination given by its short name is not a name of the archive.
func TestDestinationByShortNameWithTildeInside(t *testing.T) {
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "a~1.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	archive, _ := writeTestArchive(t, src, false)
	long, short := shortNamedDir(t)
	if short == "" {
		t.Skip("no short names here")
	}
	for _, f := range extractTo(t, archive, short, false, true) {
		if f.Skipped {
			t.Errorf("%s: %s", f.Path, f.SkipReason())
		}
	}
	if b, err := os.ReadFile(filepath.Join(long, "a~1.txt")); err != nil || string(b) != "x" {
		t.Errorf("%q %v", b, err)
	}
}

// A hard link called what another file is called for short.
func TestHardLinkNameThatIsAShortName(t *testing.T) {
	needShortNames(t)
	src := t.TempDir()
	if err := setCaseSensitive(src, true); err != nil {
		t.Skipf("case-sensitive folders are not available here: %v", err)
	}
	for _, n := range []string{"longfilename.txt", "0 other.txt"} {
		if err := os.WriteFile(filepath.Join(src, n), []byte("in "+n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(filepath.Join(src, "0 other.txt"), filepath.Join(src, "longfi~1.txt")); err != nil {
		t.Fatal(err)
	}
	archive, _, _ := backUp(t, src)
	dest := t.TempDir()
	for _, f := range extractTo(t, archive, dest, false, true) {
		if f.Skipped {
			t.Errorf("%s: %s", f.Path, f.SkipReason())
		}
	}
	for n, want := range map[string]string{"longfilename.txt": "in longfilename.txt", "0 other.txt": "in 0 other.txt", "longfi~1.txt": "in 0 other.txt"} {
		if b, err := os.ReadFile(filepath.Join(dest, n)); err != nil || string(b) != want {
			t.Errorf("%s holds %q (%v)", n, b, err)
		}
	}
}

// Folders nested until the path is longer than Windows takes without its long
// form: the names are still looked at.
func TestShortNameInALongPath(t *testing.T) {
	needShortNames(t)
	src := t.TempDir()
	for n, c := range map[string]string{"longfi~1.txt": "short", "ANOTHE~1.DOC": "new"} {
		if err := os.WriteFile(filepath.Join(src, n), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []string{"longfilename.txt", "longfilename " + strings.Repeat("x", 180) + ".txt"} {
		if err := os.WriteFile(filepath.Join(src, n), []byte("long"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	archive, _ := writeTestArchive(t, src, false)
	for _, levels := range []int{3, 8} { // with 3 only the long name passes 260
		for _, parallel := range []bool{false, true} {
			dest := t.TempDir()
			for i := 0; i < levels; i++ {
				dest = filepath.Join(dest, strings.Repeat("d", 40))
			}
			if err := os.MkdirAll(LongPath(dest), 0o755); err != nil {
				t.Fatal(err)
			}
			there := filepath.Join(dest, "Another long name.doc")
			if err := os.WriteFile(LongPath(there), []byte("old"), 0o644); err != nil {
				t.Fatal(err)
			}
			reported := 0
			for _, f := range extractTo(t, archive, dest, parallel, true) {
				if f.Skipped {
					reported++
					if !strings.Contains(f.SkipReason(), "Another long name.doc") {
						t.Errorf("%s: %s", f.Path, f.SkipReason())
					}
				}
			}
			for n, want := range map[string]string{"longfi~1.txt": "short", "longfilename.txt": "long", "Another long name.doc": "old"} {
				if b, err := os.ReadFile(LongPath(filepath.Join(dest, n))); err != nil || string(b) != want {
					t.Errorf("levels=%d parallel=%v: %s holds %q (%v)", levels, parallel, n, b, err)
				}
			}
			if reported != 1 {
				t.Errorf("levels=%d parallel=%v: %d reported", levels, parallel, reported)
			}
		}
	}
}

// Only some kinds may replace what is there: a file that finds its place taken
// by another of this restore is still written or reported, never left out
// without a word.
func TestOverwriteSomeKindsMissesNothing(t *testing.T) {
	needShortNames(t)
	src := t.TempDir()
	if err := setCaseSensitive(src, true); err != nil {
		t.Skipf("case-sensitive folders are not available here: %v", err)
	}
	names := []string{"A.txt", "a.txt", "longfi~1.txt", "longfilename.txt", "kept.txt"}
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(src, n), []byte("in "+n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	archive, _ := writeTestArchive(t, src, false)
	for _, kinds := range []OverwriteKinds{{Symlinks: true}, {Files: true}} {
		for _, parallel := range []bool{false, true} {
			dest := t.TempDir()
			if err := os.WriteFile(filepath.Join(dest, "kept.txt"), []byte("mine"), 0o644); err != nil {
				t.Fatal(err)
			}
			pr := NewPXARReader(archive)
			rw, err := RestoreChoices{Overwrite: kinds}.OverwriteRewriter(pr, nil, func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) })
			if err != nil {
				t.Fatal(err)
			}
			var files []PXARExtractedFile
			if parallel {
				files, err = pr.ExtractWithRewriterParallel(rw, nil, true, 3)
			} else {
				files, err = pr.ExtractWithRewriter(rw, nil, true)
			}
			if err != nil {
				t.Fatal(err)
			}
			written, clashes := 0, 0
			for _, f := range files {
				if f.Skipped && strings.Contains(f.SkipReason(), "only in case") && !f.Expected {
					clashes++
				} else if !f.Skipped && !f.IsDir {
					written++
					if b, err := os.ReadFile(f.Path); err != nil || string(b) != "in "+filepath.Base(f.Path) {
						t.Errorf("%+v parallel=%v: %s holds %q (%v)", kinds, parallel, filepath.Base(f.Path), b, err)
					}
				}
			}
			b, _ := os.ReadFile(filepath.Join(dest, "kept.txt"))
			want := 3
			if kinds.Files {
				want = 4
			}
			if clashes != 1 || written != want || (string(b) == "mine") == kinds.Files {
				t.Errorf("%+v parallel=%v: %d written, %d clashes, kept.txt holds %q", kinds, parallel, written, clashes, b)
			}
		}
	}
}
