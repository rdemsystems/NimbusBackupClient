package pbscommon

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"
)

// withPrevOnDisk makes the previous snapshot's files go to a temporary file
// past at files, in a folder of the test's own, which it returns.
func withPrevOnDisk(t *testing.T, at int) string {
	t.Helper()
	dir := t.TempDir()
	oldAt, oldDir := PrevFilesSpillAt, RestoreSpillDir
	PrevFilesSpillAt, RestoreSpillDir = at, dir
	t.Cleanup(func() { PrevFilesSpillAt, RestoreSpillDir = oldAt, oldDir })
	return dir
}

// tempFilesIn counts what is in dir. A temporary file has no name on Unix;
// on Windows it has one until it is closed.
func tempFilesIn(t *testing.T, dir string) int {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return len(es)
}

// checkOpenTempFile checks that dir holds the one temporary file of an open
// lookup (Windows only: on Unix it has no name).
func checkOpenTempFile(t *testing.T, dir string) {
	t.Helper()
	want := 0
	if runtime.GOOS == "windows" {
		want = 1
	}
	if n := tempFilesIn(t, dir); n != want {
		t.Fatalf("%d files in the temporary folder while the lookup is open, want %d", n, want)
	}
}

func TestPrevFilesLookup(t *testing.T) {
	for _, onDisk := range []bool{false, true} {
		t.Run(fmt.Sprintf("onDisk=%v", onDisk), func(t *testing.T) {
			at := 1 << 30 // in memory, also under SALVANZA_SPILL_ALL
			if onDisk {
				at = 100
			}
			testPrevFilesLookup(t, onDisk, withPrevOnDisk(t, at))
		})
	}
}

