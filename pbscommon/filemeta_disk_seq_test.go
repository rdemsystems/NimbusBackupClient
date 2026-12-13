package pbscommon

import (
	"fmt"
	"testing"
)

// Details on disk looked up in the order they were written are read one after
// the other (the entry after the last one found), and every lookup still
// gives what the index gives: out of order, a path recorded twice (the later
// wins), a path not there, names JSON escapes.
func TestEntryFinderReadsOn(t *testing.T) {
	collectAt(t, 0) // only for its temporary folder
	s, err := newEntryStore(0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	var paths []string
	for i := 0; i < 200; i++ {
		p := fmt.Sprintf("dir %d/file %03d.txt", i/10, i)
		switch i {
		case 7:
			p = `odd "quoted" <name> & é.txt`
		case 8:
			p = "dir 0/tab\tand\\back"
		}
		paths = append(paths, p)
		if err := s.add(&FileMetaEntry{Path: p, Attrs: uint32(i)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.add(&FileMetaEntry{Path: paths[50], Attrs: 999}); err != nil { // recorded again, later
		t.Fatal(err)
	}
	if err := s.done(); err != nil {
		t.Fatal(err)
	}
	f := newEntryFinder(&BackupFileMeta{store: s})
	want := func(i int) uint32 {
		if i == 50 {
			return 999
		}
		return uint32(i)
	}
	for i, p := range paths {
		e, ok, err := f.find(p)
		if err != nil || !ok || e.Path != p || e.Attrs != want(i) {
			t.Fatalf("%q: %+v %v %v", p, e, ok, err)
		}
	}
	if f.seq < 190 {
		t.Errorf("only %d of %d lookups in order read on", f.seq, len(paths))
	}
	for _, i := range []int{150, 3, 50, 51, 199, 0, 7, 8} {
		if e, ok, err := f.find(paths[i]); err != nil || !ok || e.Attrs != want(i) {
			t.Fatalf("out of order %q: %+v %v %v", paths[i], e, ok, err)
		}
	}
	if _, ok, err := f.find("dir 0/file 000.tx"); ok || err != nil {
		t.Fatalf("a path not there: %v %v", ok, err)
	}
}
