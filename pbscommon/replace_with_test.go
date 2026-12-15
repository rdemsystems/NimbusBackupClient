package pbscommon

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for n, s := range files {
		p := filepath.Join(dir, filepath.FromSlash(n))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func dirNames(t *testing.T, dir string) string {
	t.Helper()
	l, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range l {
		names = append(names, e.Name())
	}
	return strings.Join(names, " ")
}

func TestReplaceWith(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"a": "old"})
	p := filepath.Join(dir, "a")
	no := errors.New("cannot")
	if err := ReplaceWith(p, func() error { return no }); !errors.Is(err, no) {
		t.Errorf("%v", err)
	}
	if b, err := os.ReadFile(p); err != nil || string(b) != "old" || dirNames(t, dir) != "a" {
		t.Errorf("after a failure: %q %v, in the folder %s", b, err, dirNames(t, dir))
	}
	if err := os.Chmod(p, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceWith(p, func() error { return os.WriteFile(p, []byte("new"), 0o644) }); err != nil {
		t.Error(err)
	}
	if b, err := os.ReadFile(p); err != nil || string(b) != "new" || dirNames(t, dir) != "a" {
		t.Errorf("after a success: %q %v, in the folder %s", b, err, dirNames(t, dir))
	}
}

// A hard link whose other name is not restored is reported, and what is at its
// place stays, with overwriting on too.
func TestHardLinkWithoutItsFileLeavesWhatIsThere(t *testing.T) {
	src := t.TempDir()
	writeFiles(t, src, map[string]string{"a.txt": "content"})
	if err := os.Link(filepath.Join(src, "a.txt"), filepath.Join(src, "b.txt")); err != nil {
		t.Skipf("no hard links here: %v", err)
	}
	archive, _ := writeTestArchive(t, src, false)
	for _, parallel := range []bool{false, true} {
		dest := t.TempDir()
		writeFiles(t, dest, map[string]string{"b.txt": "good"})
		pr := NewPXARReader(archive)
		rw := func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) }
		var files []PXARExtractedFile
		var err error
		if parallel {
			files, err = pr.ExtractWithRewriterParallel(rw, []string{"b.txt"}, true, 3)
		} else {
			files, err = pr.ExtractWithRewriter(rw, []string{"b.txt"}, true)
		}
		if err != nil {
			t.Fatal(err)
		}
		reported := 0
		for _, f := range files {
			if f.Skipped && !f.Expected && strings.Contains(f.SkipReason(), "not part of this restore") {
				reported++
			}
		}
		if b, err := os.ReadFile(filepath.Join(dest, "b.txt")); err != nil || string(b) != "good" || reported != 1 {
			t.Errorf("parallel=%v: holds %q (%v), %d reported: %+v", parallel, b, err, reported, files)
		}
		// With its file it replaces what is there, once and again.
		for i := 0; i < 2; i++ {
			if files, err = pr.ExtractWithRewriter(rw, nil, true); err != nil {
				t.Fatal(err)
			}
			for _, f := range files {
				if f.Skipped {
					t.Errorf("%s: %s", f.Path, f.SkipReason())
				}
			}
			if b, err := os.ReadFile(filepath.Join(dest, "b.txt")); err != nil || string(b) != "content" || dirNames(t, dest) != "a.txt b.txt" {
				t.Errorf("holds %q (%v), in the folder %s", b, err, dirNames(t, dest))
			}
		}
	}
}

// The export of an encrypted file that cannot be recreated is saved as
// <name>.efs. A file of the archive with that name, and one that was there, are
// not replaced by it without a word, nor it by them.
func TestEFSExportNameIsAlsoAFile(t *testing.T) {
	src := t.TempDir()
	export := string(efsExportHeader) + strings.Repeat("x", 4096)
	writeFiles(t, src, map[string]string{"a.txt": export, "a.txt.efs": "a file of its own", "b.txt": export})
	archive, _ := writeTestArchive(t, src, false)
	for round := 0; round < 20; round++ {
		for _, parallel := range []bool{false, true} {
			for _, overwrite := range []bool{false, true} {
				dest := t.TempDir()
				writeFiles(t, dest, map[string]string{"b.txt.efs": "mine"})
				pr := NewPXARReader(archive)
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
				saved, plain, failed := false, false, 0
				for _, f := range files {
					if f.Skipped {
						failed++
						if f.Expected {
							t.Errorf("parallel=%v overwrite=%v: %s counted as kept: %s", parallel, overwrite, f.Path, f.SkipReason())
						}
					} else if filepath.Base(f.Path) == "a.txt.efs" {
						if f.EFS() == EFSSaved {
							saved = true
						} else {
							plain = true
						}
					}
				}
				want := 1 // of the two called a.txt.efs
				if !overwrite {
					want = 2 // and the export of b.txt
				}
				if saved == plain || failed != want {
					t.Errorf("parallel=%v overwrite=%v: export %v, file %v, %d failed, want one of the two and %d", parallel, overwrite, saved, plain, failed, want)
				}
				b, _ := os.ReadFile(filepath.Join(dest, "a.txt.efs"))
				if saved != bytes.Equal(b, []byte(export)) || plain != (string(b) == "a file of its own") {
					t.Errorf("parallel=%v overwrite=%v: a.txt.efs holds %.20q", parallel, overwrite, b)
				}
				if b, _ := os.ReadFile(filepath.Join(dest, "b.txt.efs")); (string(b) == "mine") == overwrite {
					t.Errorf("parallel=%v overwrite=%v: b.txt.efs holds %.20q", parallel, overwrite, b)
				}
			}
		}
	}
}