func testPrevFilesLookup(t *testing.T, onDisk bool, dir string) {
	p := &PreviousSplitArchive{}
	if _, ok := p.File("x"); ok || p.Len() != 0 {
		t.Fatal("empty lookup found something")
	}
	const n = 3000
	key := (&EntryMeta{Xattrs: []Xattr{{Name: "user.x", Value: []byte("1")}}}).Key()
	want := func(i int) PreviousFile {
		f := PreviousFile{Mode: 0o100644, UID: uint32(i), GID: 7, Nanos: uint32(i % 1000), Secs: int64(1e9 + i), Size: uint64(i * 3), Offset: uint64(i) << 20}
		if i%5 == 0 {
			f.Meta = key
		}
		return f
	}
	sizes := map[string]uint64{}
	put := func(rel string, f PreviousFile) {
		p.put(rel, f)
		sizes[rel] = f.Size
	}
	name := func(i int) string { return fmt.Sprintf("dir %d/sub/file %07d.txt", i/30, i) }
	for i := 0; i < n; i++ {
		put(name(i), want(i))
	}
	// A long folder path, and a name longer than a record read at first.
	long := strings.Repeat("long folder name/", 300) + strings.Repeat("n", 1000)
	put(long, want(1))
	if p.Len() != n+1 || len(p.files.metas) != 1 {
		t.Fatalf("Len %d, %d reuse keys", p.Len(), len(p.files.metas))
	}
	if p.OnDisk() != onDisk {
		t.Fatalf("OnDisk %v", p.OnDisk())
	}
	if onDisk {
		checkOpenTempFile(t, dir)
	}
	for _, i := range []int{0, 1, 3, 5, 29, 30, 99, 100, 101, n - 1} {
		for again := 0; again < 2; again++ { // the second time from the remembered lookups
			got, ok := p.File(name(i))
			if !ok || got.Size != want(i).Size || got.Offset != want(i).Offset || got.UID != want(i).UID ||
				got.Secs != want(i).Secs || got.Nanos != want(i).Nanos || got.Mode != want(i).Mode || got.GID != 7 ||
				string(got.Meta) != string(want(i).Meta) {
				t.Fatalf("file %d: %+v %v, want %+v", i, got, ok, want(i))
			}
		}
	}
	if got, ok := p.File(long); !ok || got.UID != 1 {
		t.Fatalf("long path: %+v %v", got, ok)
	}
	if _, ok := p.File("dir 0/sub/file 0000000.tx"); ok {
		t.Fatal("a path that is not there found")
	}
	// The same path again replaces the record, as a map would, also after
	// it was looked up.
	put(name(3), PreviousFile{Size: 99})
	if got, _ := p.File(name(3)); got.Size != 99 || p.Len() != n+1 {
		t.Fatalf("replaced: %+v, Len %d", got, p.Len())
	}
	// The same name in other folders, at the top and in a folder not seen:
	// each its own file, none found by another's path.
	put("same.txt", PreviousFile{Size: 1})
	put("dir 0/same.txt", PreviousFile{Size: 2})
	put("dir 1/same.txt", PreviousFile{Size: 3})
	for rel, size := range map[string]uint64{"same.txt": 1, "dir 0/same.txt": 2, "dir 1/same.txt": 3} {
		if got, ok := p.File(rel); !ok || got.Size != size {
			t.Fatalf("%s: %+v %v, want size %d", rel, got, ok, size)
		}
	}
	for _, rel := range []string{"dir 2/same.txt", "nowhere/same.txt", "dir 0/sub", "dir 0", ""} {
		if _, ok := p.File(rel); ok {
			t.Fatalf("%s found", rel)
		}
	}
	var total uint64
	for _, s := range sizes {
		total += s
	}
	seen := map[string]bool{}
	if err := p.Each(func(rel string, f PreviousFile) {
		if seen[rel] {
			t.Fatalf("Each gave %s twice", rel)
		}
		if g, ok := p.File(rel); !ok || g.Size != f.Size || g.Offset != f.Offset || g.UID != f.UID {
			t.Fatalf("Each gave %s, not found again", rel)
		}
		seen[rel] = true
	}); err != nil {
		t.Fatal(err)
	}
	if len(seen) != len(sizes) || !seen[long] || !seen["same.txt"] || !seen[name(n-1)] || p.Len() != len(sizes) {
		t.Fatalf("Each: %d paths, Len %d, want %d", len(seen), p.Len(), len(sizes))
	}
	if got := p.TotalSize(); got != total {
		t.Fatalf("TotalSize %d, want %d", got, total)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if onDisk && tempFilesIn(t, dir) != 0 {
		t.Fatal("temporary file left after Close")
	}
	if _, ok := p.File(name(1)); ok {
		t.Fatal("found after Close")
	}
	if err := p.Each(func(string, PreviousFile) {}); err == nil {
		t.Fatal("Each after Close gave no error")
	}
}

// Paths with the same hash are each found, with their own record; one never
// stands for another, and a path not there is not found.
func TestPrevFilesSameHash(t *testing.T) {
	for _, onDisk := range []bool{false, true} {
		t.Run(fmt.Sprintf("onDisk=%v", onDisk), func(t *testing.T) {
			at := 1 << 30
			if onDisk {
				at = 2
			}
			withPrevOnDisk(t, at)
			p := &PreviousSplitArchive{}
			p.files.init()
			p.files.idx.testHash = func(string) uint64 { return 7 }
			want := map[string]uint64{"a": 1, "b": 2, "c/d": 4, "x/a": 5}
			for _, rel := range []string{"a", "b", "c/d", "x/a"} {
				p.put(rel, PreviousFile{Size: want[rel]})
			}
			p.put("b", PreviousFile{Size: 3}) // replaces b
			want["b"] = 3
			if p.OnDisk() != onDisk {
				t.Fatalf("OnDisk %v", p.OnDisk())
			}
			for rel, size := range want {
				if got, ok := p.File(rel); !ok || got.Size != size {
					t.Fatalf("%s: %+v %v, want size %d", rel, got, ok, size)
				}
			}
			for _, rel := range []string{"e", "x/b", "c", "c/a", "d"} {
				if got, ok := p.File(rel); ok {
					t.Fatalf("%s found: %+v", rel, got)
				}
			}
			if p.Len() != 4 || p.TotalSize() != 1+3+4+5 {
				t.Fatalf("Len %d, TotalSize %d", p.Len(), p.TotalSize())
			}
			got := map[string]uint64{}
			if err := p.Each(func(rel string, f PreviousFile) { got[rel] = f.Size }); err != nil {
				t.Fatal(err)
			}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("Each: %v, want %v", got, want)
			}
			_ = p.Close()
		})
	}
}

// failAfter fails every read past an offset, as a lost connection would.
type failAfter struct {
	r  io.ReaderAt
	at int64
}

func (f failAfter) ReadAt(b []byte, off int64) (int, error) {
	if off+int64(len(b)) > f.at {
		return 0, errors.New("connection lost")
	}
	return f.r.ReadAt(b, off)
}

