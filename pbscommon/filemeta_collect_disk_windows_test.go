//go:build windows

package pbscommon

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestNTFSCollectorOnDisk: a walk past CollectorSpillAt keeps its details on
// disk, the entry with a large stream still to store stays in memory (and
// FinalizeRaw marks it as not stored, as with everything in memory), and the
// details written hold every entry once.
func TestNTFSCollectorOnDisk(t *testing.T) {
	collectAt(t, 5)
	src := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const n = 40
	var paths []string
	for i := 0; i < n; i++ {
		p := filepath.Join(src, fmt.Sprintf("f%02d.txt", i))
		must(os.WriteFile(p, []byte("content"), 0o644))
		if i%9 == 2 {
			must(os.WriteFile(p+":small", []byte("tiny"), 0o644))
		}
		paths = append(paths, p)
	}
	bigFile := paths[17]
	must(os.WriteFile(bigFile+":bigstream", bytes.Repeat([]byte("B"), MaxStreamBytes+5), 0o644))

	c := NewNTFSMetaCollector(src, "h")
	for _, p := range paths {
		fi, err := os.Lstat(p)
		must(err)
		must(c.Collect(p, fi, false))
	}
	meta, err := c.FinalizeRaw()
	must(err)
	defer meta.Close()
	if !meta.EntriesOnDisk() || meta.EntryCount() != n || meta.Collected != n {
		t.Fatalf("on disk %v, %d entries, collected %d", meta.EntriesOnDisk(), meta.EntryCount(), meta.Collected)
	}
	if entries, _, _ := c.Stats(); entries != n {
		t.Errorf("Stats: %d entries, want %d", entries, n)
	}
	if meta.held != 1 || meta.Entries[0].Path != "f17.txt" {
		t.Fatalf("held in memory: %d, first %q", meta.held, meta.Entries[0].Path)
	}
	for _, s := range meta.Entries[0].Streams {
		if s.Name == "bigstream" && s.Skipped == "" {
			t.Errorf("unstored large stream not marked: %+v", s)
		}
	}
	var buf bytes.Buffer
	must(WriteFileMetaJSON(&buf, &CombinedBackupFileMeta{Version: FileMetaVersion, Archives: map[string]*BackupFileMeta{"backup": meta}}))
	got := decodedEntries(t, buf.Bytes(), false)
	seen := map[string]int{}
	small := 0
	for _, e := range got {
		seen[e.Path]++
		for _, s := range e.Streams {
			if s.Name == "small" && string(s.Data) == "tiny" {
				small++
			}
		}
	}
	if len(got) != n || len(seen) != n || small != 5 {
		t.Fatalf("written: %d entries, %d paths, %d small streams with content", len(got), len(seen), small)
	}
}
