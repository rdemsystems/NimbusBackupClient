package pbscommon

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The walk of a catalog (catalog_reader.go) against the parser that had all of
// it in memory, and kept every entry, before issue #180: refParseCatalog and
// what it calls are that parser, as it was.

func refReadVarint(data []byte, pos, end uint64) (uint64, uint64, error) {
	if end > uint64(len(data)) {
		end = uint64(len(data))
	}
	var v uint64
	var shift uint
	for {
		if pos >= end {
			return 0, 0, errors.New("varint truncated")
		}
		b := data[pos]
		pos++
		if shift == 63 && b&0x7f > 1 {
			return 0, 0, errors.New("varint overflows")
		}
		v |= uint64(b&0x7f) << shift
		if b&0x80 == 0 {
			break
		}
		shift += 7
		if shift >= 64 {
			return 0, 0, errors.New("varint overflows")
		}
	}
	return v, pos, nil
}

func refParseCatalog(data []byte) ([]CatalogEntry, error) {
	if len(data) < 16 {
		return nil, errors.New("too short")
	}
	if !bytes.Equal(data[:8], catalog_magic) {
		return nil, ErrNotCatalog
	}
	rootPtr := binary.LittleEndian.Uint64(data[len(data)-8:])
	if rootPtr < 8 || rootPtr > uint64(len(data))-8 {
		return nil, errors.New("root pointer out of range")
	}
	dirs, files, err := refCatalogTable(data, rootPtr)
	if err != nil {
		return nil, err
	}
	if len(files) != 0 || len(dirs) < 1 {
		return nil, errors.New("trailer malformed")
	}
	entries := make([]CatalogEntry, 0, 256)
	for _, d := range dirs {
		entries = append(entries, CatalogEntry{Path: d.name, IsDir: true})
		if err := refWalkCatalog(data, d.start, d.name, 0, &entries); err != nil {
			return nil, err
		}
	}
	return entries, nil
}

func refCatalogTable(data []byte, tableStart uint64) ([]catalogDirRef, []catalogFileRef, error) {
	tableLen, pos, err := refReadVarint(data, tableStart, uint64(len(data)))
	if err != nil {
		return nil, nil, err
	}
	end := pos + tableLen
	if end < pos || end > uint64(len(data))-8 {
		return nil, nil, errors.New("table overruns buffer")
	}
	count, pos, err := refReadVarint(data, pos, end)
	if err != nil {
		return nil, nil, err
	}
	var dirs []catalogDirRef
	var files []catalogFileRef
	for i := uint64(0); i < count; i++ {
		if pos >= end {
			return nil, nil, errors.New("ran out of bytes")
		}
		typ := data[pos]
		pos++
		nameLen, np, err := refReadVarint(data, pos, end)
		if err != nil {
			return nil, nil, err
		}
		pos = np
		if pos+nameLen > end || pos+nameLen < pos {
			return nil, nil, errors.New("name overruns table")
		}
		name := string(data[pos : pos+nameLen])
		pos += nameLen
		switch typ {
		case 'd':
			delta, np, err := refReadVarint(data, pos, end)
			if err != nil {
				return nil, nil, err
			}
			pos = np
			if delta > tableStart {
				return nil, nil, errors.New("backward offset underflows")
			}
			dirs = append(dirs, catalogDirRef{name: name, start: tableStart - delta})
		case 'f':
			size, np, err := refReadVarint(data, pos, end)
			if err != nil {
				return nil, nil, err
			}
			mtime, np, err := refReadVarint(data, np, end)
			if err != nil {
				return nil, nil, err
			}
			pos = np
			files = append(files, catalogFileRef{name: name, size: size, mtime: mtime})
		case 'l', 'h', 'b', 'c', 'p', 's':
			files = append(files, catalogFileRef{name: name, link: typ == 'l'})
		default:
			return nil, nil, errors.New("unknown entry type")
		}
	}
	if pos != end {
		return nil, nil, errors.New("trailing bytes")
	}
	return dirs, files, nil
}

