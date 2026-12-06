package pbscommon

import (
	"strings"
	"testing"
)

// .pxarexclude files and the recorded patterns apply on every system, not
// only on Linux where the official client runs: a Windows, macOS, BSD or
// Solaris backup honours them the same way (excludeFilesOS).
func TestWalkPxarExcludeFilesEverySystem(t *testing.T) {
	root := t.TempDir()
	writeWalkTree(t, root, map[string]string{
		".pxarexclude":     "*.o\n/build\n",
		".pxarexclude-cli": "stale\n",
		"main.o":           "o",
		"build/out":        "b",
		"src/.pxarexclude": "!keep.o\n*.tmp\n",
		"src/keep.o":       "k",
		"src/x.o":          "x",
		"src/a.tmp":        "t",
		"other/a.tmp":      "t",
	})
	got, _ := archiveListing(t, &PXARArchive{}, root)
	want := []string{".pxarexclude", "other", "other/a.tmp", "src", "src/.pxarexclude", "src/keep.o"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("archive holds\n  %v\nwant\n  %v", got, want)
	}
}

func TestWalkRecordsExcludePatternsEverySystem(t *testing.T) {
	root := t.TempDir()
	writeWalkTree(t, root, map[string]string{"a.txt": "a", "b.tmp": "b"})
	got, data := archiveListing(t, &PXARArchive{ExcludeList: []string{"*.tmp"}}, root)
	if !contains(got, PxarExcludeCLIName) || contains(got, "b.tmp") {
		t.Fatalf("listing %v", got)
	}
	content, err := NewPXARReader(data).ReadVirtualFile(PxarExcludeCLIName)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "*.tmp\n" {
		t.Errorf("%s holds %q", PxarExcludeCLIName, content)
	}
}
