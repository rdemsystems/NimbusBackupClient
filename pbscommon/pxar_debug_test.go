package pbscommon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// OnDebug hears each folder and file backed up and each entry left out with
// the reason; without it the walk is the same.
func TestArchiveOnDebug(t *testing.T) {
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "keep"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"keep/a.txt", "skip.tmp"} {
		if err := os.WriteFile(filepath.Join(src, f), []byte("hello"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var lines []string
	a := &PXARArchive{ArchiveName: "t.pxar.didx",
		WriteCB:        func([]byte) error { return nil },
		CatalogWriteCB: func([]byte) error { return nil },
		ExcludeList:    []string{"*.tmp"},
		OnDebug:        func(s string) { lines = append(lines, s) }}
	a.Create()
	if _, err := a.WriteDir(src, "", true); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(lines, "\n")
	for _, want := range []string{
		"excluded (an exclusion pattern of the settings): " + filepath.Join(src, "skip.tmp"),
		"backed up: " + filepath.Join(src, "keep", "a.txt") + " (5 bytes, content read)",
		"folder: " + filepath.Join(src, "keep"),
	} {
		if !strings.Contains(all, want) {
			t.Errorf("no line %q in:\n%s", want, all)
		}
	}
	if len(a.ExcludedFiles) != 1 {
		t.Errorf("ExcludedFiles %v, want the one .tmp file", a.ExcludedFiles)
	}

	a.skip("System file (auto-excluded): x")
	if a.SkippedFiles[len(a.SkippedFiles)-1] != "System file (auto-excluded): x" || lines[len(lines)-1] != "skipped: System file (auto-excluded): x" {
		t.Errorf("skip: %v / %q", a.SkippedFiles, lines[len(lines)-1])
	}
}
