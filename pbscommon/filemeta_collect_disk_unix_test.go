//go:build linux || darwin

package pbscommon

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestXattrCollectorOnDisk: the Linux and macOS collector, which records an
// entry for every file and folder, keeps them on disk past CollectorSpillAt
// as the NTFS one does, and the details written hold every entry once, also
// through Finalize.
func TestXattrCollectorOnDisk(t *testing.T) {
	collectAt(t, 5)
	src := t.TempDir()
	const n = 40
	var paths []string
	sub := filepath.Join(src, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	paths = append(paths, sub)
	for i := 0; i < n; i++ {
		p := filepath.Join(sub, fmt.Sprintf("f%02d.txt", i))
		if err := os.WriteFile(p, []byte("content"), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	c := NewXattrCollector(src, "h")
	for _, p := range paths {
		fi, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Collect(p, fi, fi.IsDir()); err != nil {
			t.Fatal(err)
		}
	}
	if entries, _, _ := c.Stats(); entries != n+1 {
		t.Errorf("Stats: %d entries, want %d", entries, n+1)
	}
	meta, err := c.FinalizeRaw()
	if err != nil {
		t.Fatal(err)
	}
	defer meta.Close()
	if !meta.EntriesOnDisk() || meta.EntryCount() != n+1 || meta.Collected != n+1 {
		t.Fatalf("on disk %v, %d entries, collected %d", meta.EntriesOnDisk(), meta.EntryCount(), meta.Collected)
	}
	var buf bytes.Buffer
	if err := WriteFileMetaJSON(&buf, &CombinedBackupFileMeta{Version: FileMetaVersion, Archives: map[string]*BackupFileMeta{"backup": meta}}); err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, e := range decodedEntries(t, buf.Bytes(), false) {
		seen[e.Path]++
	}
	if len(seen) != n+1 || seen["sub"] != 1 || seen["sub/f39.txt"] != 1 {
		t.Fatalf("written: %d paths (%v)", len(seen), seen["sub"])
	}
	blob, err := c.Finalize()
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(blob))
	if err != nil {
		t.Fatal(err)
	}
	var one BackupFileMeta
	if err := json.NewDecoder(zr).Decode(&one); err != nil {
		t.Fatal(err)
	}
	if len(one.Entries) != n+1 || one.Collected != n+1 {
		t.Fatalf("Finalize wrote %d entries, collected %d", len(one.Entries), one.Collected)
	}
}
