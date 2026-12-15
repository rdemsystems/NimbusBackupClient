package pbscommon

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// extractWith restores archive into dest; kinds nil = overwrite decides.
func extractWith(t *testing.T, archive []byte, dest string, parallel, overwrite bool, kinds *OverwriteKinds) []PXARExtractedFile {
	t.Helper()
	pr := NewPXARReader(archive)
	rw := PathRewriter(func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) })
	var err error
	if kinds != nil {
		overwrite = kinds.Any()
		if rw, err = (RestoreChoices{Overwrite: *kinds}).OverwriteRewriter(pr, nil, rw); err != nil {
			t.Fatal(err)
		}
	}
	var files []PXARExtractedFile
	if parallel {
		files, err = pr.ExtractWithRewriterParallel(rw, nil, overwrite, 3)
	} else {
		files, err = pr.ExtractWithRewriter(rw, nil, overwrite)
	}
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func failedNames(files []PXARExtractedFile) string {
	var out []string
	for _, f := range files {
		if f.Skipped && !f.Expected {
			out = append(out, filepath.Base(f.Path))
		}
	}
	sort.Strings(out) // workers end in any order
	return strings.Join(out, " ")
}

// A file or link whose place is a folder is nowhere, so it is never counted as
// "already there and kept".
func TestFileWhosePlaceIsAFolder(t *testing.T) {
	src := t.TempDir()
	writeFiles(t, src, map[string]string{"a": "in a", "b": "in b"})
	want := "b"
	if err := os.Symlink("a", filepath.Join(src, "link")); err != nil {
		t.Logf("no link tried: %v", err)
	} else {
		want = "b link"
	}
	archive, _ := writeTestArchive(t, src, false)
	for _, parallel := range []bool{false, true} {
		for _, overwrite := range []bool{false, true} {
			dest := t.TempDir()
			writeFiles(t, dest, map[string]string{"b/mine": "x", "link/mine": "x"})
			files := extractWith(t, archive, dest, parallel, overwrite, nil)
			if got := failedNames(files); got != want {
				t.Errorf("parallel=%v overwrite=%v: reported %q, want %q: %+v", parallel, overwrite, got, want, files)
			}
			for _, n := range []string{"b/mine", "link/mine"} {
				if b, err := os.ReadFile(filepath.Join(dest, n)); err != nil || string(b) != "x" {
					t.Errorf("%s: %q %v", n, b, err)
				}
			}
		}
	}
}

// A link called <name>.efs and the raw export of <name> never replace each
// other, and an export never replaces a file when only links may.
func TestEFSExportAndALinkOfItsName(t *testing.T) {
	src := t.TempDir()
	export := string(efsExportHeader) + strings.Repeat("x", 4096)
	writeFiles(t, src, map[string]string{"a.txt": export, "other": "o"})
	if err := os.Symlink("other", filepath.Join(src, "a.txt.efs")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	archive, _ := writeTestArchive(t, src, false)
	for round := 0; round < 10; round++ {
		for _, parallel := range []bool{false, true} {
			for _, overwrite := range []bool{false, true} {
				dest := t.TempDir()
				files := extractWith(t, archive, dest, parallel, overwrite, nil)
				saved, link := false, false
				for _, f := range files {
					if !f.Skipped && filepath.Base(f.Path) == "a.txt.efs" {
						saved, link = saved || f.EFS() == EFSSaved, link || f.LinkTarget() != ""
					}
				}
				fi, err := os.Lstat(filepath.Join(dest, "a.txt.efs"))
				if err != nil {
					t.Fatal(err)
				}
				if saved == link || failedNames(files) == "" || link != (fi.Mode()&os.ModeSymlink != 0) {
					t.Errorf("parallel=%v overwrite=%v: export %v, link %v, on disk %v, reported %q", parallel, overwrite, saved, link, fi.Mode(), failedNames(files))
				}
			}
		}
	}

	only := t.TempDir()
	writeFiles(t, only, map[string]string{"a.txt": export})
	if archive, _ = writeTestArchive(t, only, false); archive == nil {
		t.Fatal("no archive")
	}
	for _, kinds := range []OverwriteKinds{{Symlinks: true}, {Files: true}} {
		dest := t.TempDir()
		writeFiles(t, dest, map[string]string{"a.txt.efs": "mine"})
		files := extractWith(t, archive, dest, false, true, &kinds)
		b, err := os.ReadFile(filepath.Join(dest, "a.txt.efs"))
		if err != nil || (string(b) == "mine") == kinds.Files || (failedNames(files) == "") != kinds.Files {
			t.Errorf("%+v: holds %.20q (%v), reported %q", kinds, b, err, failedNames(files))
		}
	}
}

// When what was there cannot be put back either, the error says what it is
// called now, and is not taken for the reason the link was not made.
func TestReplaceWithThatCannotPutBack(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"a": "old"})
	p := filepath.Join(dir, "a")
	no := errors.New("cannot")
	err := ReplaceWith(p, func() error {
		writeFiles(t, dir, map[string]string{"a/in": "x"}) // a folder is in the way now
		return no
	})
	if err == nil || errors.Is(err, no) || !strings.Contains(err.Error(), ".part") || !strings.Contains(err.Error(), "cannot") {
		t.Fatalf("%v", err)
	}
	var kept string
	for _, n := range strings.Fields(dirNames(t, dir)) {
		if n != "a" {
			kept = n
		}
	}
	if b, rerr := os.ReadFile(filepath.Join(dir, kept)); rerr != nil || string(b) != "old" || !strings.Contains(err.Error(), kept) {
		t.Errorf("%s holds %q (%v); the error says %v", kept, b, rerr, err)
	}
}
