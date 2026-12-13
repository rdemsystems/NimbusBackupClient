//go:build linux || windows

package pbscommon

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// The temporary files still open are counted by openSpillFiles
// (restore_disk_test.go).

// walkInto collects n files made in a new folder with c's kind of collector.
func walkInto(t *testing.T, n int) FileMetaCollector {
	t.Helper()
	src := t.TempDir()
	c := NewFileMetaCollector(src, "h")
	for i := 0; i < n; i++ {
		p := filepath.Join(src, fmt.Sprintf("f%02d.txt", i))
		if err := os.WriteFile(p, []byte("content"), 0o644); err != nil {
			t.Fatal(err)
		}
		fi, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Collect(p, fi, false); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

// TestCloseCollectorFreesTempFile: a backup that ends after the walk without
// storing the details (an error, a Stop) frees their temporary file with
// CloseCollector; closing again, or after the details were handed on and
// closed by their new owner, does nothing.
func TestCloseCollectorFreesTempFile(t *testing.T) {
	collectAt(t, 5)
	c := walkInto(t, 40)
	if openSpillFiles(t) == 0 {
		t.Fatal("no temporary file open after a walk past CollectorSpillAt")
	}
	if err := CloseCollector(c); err != nil {
		t.Fatal(err)
	}
	if n := openSpillFiles(t); n != 0 {
		t.Fatalf("%d temporary files still open after CloseCollector", n)
	}
	if err := CloseCollector(c); err != nil {
		t.Fatalf("second CloseCollector: %v", err)
	}

	// Handed on: the combined details close it, the collector's close after
	// that (a deferred one) is harmless.
	c2 := walkInto(t, 40)
	meta, err := c2.FinalizeRaw()
	if err != nil || !meta.EntriesOnDisk() {
		t.Fatalf("FinalizeRaw: %v, on disk %v", err, meta.EntriesOnDisk())
	}
	combined := &CombinedBackupFileMeta{Version: FileMetaVersion, Archives: map[string]*BackupFileMeta{"backup": meta}}
	if err := combined.Close(); err != nil {
		t.Fatal(err)
	}
	if err := combined.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if err := CloseCollector(c2); err != nil {
		t.Fatalf("CloseCollector after the details were closed: %v", err)
	}
	if n := openSpillFiles(t); n != 0 {
		t.Fatalf("%d temporary files still open", n)
	}
	var nilMeta *CombinedBackupFileMeta
	if err := nilMeta.Close(); err != nil {
		t.Fatal(err)
	}
}
