package pbscommon

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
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

// writeFailsAfter writes to w until left bytes are written, then fails (a full
// temporary folder): the write that crosses the limit is written in part.
type writeFailsAfter struct {
	w    io.Writer
	left int
}

func (f *writeFailsAfter) Write(p []byte) (int, error) {
	if len(p) <= f.left {
		f.left -= len(p)
		return f.w.Write(p)
	}
	n, _ := f.w.Write(p[:f.left])
	f.left = 0
	return n, errors.New("disk full")
}

// TestCollectedSpillWriteFails: a temporary file that fails mid-run keeps the
// moves written whole, the rest stays in memory, and the details written hold
// every entry once, as with everything in memory.
func TestCollectedSpillWriteFails(t *testing.T) {
	const n = 300
	wrap := func(a *BackupFileMeta) *CombinedBackupFileMeta {
		return &CombinedBackupFileMeta{Version: FileMetaVersion, Host: "h", Archives: map[string]*BackupFileMeta{"backup": a}}
	}
	collect := func(failAt int) (*BackupFileMeta, *spillFile, int) {
		collectAt(t, 10)
		m := &BackupFileMeta{Version: FileMetaVersion, Root: "/data", SDDLs: []string{"a", "b", "c"}}
		var f *spillFile
		if failAt >= 0 {
			var err error
			if f, err = newSpillFile(); err != nil {
				t.Fatal(err)
			}
			// A small buffer, so that the failure lands inside a move.
			f.w = bufio.NewWriterSize(&writeFailsAfter{w: io.NewOffsetWriter(f.f, 0), left: failAt}, 256)
			m.store = &entryStore{file: f}
		}
		errs := 0
		for i := 0; i < n; i++ {
			if m.addCollected(collectedEntry(i), nil) != nil {
				errs++
			}
		}
		m.Collected = m.EntryCount()
		if err := m.finishCollected(); err != nil {
			t.Fatalf("finishCollected after a failed write: %v", err)
		}
		return m, f, errs
	}
	mem, _, _ := collect(-1)
	var memJSON bytes.Buffer
	if err := WriteFileMetaJSON(&memJSON, wrap(mem)); err != nil {
		t.Fatal(err)
	}
	want := byPath(decodedEntries(t, memJSON.Bytes(), false))

	for _, tc := range []struct {
		name   string
		failAt int
		onDisk bool
	}{
		{"later move", 3000, true},
		{"first move", 100, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, f, errs := collect(tc.failAt)
			defer m.Close()
			if errs != 1 {
				t.Fatalf("%d errors from addCollected, want 1", errs)
			}
			if m.EntriesOnDisk() != tc.onDisk || m.EntryCount() != n {
				t.Fatalf("on disk %v (want %v), %d entries", m.EntriesOnDisk(), tc.onDisk, m.EntryCount())
			}
			if m.SpillNote() == "" {
				t.Fatal("no note of the failed write")
			}
			if tc.onDisk {
				st, err := f.f.Stat()
				if err != nil || st.Size() != f.size || m.store.n == 0 {
					t.Fatalf("file %v %v, kept %d bytes, %d entries", st, err, f.size, m.store.n)
				}
			} else if f.f != nil {
				t.Fatal("the temporary file was left open with nothing in it")
			}
			var got bytes.Buffer
			if err := WriteFileMetaJSON(&got, wrap(m)); err != nil {
				t.Fatal(err)
			}
			if es := byPath(decodedEntries(t, got.Bytes(), false)); !reflect.DeepEqual(es, want) {
				t.Fatalf("details after a failed write: %d entries, want %d the same", len(es), len(want))
			}
			seen := map[string]bool{}
			if err := m.EachEntry(func(e *FileMetaEntry) bool {
				if seen[e.Path] {
					t.Errorf("%s twice", e.Path)
				}
				seen[e.Path] = true
				return true
			}); err != nil || len(seen) != n {
				t.Fatalf("EachEntry: %d entries, %v", len(seen), err)
			}
		})
	}
}

// TestEntryFinderCollected: a backup's collector's details, on disk without
// an index and the rest in memory, are found by path, the later of two.
func TestEntryFinderCollected(t *testing.T) {
	collectAt(t, 20)
	const n = 200
	m := &BackupFileMeta{}
	defer m.Close()
	for i := 0; i < n; i++ {
		if err := m.addCollected(collectedEntry(i), nil); err != nil {
			t.Fatal(err)
		}
	}
	// A path again, in memory, after its entry on disk.
	again := collectedEntry(5)
	again.Attrs = 0x99
	if err := m.addCollected(again, nil); err != nil {
		t.Fatal(err)
	}
	if err := m.finishCollected(); err != nil {
		t.Fatal(err)
	}
	if !m.EntriesOnDisk() || m.store.idx != nil || len(m.Entries) == 0 {
		t.Fatalf("on disk %v, indexed %v, %d in memory", m.EntriesOnDisk(), m.store.idx != nil, len(m.Entries))
	}
	f := newEntryFinder(m)
	for i := 0; i < n; i++ {
		p := collectedEntry(i).Path
		attrs := uint32(0x20)
		if i == 5 {
			attrs = 0x99
		}
		if !f.maybe(p) {
			t.Fatalf("%s: not maybe", p)
		}
		e, ok, err := f.find(p)
		if err != nil || !ok || e.Path != p || e.Attrs != attrs || e.Created != int64(1000+i) {
			t.Fatalf("%s: found %v %v %+v", p, ok, err, e)
		}
	}
	if _, ok, err := f.find("no/such file"); ok || err != nil {
		t.Fatalf("a path not recorded: found %v, %v", ok, err)
	}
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
