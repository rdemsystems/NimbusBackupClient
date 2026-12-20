package tui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/salvanza/salvanza_client/gui/imagefs"
)

// A crafted volume whose names lead out of the folder restored to: those
// entries are never written, the restore says so, and the others are.
func TestImageRestoreRefusesUnsafeNames(t *testing.T) {
	base := t.TempDir()
	dest := filepath.Join(base, "Restore")
	if err := os.Mkdir(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	entries := []imagefs.Entry{{Path: "ok.txt"}, {Path: "../escaped.txt"}, {Path: "a/../../escaped2.txt"}}
	if runtime.GOOS == "windows" {
		entries = append(entries, imagefs.Entry{Path: `..\escaped3.txt`}, imagefs.Entry{Path: "ok.txt:stream"})
	}
	for i := range entries {
		entries[i].Record = uint64(i)
		entries[i].Size = uint64(len("in " + entries[i].Path))
	}
	vols := []imagefs.ImageVolume{{Display: "Partition 1", FS: "ext4", Vol: textVolume{}, Entries: entries}}
	res, err := extractImage(vols, RestoreJob{Dest: dest}, nil)
	if err == nil || !strings.Contains(err.Error(), "not a file name") && !strings.Contains(err.Error(), "Windows takes as a path") {
		t.Fatalf("restore with crafted names: %v", err)
	}
	if res.Files != 1 {
		t.Fatalf("files restored %d, want 1", res.Files)
	}
	if b, err := os.ReadFile(filepath.Join(dest, "Partition 1", "ok.txt")); err != nil || string(b) != "in ok.txt" {
		t.Fatalf("ok.txt: %q, %v", b, err)
	}
	for _, n := range []string{"escaped.txt", "escaped2.txt", "escaped3.txt"} {
		for _, d := range []string{base, filepath.Dir(base), dest} {
			if _, err := os.Stat(filepath.Join(d, n)); err == nil {
				t.Fatalf("%s written in %s", n, d)
			}
		}
	}
}
