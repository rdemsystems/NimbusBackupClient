package pbscommon

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"sort"
	"testing"
)

// collectAt sets CollectorSpillAt for one test, with the temporary files in
// the test's folder.
func collectAt(t *testing.T, n int) {
	t.Helper()
	oldAt, oldDir := CollectorSpillAt, RestoreSpillDir
	CollectorSpillAt, RestoreSpillDir = n, t.TempDir()
	t.Cleanup(func() { CollectorSpillAt, RestoreSpillDir = oldAt, oldDir })
}

// collectedEntry is entry i of a made-up walk: every 7th has a stream kept
// inside the details, every 10th one still to store (held in memory).
func collectedEntry(i int) FileMetaEntry {
	e := FileMetaEntry{Path: fmt.Sprintf("dir%d/file %d.txt", i/100, i), SDDLIdx: i % 3, Attrs: 0x20, Created: int64(1000 + i)}
	if i%7 == 3 {
		e.Streams = []StreamEntry{{Name: "Zone.Identifier", Size: 5, Data: []byte("zone" + fmt.Sprint(i%10))}}
	}
	if i%10 == 4 {
		e.Streams = append(e.Streams, StreamEntry{Name: "big", Size: 1 << 30, pending: true})
	}
	return e
}

func decodedEntries(t *testing.T, blob []byte, gz bool) []FileMetaEntry {
	t.Helper()
	var r io.Reader = bytes.NewReader(blob)
	if gz {
		zr, err := gzip.NewReader(r)
		if err != nil {
			t.Fatal(err)
		}
		r = zr
	}
	var m CombinedBackupFileMeta
	if err := json.NewDecoder(r).Decode(&m); err != nil {
		t.Fatal(err)
	}
	a := m.Archives["backup"]
	if a == nil || a.Collected != len(a.Entries) {
		t.Fatalf("decoded archive %+v", a)
	}
	return a.Entries
}

func byPath(es []FileMetaEntry) []FileMetaEntry {
	out := append([]FileMetaEntry(nil), es...)
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// TestCollectedOnDisk: past CollectorSpillAt the entries go to disk, those
// held stay in memory (and are completed later, as StoreStreams does), and the
// details written are the same as with everything in memory.
func TestCollectedOnDisk(t *testing.T) {
	const n = 1000
	collect := func(spillAt int) *BackupFileMeta {
		collectAt(t, spillAt)
		m := &BackupFileMeta{Version: FileMetaVersion, Root: "C:\\data", SDDLs: []string{"a", "b", "c"}}
		for i := 0; i < n; i++ {
			if err := m.addCollected(collectedEntry(i), hasPendingTestStream); err != nil {
				t.Fatal(err)
			}
		}
		// The backup completes the held entries after the walk.
		for i := range m.Entries {
			for j := range m.Entries[i].Streams {
				if s := &m.Entries[i].Streams[j]; s.pending {
					s.pending, s.Ref, s.Off = false, "backup.streams.didx", 42
				}
			}
		}
		m.Collected = m.EntryCount()
		if err := m.finishCollected(); err != nil {
			t.Fatal(err)
		}
		return m
	}
	mem := collect(1 << 30)
	disk := collect(64)
	defer disk.Close()
	if mem.EntriesOnDisk() || !disk.EntriesOnDisk() {
		t.Fatalf("on disk: in memory %v, spilled %v", mem.EntriesOnDisk(), disk.EntriesOnDisk())
	}
	if disk.EntryCount() != n || len(disk.Entries) > 64+n/10 {
		t.Fatalf("spilled: %d entries, %d of them in memory", disk.EntryCount(), len(disk.Entries))
	}
	for i := range disk.Entries {
		if disk.Entries[i].Streams == nil || disk.Entries[i].Streams[len(disk.Entries[i].Streams)-1].Ref == "" {
			if i >= disk.held {
				continue // the last ones, not moved yet
			}
			t.Fatalf("entry %s stayed in memory without a stream to store", disk.Entries[i].Path)
		}
	}
	wrap := func(a *BackupFileMeta) *CombinedBackupFileMeta {
		return &CombinedBackupFileMeta{Version: FileMetaVersion, Host: "h", Archives: map[string]*BackupFileMeta{"backup": a}}
	}
	var memJSON, diskJSON bytes.Buffer
	if err := WriteFileMetaJSON(&memJSON, wrap(mem)); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileMetaJSON(&diskJSON, wrap(disk)); err != nil {
		t.Fatal(err)
	}
	want := byPath(decodedEntries(t, memJSON.Bytes(), false))
	if got := byPath(decodedEntries(t, diskJSON.Bytes(), false)); !reflect.DeepEqual(got, want) || len(got) != n {
		t.Fatalf("details from disk differ: %d entries, want %d", len(got), len(want))
	}
	// Serialize (the blob) writes them all too.
	blob, err := wrap(disk).Serialize()
	if err != nil {
		t.Fatal(err)
	}
	if got := byPath(decodedEntries(t, blob, true)); !reflect.DeepEqual(got, want) {
		t.Fatal("Serialize of details on disk differs")
	}
	seen := 0
	if err := disk.EachEntry(func(*FileMetaEntry) bool { seen++; return true }); err != nil || seen != n {
		t.Fatalf("EachEntry saw %d entries (%v), want %d", seen, err, n)
	}

	// SerializeCapped drops the content of every stream kept inside, on disk
	// or in memory, as it does with all of them in memory.
	memBlob, memDropped, err := wrap(mem).SerializeCapped(10)
	if err != nil {
		t.Fatal(err)
	}
	diskBlob, diskDropped, err := wrap(disk).SerializeCapped(10)
	if err != nil {
		t.Fatal(err)
	}
	if diskDropped != memDropped || memDropped == 0 {
		t.Fatalf("dropped %d streams from details on disk, %d in memory", diskDropped, memDropped)
	}
	if !reflect.DeepEqual(byPath(decodedEntries(t, diskBlob, true)), byPath(decodedEntries(t, memBlob, true))) {
		t.Fatal("SerializeCapped of details on disk differs")
	}

	if err := disk.Close(); err != nil || disk.EntriesOnDisk() {
		t.Fatalf("Close: %v, still on disk %v", err, disk.EntriesOnDisk())
	}
}

func hasPendingTestStream(e *FileMetaEntry) bool {
	for i := range e.Streams {
		if e.Streams[i].pending {
			return true
		}
	}
	return false
}

// TestCollectedNoTempFile: with no temporary folder the entries stay in
// memory, as before.
func TestCollectedNoTempFile(t *testing.T) {
	collectAt(t, 4)
	RestoreSpillDir = t.TempDir() + "/missing"
	m := &BackupFileMeta{}
	for i := 0; i < 50; i++ {
		if err := m.addCollected(collectedEntry(i), nil); err != nil {
			t.Fatal(err)
		}
	}
	if m.EntriesOnDisk() || len(m.Entries) != 50 || m.finishCollected() != nil {
		t.Fatalf("on disk %v, %d in memory", m.EntriesOnDisk(), len(m.Entries))
	}
}
