package pbscommon

import (
	"os"
	"path/filepath"
	"testing"
)

// startedAgain reports whether the extraction's walk failed and began again.
func startedAgain(pr *PXARReader) bool { return pr.written != nil }

// What is left as it is because its kind may not be overwritten is told apart
// from a selection that matches nothing.
func TestKeptThere(t *testing.T) {
	src := t.TempDir()
	writeFiles(t, src, map[string]string{"a": "in a"})
	archive, _ := writeTestArchive(t, src, false)
	dest := t.TempDir()
	for _, want := range []bool{false, true} {
		pr := NewPXARReader(archive)
		if _, err := extractSome(t, pr, []string{"a"}, dest, false, OverwriteKinds{Symlinks: true}); err != nil {
			t.Fatal(err)
		}
		if pr.KeptThere() != want {
			t.Errorf("kept: %v, want %v", !want, want)
		}
	}
}

// An encrypted file's export that the first walk wrote is not in the way of the
// second, and one that was there before is.
func TestExportOfTheFirstWalk(t *testing.T) {
	for _, first := range []bool{false, true} {
		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{"a.efs": "first", "tmp": "second"})
		pr, dst := &PXARReader{}, filepath.Join(dir, "a.efs")
		if first {
			l := &ExtractedList{}
			l.Append(PXARExtractedFile{Path: dst})
			pr.noteWritten(l)
		}
		err := pr.placeNamedEFS(filepath.Join(dir, "tmp"), dst, dst, true)
		b, _ := os.ReadFile(dst)
		if want := map[bool]string{false: "first", true: "second"}[first]; (err == nil) != first || string(b) != want {
			t.Errorf("first walk %v: %q, %v", first, b, err)
		}
	}
}

// A name given up stays taken by the earlier entry that has it.
func TestDropOfANameClaimedTwice(t *testing.T) {
	dir := t.TempDir()
	if !oneName(t, dir, "Abcde", "abcde") {
		t.Skip("names that differ in case are two here")
	}
	for _, twice := range []bool{false, true} {
		var r RestoreNames
		dest := t.TempDir()
		claim := func(n string) string { why, _ := r.Claim(n, filepath.Join(dest, n), true); return why }
		for i := 0; i < 2; i++ {
			if why := claim("File"); why != "" {
				t.Fatal(why)
			}
			if !twice {
				break
			}
		}
		r.Drop(filepath.Join(dest, "File"))
		if why := claim("file"); (why != "") != twice {
			t.Errorf("claimed twice %v: %q", twice, why)
		}
	}
}

// The folder a restore makes for one folder of the backup.
func TestLinkInPlaceOf(t *testing.T) {
	dir := t.TempDir()
	if !oneName(t, dir, "Abcde", "abcde") {
		t.Skip("names that differ in case are two here")
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "docs")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "music"), 0o755); err != nil {
		t.Fatal(err)
	}
	for n, refused := range map[string]bool{"Docs": true, "docs": false, "Music": false, "None": false} {
		if why := LinkInPlaceOf(filepath.Join(dir, n)); (why != "") != refused {
			t.Errorf("%s: %q", n, why)
		}
	}
}