// The temporary file of the previous snapshot's files is gone after the
// backup, after a cancelled backup, and after a load that failed.
func TestPrevFilesTempFileGone(t *testing.T) {
	dir := withPrevOnDisk(t, 5)
	root := reuseTree(t)
	store := map[[32]byte][]byte{}
	r1 := runSplitBackup(t, root, store, nil)

	load := func() *PreviousSplitArchive {
		t.Helper()
		lr, err := NewSplitMetadataReaderAt(bytes.NewReader(r1.meta), int64(len(r1.meta)))
		if err != nil {
			t.Fatal(err)
		}
		pa, err := previousSplitArchiveOf(lr, r1.payload.didx())
		if err != nil {
			t.Fatal(err)
		}
		if !pa.OnDisk() || pa.Len() != 48 {
			t.Fatalf("OnDisk %v, Len %d", pa.OnDisk(), pa.Len())
		}
		checkOpenTempFile(t, dir)
		return pa
	}

	// A whole backup: every unchanged file found on disk and reused.
	pa := load()
	a := &PXARArchive{ArchiveName: "t.mpxar.didx", Split: true}
	pl := newMemChunks(store)
	a.WriteCB = func([]byte) error { return nil }
	a.PayloadWriteCB = pl.write
	a.OnPayloadFileStart = pl.suggest
	a.Reuse = NewPayloadReuse(pa, pl.force, pl.inject)
	if _, err := a.WriteDir(root, "", true); err != nil {
		t.Fatal(err)
	}
	if a.Reuse.Stats.Files != 48 {
		t.Fatalf("reused %d files of 48", a.Reuse.Stats.Files)
	}
	_ = pa.Close()
	if n := tempFilesIn(t, dir); n != 0 {
		t.Fatalf("%d files left after the backup", n)
	}

	// A cancelled backup.
	pa = load()
	a = &PXARArchive{ArchiveName: "t.mpxar.didx", Split: true}
	pl = newMemChunks(store)
	a.WriteCB = func([]byte) error { return nil }
	a.PayloadWriteCB = pl.write
	a.OnPayloadFileStart = pl.suggest
	a.Reuse = NewPayloadReuse(pa, pl.force, pl.inject)
	files := 0
	a.OnFile = func(string) { files++ }
	a.Cancelled = func() bool { return files >= 3 }
	if _, err := a.WriteDir(root, "", true); err == nil {
		t.Fatal("cancelled backup gave no error")
	}
	_ = pa.Close()
	if n := tempFilesIn(t, dir); n != 0 {
		t.Fatalf("%d files left after a cancelled backup", n)
	}

	// The previous metadata stream cannot be read to the end.
	lr, err := NewSplitMetadataReaderAt(failAfter{bytes.NewReader(r1.meta), int64(len(r1.meta)) * 3 / 4}, int64(len(r1.meta)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := previousSplitArchiveOf(lr, r1.payload.didx()); err == nil {
		t.Fatal("a load that could not read the stream gave no error")
	}
	if n := tempFilesIn(t, dir); n != 0 {
		t.Fatalf("%d files left after a failed load", n)
	}
}

// The reuse tests with the previous snapshot's files on disk from the first.
func TestMetadataModeReusesUnchangedFilesOnDisk(t *testing.T) {
	withPrevOnDisk(t, 1)
	TestMetadataModeReusesUnchangedFiles(t)
	TestPaddedFileIsReadAgainNextRun(t)
	TestPayloadReuseLookupNeedsExactMetadata(t)
}

// The record a large folder and name make reads back whole.
func TestPrevRecEncoding(t *testing.T) {
	r := prevRec{size: 1 << 40, offset: 1<<50 + 3, secs: -5, mode: 0o100755, uid: 1 << 31, gid: 9, nanos: 999999999, dir: 1<<32 - 1, meta: 7}
	name := strings.Repeat("é", 300)
	b := r.encode(nil, name)
	if len(b) != prevRecHead+len(name) {
		t.Fatalf("record %d bytes", len(b))
	}
	var got prevRec
	if n := decodePrevRec(b, &got); n != len(name) || got != r || string(b[prevRecHead:]) != name {
		t.Fatalf("decoded %+v (name %d bytes), want %+v", got, n, r)
	}
}
