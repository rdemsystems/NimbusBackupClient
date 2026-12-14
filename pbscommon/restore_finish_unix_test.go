//go:build unix

package pbscommon

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// restoreWith extracts a test archive of src into dest with choices, through
// the shared steps every front end uses.
func restoreWith(t *testing.T, archive []byte, dest string, c RestoreChoices) []PXARExtractedFile {
	t.Helper()
	reader := NewPXARReader(archive)
	c.PrepareReader(reader, nil, nil)
	rw, err := c.OverwriteRewriter(reader, nil, func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) })
	if err != nil {
		t.Fatal(err)
	}
	files, err := reader.ExtractWithRewriter(rw, nil, c.Overwrite.Any())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.FinishRestore(files, nil); err != nil {
		t.Fatal(err)
	}
	return files
}

func finishTree(t *testing.T) []byte {
	t.Helper()
	src := t.TempDir()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(src, "a.txt"), []byte("new a"), 0o600))
	must(os.Mkdir(filepath.Join(src, "sub"), 0o700))
	must(os.WriteFile(filepath.Join(src, "sub", "b.txt"), []byte("new b"), 0o640))
	must(os.Symlink("a.txt", filepath.Join(src, "lnk")))
	old := time.Unix(1500000000, 0)
	for _, p := range []string{"a.txt", "sub/b.txt", "sub"} {
		must(os.Chtimes(filepath.Join(src, p), old, old))
	}
	archive, _ := writeTestArchive(t, src, false)
	return archive
}

func TestFinishRestoreOptionsUnix(t *testing.T) {
	archive := finishTree(t)

	// Everything as recorded.
	dest := t.TempDir()
	restoreWith(t, archive, dest, RestoreChoices{})
	if fi, _ := os.Stat(filepath.Join(dest, "a.txt")); fi.Mode().Perm() != 0o600 || fi.ModTime().Unix() != 1500000000 {
		t.Fatalf("a.txt %v %v", fi.Mode(), fi.ModTime())
	}
	if fi, _ := os.Stat(filepath.Join(dest, "sub")); fi.Mode().Perm() != 0o700 {
		t.Fatalf("sub %v", fi.Mode())
	}

	// Without permissions and times.
	dest = t.TempDir()
	restoreWith(t, archive, dest, RestoreChoices{IgnorePermissions: true, NoTimes: true})
	mask := syscall.Umask(0)
	syscall.Umask(mask)
	fi, _ := os.Stat(filepath.Join(dest, "sub", "b.txt"))
	if fi.Mode().Perm() != 0o666&^os.FileMode(mask) {
		t.Fatalf("b.txt %v, want the default under umask %o", fi.Mode(), mask)
	}
	if time.Since(fi.ModTime()) > time.Hour {
		t.Fatalf("b.txt has the recorded time %v", fi.ModTime())
	}
	if fi, _ := os.Stat(filepath.Join(dest, "sub")); fi.Mode().Perm() != 0o777&^os.FileMode(mask) || time.Since(fi.ModTime()) > time.Hour {
		t.Fatalf("sub %v %v", fi.Mode(), fi.ModTime())
	}

	// Overwrite by kind: something already at a.txt (a file) and at lnk (a
	// file where the archive has a link).
	prep := func() string {
		d := t.TempDir()
		for _, n := range []string{"a.txt", "lnk"} {
			if err := os.WriteFile(filepath.Join(d, n), []byte("old"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return d
	}
	isLink := func(p string) bool {
		fi, err := os.Lstat(p)
		return err == nil && fi.Mode()&os.ModeSymlink != 0
	}
	content := func(p string) string { b, _ := os.ReadFile(p); return string(b) }

	d := prep()
	restoreWith(t, archive, d, RestoreChoices{})
	if content(filepath.Join(d, "a.txt")) != "old" || isLink(filepath.Join(d, "lnk")) {
		t.Fatal("keep: something was replaced")
	}
	d = prep()
	restoreWith(t, archive, d, RestoreChoices{Overwrite: OverwriteKinds{Symlinks: true}})
	if content(filepath.Join(d, "a.txt")) != "old" || !isLink(filepath.Join(d, "lnk")) {
		t.Fatal("links only: wrong result")
	}
	d = prep()
	restoreWith(t, archive, d, RestoreChoices{Overwrite: OverwriteKinds{Files: true}})
	if content(filepath.Join(d, "a.txt")) != "new a" || isLink(filepath.Join(d, "lnk")) {
		t.Fatal("files only: wrong result")
	}
	d = prep()
	restoreWith(t, archive, d, RestoreChoices{Overwrite: OverwriteAll()})
	if content(filepath.Join(d, "a.txt")) != "new a" || !isLink(filepath.Join(d, "lnk")) {
		t.Fatal("everything: wrong result")
	}
}