func refWalkCatalog(data []byte, dirStart uint64, prefix string, depth int, entries *[]CatalogEntry) error {
	if depth > catalogMaxDepth {
		return errors.New("too deep")
	}
	dirs, files, err := refCatalogTable(data, dirStart)
	if err != nil {
		return err
	}
	for _, f := range files {
		*entries = append(*entries, CatalogEntry{Path: joinArchivePath(prefix, f.name), Size: f.size, ModTime: int64(f.mtime), IsSymlink: f.link})
	}
	for _, d := range dirs {
		if d.start >= dirStart {
			return errors.New("does not precede parent")
		}
		p := joinArchivePath(prefix, d.name)
		*entries = append(*entries, CatalogEntry{Path: p, IsDir: true})
		if err := refWalkCatalog(data, d.start, p, depth+1, entries); err != nil {
			return err
		}
	}
	return nil
}

// testCatalog writes a catalog's tables as the pxar writer does: leaves first.
type testCatalog struct{ buf []byte }

func (c *testCatalog) table(body []byte, count int) uint64 {
	start := uint64(len(c.buf))
	head := append_u64_7bit(nil, uint64(count))
	c.buf = append_u64_7bit(c.buf, uint64(len(head)+len(body)))
	c.buf = append(append(c.buf, head...), body...)
	return start
}

func catalogItem(typ byte, name string, values ...uint64) []byte {
	b := append_u64_7bit([]byte{typ}, uint64(len(name)))
	b = append(b, name...)
	for _, v := range values {
		b = append_u64_7bit(b, v)
	}
	return b
}

// randomCatalog has folders of random size, some with a table larger than the
// walker's window, and now and then a name larger than it.
func (c *testCatalog) randomDir(r *rand.Rand, depth int) uint64 {
	type sub struct {
		name  string
		start uint64
	}
	var subs []sub
	if depth < 5 {
		for i := r.Intn(4); i > 0; i-- {
			subs = append(subs, sub{fmt.Sprintf("dir %d", i), c.randomDir(r, depth+1)})
		}
	}
	n := r.Intn(12)
	if r.Intn(12) == 0 {
		n = 600
	}
	start := uint64(len(c.buf)) // the table's own place: offsets are from it
	var body []byte
	for _, s := range subs {
		body = append(body, catalogItem('d', s.name, start-s.start)...)
	}
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("file %d of the folder.txt", i)
		if r.Intn(300) == 0 {
			name = strings.Repeat("long", 1000+r.Intn(3000))
		}
		if typ := "fffffflhbcps"[r.Intn(12)]; typ == 'f' {
			body = append(body, catalogItem(typ, name, r.Uint64()>>r.Intn(64), uint64(r.Uint32()))...)
		} else {
			body = append(body, catalogItem(typ, name)...)
		}
	}
	return c.table(body, len(subs)+n)
}

func randomCatalog(r *rand.Rand) []byte {
	c := &testCatalog{buf: append([]byte{}, catalog_magic...)}
	one, two := c.randomDir(r, 0), c.randomDir(r, 2)
	start := uint64(len(c.buf))
	return c.finish(append(catalogItem('d', "one.pxar.didx", start-one), catalogItem('d', "two.pxar.didx", start-two)...), 2)
}

func (c *testCatalog) finish(trailer []byte, count int) []byte {
	start := c.table(trailer, count)
	return binary.LittleEndian.AppendUint64(c.buf, start)
}

