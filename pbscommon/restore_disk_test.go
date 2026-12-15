package pbscommon

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A large restore keeps the list of what it wrote (ExtractedList) and the
// details (BackupFileMeta's store) in temporary files. These tests check that
// it gives the same results as keeping them in memory, and that the files are
// gone however the restore ends.

// spillAt sets the thresholds for one test: 0 puts every list on disk.
func spillAt(t *testing.T, records, entries int) {
	t.Helper()
	oldR, oldE, oldDir := ExtractedSpillAt, FileMetaSpillAt, RestoreSpillDir
	ExtractedSpillAt, FileMetaSpillAt = records, entries
	RestoreSpillDir = t.TempDir()
	t.Cleanup(func() { ExtractedSpillAt, FileMetaSpillAt, RestoreSpillDir = oldR, oldE, oldDir })
}

// openSpillFiles counts the temporary files of this process still there: on
// Linux the open ones (their names are removed at once), elsewhere the names
// in RestoreSpillDir.
func openSpillFiles(t *testing.T) int {
	t.Helper()
	n := 0
	if runtime.GOOS == "linux" {
		ents, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range ents {
			if target, err := os.Readlink("/proc/self/fd/" + e.Name()); err == nil && strings.Contains(target, "salvanza-restore-") {
				n++
			}
		}
		return n
	}
	ents, _ := os.ReadDir(RestoreSpillDir)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "salvanza-restore-") {
			n++
		}
	}
	return n
}

// fillAll sets every exported field of v, however deep, to a value that is not
// its zero value, so that a field the record's encoding forgets shows.
func fillAll(v reflect.Value, seed *int) {
	*seed++
	switch v.Kind() {
	case reflect.String:
		v.SetString(fmt.Sprintf("s%d/é", *seed))
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(-int64(*seed))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(uint64(*seed))
	case reflect.Slice:
		s := reflect.MakeSlice(v.Type(), 2, 2)
		for i := 0; i < 2; i++ {
			fillAll(s.Index(i), seed)
		}
		v.Set(s)
	case reflect.Array:
		for i := 0; i < v.Len(); i++ {
			fillAll(v.Index(i), seed)
		}
	case reflect.Map:
		m := reflect.MakeMap(v.Type())
		k, e := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		fillAll(k, seed)
		fillAll(e, seed)
		m.SetMapIndex(k, e)
		v.Set(m)
	case reflect.Pointer:
		p := reflect.New(v.Type().Elem())
		fillAll(p.Elem(), seed)
		v.Set(p)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				fillAll(v.Field(i), seed)
			}
		}
	}
}