// TestWalkCatalogAsBefore: the same entries in the same order as the parser
// that had the whole catalog in memory, and an error where it gave one, also
// for damaged catalogs.
func TestWalkCatalogAsBefore(t *testing.T) {
	r := rand.New(rand.NewSource(181))
	bad, entries := 0, 0
	for i := 0; i < 60; i++ {
		data := randomCatalog(r)
		for try := 0; try < 30; try++ {
			d := data
			if try > 0 { // damaged
				d = bytes.Clone(data)
				for n := 1 + r.Intn(3); n > 0; n-- {
					d[r.Intn(len(d))] = byte(r.Intn(256))
				}
				if r.Intn(8) == 0 {
					d = d[:r.Intn(len(d))]
				}
			}
			want, wantErr := refParseCatalog(d)
			got, err := ParseCatalog(d)
			if (err == nil) != (wantErr == nil) || errors.Is(err, ErrNotCatalog) != errors.Is(wantErr, ErrNotCatalog) {
				t.Fatalf("catalog %d try %d: error %v, want %v", i, try, err, wantErr)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("catalog %d try %d: %d entries differ from the %d before", i, try, len(got), len(want))
			}
			if err != nil {
				bad++
			} else {
				entries += len(got)
			}
		}
		// One archive of the two.
		all, err := refParseCatalog(data)
		if err != nil {
			t.Fatal(err)
		}
		var want, got []CatalogEntry
		for _, e := range all {
			if e.Path == "two.pxar.didx" || strings.HasPrefix(e.Path, "two.pxar.didx/") {
				want = append(want, e)
			}
		}
		if err := WalkCatalog(bytes.NewReader(data), int64(len(data)), "two.pxar.didx", func(e CatalogEntry) error {
			got = append(got, e)
			return nil
		}); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("one archive: %d entries, want %d (%v)", len(got), len(want), err)
		}
	}
	if bad < 100 || entries < 10000 {
		t.Fatalf("too little tried: %d damaged, %d entries", bad, entries)
	}
}

func TestWalkCatalogStops(t *testing.T) {
	stop, n := errors.New("stop"), 0
	data := buildCatalog(t)
	if err := WalkCatalog(bytes.NewReader(data), int64(len(data)), "", func(CatalogEntry) error {
		if n++; n == 3 {
			return stop
		}
		return nil
	}); !errors.Is(err, stop) || n != 3 {
		t.Fatalf("%v after %d entries", err, n)
	}
}

// failingReader fails from byte at on.
type failingReader struct {
	io.ReaderAt
	at int64
}

var errSource = errors.New("chunk missing")

func (f failingReader) ReadAt(p []byte, off int64) (int, error) {
	if off+int64(len(p)) > f.at {
		return 0, errSource
	}
	return f.ReaderAt.ReadAt(p, off)
}

// TestLocalCatalog: the copy the walk reads is the catalog, in memory, in a
// temporary file, and in memory when there is no room for that file; what the
// server does not give is an error.
func TestLocalCatalog(t *testing.T) {
	oldAt, oldDir := CatalogSpillAt, RestoreSpillDir
	t.Cleanup(func() { CatalogSpillAt, RestoreSpillDir = oldAt, oldDir })
	data := make([]byte, 3<<20+77)
	rand.New(rand.NewSource(1)).Read(data)
	dir := t.TempDir()
	for _, c := range []struct {
		name  string
		at    int64
		dir   string
		spill bool
	}{
		{"memory", int64(len(data)), dir, false},
		{"temporary file", 1 << 20, dir, true},
		{"no temporary file", 1 << 20, filepath.Join(dir, "missing"), false},
	} {
		CatalogSpillAt, RestoreSpillDir = c.at, c.dir
		local, done, err := localCatalog(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if _, ok := local.(*io.SectionReader); ok != c.spill {
			t.Errorf("%s: kept in %T", c.name, local)
		}
		got := make([]byte, len(data))
		if n, err := local.ReadAt(got, 0); n != len(data) || (err != nil && err != io.EOF) || !bytes.Equal(got, data) {
			t.Errorf("%s: read back %d bytes, %v", c.name, n, err)
		}
		done()
		if _, _, err := localCatalog(failingReader{bytes.NewReader(data), 2 << 20}, int64(len(data))); !errors.Is(err, errSource) {
			t.Errorf("%s: a source that fails gave %v", c.name, err)
		}
	}
	if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
		t.Errorf("left behind: %v %v", left, err)
	}
}