func roundTrip(t *testing.T, f PXARExtractedFile) PXARExtractedFile {
	t.Helper()
	b, err := appendExtractedRecord(nil, &f)
	if err != nil {
		t.Fatal(err)
	}
	var got PXARExtractedFile
	if _, err := readExtractedRecord(bufio.NewReader(bytes.NewReader(b)), nil, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

// Every field of a record, and the difference between nil and empty in its
// rare details, comes back from disk as it went.
func TestExtractedRecordRoundTrip(t *testing.T) {
	var full PXARExtractedFile
	seed := 0
	fillAll(reflect.ValueOf(&full).Elem(), &seed)
	full.Meta.ACL.Default.Mask = ACLNoMask
	full.ModTime = -1 << 40 // before 1970
	cases := []PXARExtractedFile{
		full,
		{},
		{Path: `D:\Restore\ä b\c.txt`, ArchivePath: "ä b/c.txt", Size: 1 << 40, ModTime: 1700000000, ModNanos: 999999999, ModTimeSet: true, Mode: 0o644 | os.ModeSymlink},
		{Path: "/r/x", Skipped: true, Ext: &PXARFileExtras{SkipReason: "already exists"}},
		{Path: "/r/y", Ext: &PXARFileExtras{MetaNotes: []string{}, Data: []byte{}, SHA256: nil}},
		{Path: "/r/z", Meta: &EntryMeta{Xattrs: []Xattr{{Name: "user.a", Value: []byte{}}, {Name: "user.b"}}}},
	}
	for i, c := range cases {
		if got := roundTrip(t, c); !reflect.DeepEqual(got, c) {
			t.Errorf("case %d:\n got %+v\nwant %+v", i, got, c)
		}
	}
}

// A list past its threshold is on disk, reads back the same records in order,
// takes changes (Set) and starts over (Reset).
func TestExtractedListOnDisk(t *testing.T) {
	spillAt(t, 3, FileMetaSpillAt)
	var want []PXARExtractedFile
	l := NewExtractedList()
	for i := 0; i < 50; i++ {
		f := PXARExtractedFile{Path: fmt.Sprintf("/r/f%03d", i), ArchivePath: fmt.Sprintf("f%03d", i), Size: uint64(i), IsDir: i%7 == 0}
		if i%5 == 0 {
			f.Ext = &PXARFileExtras{SHA256: []byte{byte(i)}}
		}
		want = append(want, f)
		l.Append(f)
		if i == 2 && l.OnDisk() {
			t.Fatal("on disk before its threshold")
		}
	}
	if !l.OnDisk() || l.Len() != 50 {
		t.Fatalf("on disk %v, %d records", l.OnDisk(), l.Len())
	}
	changed := want[10]
	changed.Unlocked, changed.PrevMode = true, 0o555
	l.Set(10, changed)
	want[10] = changed
	got, err := l.Slice()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("read back differs")
	}
	// Each stops when asked, with the positions in order.
	seen := 0
	_ = l.Each(func(i int, f *PXARExtractedFile) bool {
		if i != seen || f.Path != want[i].Path {
			t.Fatalf("record %d at %d: %s", seen, i, f.Path)
		}
		seen++
		return seen < 20
	})
	if seen != 20 {
		t.Errorf("Each went on to %d", seen)
	}
	l.Reset()
	l.Append(want[1])
	if got, _ := l.Slice(); l.Len() != 1 || !reflect.DeepEqual(got, want[1:2]) {
		t.Errorf("after Reset: %d records %v", l.Len(), got)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if l.Len() != 0 {
		t.Error("a closed list is not empty")
	}
}

// Several lists read as one, numbered on from each other.
func TestRestoredSet(t *testing.T) {
	spillAt(t, 1, FileMetaSpillAt)
	a := NewExtractedList()
	for i := 0; i < 4; i++ {
		a.Append(PXARExtractedFile{Path: fmt.Sprintf("a%d", i)})
	}
	defer a.Close()
	set := RestoredSet{a, FileSlice{{Path: "b0"}, {Path: "b1"}}, nil}
	var got []string
	if err := set.Each(func(i int, f *PXARExtractedFile) bool {
		got = append(got, fmt.Sprintf("%d:%s", i, f.Path))
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if want := "0:a0 1:a1 2:a2 3:a3 4:b0 5:b1"; strings.Join(got, " ") != want || set.Len() != 6 {
		t.Errorf("got %v (%d), want %s", got, set.Len(), want)
	}
}

// The temporary file has no name from the moment it is made (Unix), so a
// restore that crashes leaves nothing; it is gone once closed.
func TestSpillFileLeavesNothing(t *testing.T) {
	spillAt(t, 0, 0)
	before := openSpillFiles(t)
	l := NewExtractedList()
	l.Append(PXARExtractedFile{Path: "/r/a"})
	if !l.OnDisk() {
		t.Fatal("not on disk")
	}
	if runtime.GOOS != "windows" {
		if ents, _ := os.ReadDir(RestoreSpillDir); len(ents) != 0 {
			t.Errorf("a name is left in the folder: %v", ents)
		}
	}
	if runtime.GOOS == "linux" || runtime.GOOS == "windows" {
		if n := openSpillFiles(t); n != before+1 {
			t.Errorf("%d temporary files open, want %d", n, before+1)
		}
	}
	_ = l.Close()
	if n := openSpillFiles(t); n != before {
		t.Errorf("%d temporary files left after Close, want %d", n, before)
	}
}

// detailsJSON is m as the details store holds it.
func detailsJSON(t *testing.T, m *BackupFileMeta) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := WriteFileMetaJSON(&buf, &CombinedBackupFileMeta{Version: FileMetaVersion, Archives: map[string]*BackupFileMeta{"C": m}}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func decodeDetails(t *testing.T, raw []byte, sel FileMetaSelection) *BackupFileMeta {
	t.Helper()
	c, err := decodeFileMetaJSON(bytes.NewReader(raw), sel)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c.Archives["C"]
}

// Details kept on disk read back as the decoder makes them in memory, and the
// list the details are put back from has the same items, from records in
// memory or on disk: the old reference (filemeta_list_test.go) for all four.
func TestFileMetaOnDiskSameItems(t *testing.T) {
	src, files := listFixture()
	raw := detailsJSON(t, src)

	spillAt(t, 1<<30, 1<<30)
	inMem := decodeDetails(t, raw, nil)
	spillAt(t, 0, 0)
	onDisk := decodeDetails(t, raw, nil)
	if inMem.EntriesOnDisk() || !onDisk.EntriesOnDisk() || onDisk.Entries != nil {
		t.Fatalf("on disk: %v and %v", inMem.EntriesOnDisk(), onDisk.EntriesOnDisk())
	}
	if onDisk.EntryCount() != len(inMem.Entries) {
		t.Fatalf("%d entries on disk, %d in memory", onDisk.EntryCount(), len(inMem.Entries))
	}
	var back []FileMetaEntry
	if err := onDisk.EachEntry(func(e *FileMetaEntry) bool { back = append(back, *e); return true }); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, inMem.Entries) {
		t.Fatalf("entries read back differ:\n%+v\n%+v", back, inMem.Entries)
	}
	inMem.OpenStore, onDisk.OpenStore = src.OpenStore, src.OpenStore
	want := referenceFileMetaItems(inMem, files)

	diskFiles := NewExtractedList()
	for _, f := range files {
		diskFiles.Append(f)
	}
	defer diskFiles.Close()
	if !diskFiles.OnDisk() {
		t.Fatal("records not on disk")
	}
	for _, c := range []struct {
		name  string
		meta  *BackupFileMeta
		files RestoredFiles
	}{
		{"memory, memory", inMem, FileSlice(files)},
		{"details on disk", onDisk, FileSlice(files)},
		{"records on disk", inMem, diskFiles},
		{"both on disk", onDisk, diskFiles},
	} {
		var l FileMetaList
		if err := l.AddFiles(c.meta, c.files); err != nil {
			t.Fatal(err)
		}
		var got []FileMetaItem
		if err := l.each(func(_ int, it FileMetaItem) bool { got = append(got, it); return true }); err != nil {
			t.Fatal(err)
		}
		if l.Len() != len(want) {
			t.Errorf("%s: Len %d, want %d", c.name, l.Len(), len(want))
		}
		sameItems(t, c.name, got, want)
	}
}

// Decoding to disk gives each archive the same fields and the same entries,
// in the same order, as decoding to memory, for a whole restore and a part.
func TestFileMetaDecodeOnDiskSame(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteFileMetaJSON(&buf, bigMeta(300)); err != nil {
		t.Fatal(err)
	}
	for _, sel := range []FileMetaSelection{nil, {"backup": {"a/dir1", "a/dir3/file3.txt"}, "other": nil}} {
		spillAt(t, 1<<30, 1<<30)
		mem, err := decodeFileMetaJSON(bytes.NewReader(buf.Bytes()), sel)
		if err != nil {
			t.Fatal(err)
		}
		spillAt(t, 0, 7)
		disk, err := decodeFileMetaJSON(bytes.NewReader(buf.Bytes()), sel)
		if err != nil {
			t.Fatal(err)
		}
		if len(mem.Archives) != len(disk.Archives) || mem.MachineID != disk.MachineID {
			t.Fatalf("selection %v: archives differ", sel)
		}
		spilled := 0
		for name, m := range mem.Archives {
			d := disk.Archives[name]
			if (m == nil) != (d == nil) {
				t.Fatalf("archive %s: nil %v and %v", name, m == nil, d == nil)
			}
			if m == nil {
				continue
			}
			if d.EntriesOnDisk() {
				spilled++
			}
			var back []FileMetaEntry
			_ = d.EachEntry(func(e *FileMetaEntry) bool { back = append(back, *e); return true })
			if len(m.Entries) != len(back) || len(back) > 0 && !reflect.DeepEqual(back, m.Entries) {
				t.Errorf("selection %v, archive %s: %d entries read back, want %d", sel, name, len(back), len(m.Entries))
			}
			hm, hd := *m, *d
			hm.Entries, hd.Entries, hd.store = nil, nil, nil
			if !reflect.DeepEqual(hm, hd) {
				t.Errorf("archive %s: fields differ:\n%+v\n%+v", name, hm, hd)
			}
		}
		if spilled == 0 {
			t.Errorf("selection %v: nothing went to disk", sel)
		}
		_ = disk.Close()
	}
}

// The lookups made from the details (links, encrypted and sparse files,
// folders' times) are the same from details on disk.
func TestFileMetaOnDiskLookups(t *testing.T) {
	src := &BackupFileMeta{Entries: []FileMetaEntry{
		{Path: ".", IsDir: true, Created: 1, Accessed: 2},
		{Path: "l", Link: &LinkMeta{Kind: LinkKindJunction, Sub: `\??\C:\x`}},
		{Path: "e", EFS: true},
		{Path: "s", Attrs: attrSparse},
		{Path: "p", Attrs: attrEncrypted},
		{Path: "d", IsDir: true, Created: 3, Accessed: 4, CaseSensitive: true},
	}}
	raw := detailsJSON(t, src)
	spillAt(t, 0, 0)
	m := decodeDetails(t, raw, nil)
	if !m.EntriesOnDisk() {
		t.Fatal("not on disk")
	}
	if l := LinkInfoFor(m); l == nil || l("l") == nil || l("l").Kind != LinkKindJunction || l("e") != nil {
		t.Error("link lookup")
	}
	if fi := FileMetaInfoFor(m); fi == nil || fi("e") == nil || !fi("e").EFS || fi("s") == nil || fi("p") != nil {
		t.Error("EFS and sparse lookup")
	}
	files := []PXARExtractedFile{
		{Path: "/r", ArchivePath: ".", IsDir: true, ModTime: 5},
		{Path: "/r/d", ArchivePath: "d", IsDir: true, ModTime: 6},
		{Path: "/r/p", ArchivePath: "p", Size: 1},
	}
	jobs, err := folderTimeJobsOf(FileSlice(files), m, FileMetaApplyOptions{Created: true})
	if err != nil || len(jobs) != 2 || jobs[0].path != "/r/d" || jobs[0].created != 3 || jobs[1].accessed != 2 {
		t.Errorf("folder times: %+v %v", jobs, err)
	}
	s, err := SummarizeEFSOf(FileSlice(files), m)
	if err != nil || s.Plain != 1 {
		t.Errorf("EFS summary: %+v %v", s, err)
	}
}

// A decode that fails after its entries went to disk leaves no file open.
func TestFileMetaDecodeErrorFreesSpill(t *testing.T) {
	spillAt(t, 0, 1)
	before := openSpillFiles(t)
	raw := detailsJSON(t, &BackupFileMeta{Entries: []FileMetaEntry{{Path: "a"}, {Path: "b"}, {Path: "c"}, {Path: "d"}}})
	cut := bytes.Index(raw, []byte(`"p":"d"`))
	if cut < 0 {
		t.Fatalf("no entry d in %s", raw)
	}
	if _, err := decodeFileMetaJSON(bytes.NewReader(raw[:cut]), nil); err == nil {
		t.Fatal("a cut store decoded")
	}
	if n := openSpillFiles(t); n != before {
		t.Errorf("%d temporary files left, want %d", n, before)
	}
}

// A restore stopped while the details are put back returns the stop, and
// closing its lists frees their files.
func TestApplyCancelledFreesSpill(t *testing.T) {
	spillAt(t, 0, 0)
	before := openSpillFiles(t)
	src, files := listFixture()
	meta := decodeDetails(t, detailsJSON(t, src), nil)
	list := NewExtractedList()
	for _, f := range files {
		list.Append(f)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ApplyFileMetaOf(meta, list, FileMetaApplyOptions{Attrs: true, Ctx: ctx}); err != ErrFileMetaCancelled {
		t.Errorf("got %v, want ErrFileMetaCancelled", err)
	}
	_ = list.Close()
	_ = meta.Close()
	if n := openSpillFiles(t); n != before {
		t.Errorf("%d temporary files left, want %d", n, before)
	}
}

// treeState is what a restored tree looks like, by path below root: kind,
// mode, modification time and content hash.
func treeState(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		s := fmt.Sprintf("%v %d", fi.Mode(), fi.ModTime().UnixNano())
		if fi.Mode()&fs.ModeSymlink != 0 {
			target, _ := os.Readlink(p)
			s = "link to " + target
		}
		if fi.Mode().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			s += fmt.Sprintf(" %x", sha256.Sum256(b))
		}
		out[filepath.ToSlash(rel)] = s
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A restore whose list is on disk writes and finishes the same tree, with the
// same records, as one that keeps it in memory.
func TestExtractListOnDiskSameRestore(t *testing.T) {
	src := t.TempDir()
	for i := 0; i < 30; i++ {
		p := filepath.Join(src, fmt.Sprintf("d%d", i%4), fmt.Sprintf("s%d", i%3), fmt.Sprintf("f%02d.txt", i))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, bytes.Repeat([]byte{byte(i)}, i*100), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink("d0/s0/f00.txt", filepath.Join(src, "link")); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Join(src, "d1"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Unix(1600000000, 123456789)
	_ = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type()&fs.ModeSymlink == 0 {
			_ = os.Chtimes(p, old, old)
		}
		return nil
	})
	pxar, _ := writeTestArchive(t, src, false)

	restore := func(records int) (map[string]string, []PXARExtractedFile, bool) {
		spillAt(t, records, FileMetaSpillAt)
		dest := filepath.Join(t.TempDir(), "out")
		r := NewPXARReader(pxar)
		r.SetHashFiles(true)
		var ch RestoreChoices
		ch.PrepareReader(r, nil, nil)
		list, err := r.ExtractList(func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) }, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		defer list.Close()
		if _, err := ch.FinishRestoreOf(list, nil); err != nil {
			t.Fatal(err)
		}
		rep, err := VerifyRestoredOf(context.Background(), list, nil)
		if err != nil || len(rep.Failures) > 0 || rep.Verified == 0 {
			t.Fatalf("verify: %+v %v", rep, err)
		}
		recs, err := list.Slice()
		if err != nil {
			t.Fatal(err)
		}
		recs = append([]PXARExtractedFile(nil), recs...)
		for i := range recs {
			recs[i].Path = strings.TrimPrefix(recs[i].Path, dest)
			if h := recs[i].HardlinkTo(); h != "" {
				recs[i].Ext.HardlinkTo = strings.TrimPrefix(h, dest)
			}
		}
		return treeState(t, dest), recs, list.OnDisk()
	}
	memTree, memRecs, memDisk := restore(1 << 30)
	diskTree, diskRecs, diskDisk := restore(0)
	if memDisk || !diskDisk {
		t.Fatalf("on disk: %v and %v", memDisk, diskDisk)
	}
	if !reflect.DeepEqual(memRecs, diskRecs) {
		t.Errorf("records differ:\n%+v\n%+v", memRecs, diskRecs)
	}
	if !reflect.DeepEqual(memTree, diskTree) {
		t.Errorf("trees differ:\n%v\n%v", memTree, diskTree)
	}
	if len(memTree) < 40 {
		t.Errorf("only %d entries restored", len(memTree))
	}
}
