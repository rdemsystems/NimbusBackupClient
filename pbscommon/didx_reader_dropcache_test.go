package pbscommon

import (
	"bytes"
	"testing"
)

// DropCache empties the cache and stops read-ahead; the reader still reads,
// fetching again what it needs.
func TestDIDXReaderAtDropCache(t *testing.T) {
	payloads := payloadsOf(4, 512)
	a := makeDIDX(t, nil, payloads...)
	want := bytes.Join(payloads, nil)
	f := newFakePBSWithDIDX(t, "a.didx", a, nil)
	r, _, err := f.NewDIDXReaderAt("a.didx", 8, nil)
	if err != nil {
		t.Fatalf("NewDIDXReaderAt: %v", err)
	}
	r.SetPrefetchEnabled(false)
	got := make([]byte, len(want))
	if _, err := r.ReadAt(got, 0); err != nil {
		t.Fatalf("ReadAt: %v", err)
	}
	if r.cache.ll.Len() != 4 {
		t.Fatalf("cache holds %d chunks before the drop, want 4", r.cache.ll.Len())
	}
	r.DropCache()
	if n := r.cache.ll.Len(); n != 0 || len(r.cache.items) != 0 {
		t.Fatalf("cache holds %d chunks after the drop", n)
	}
	before := f.totalFetches()
	buf := make([]byte, 16)
	if _, err := r.ReadAt(buf, 600); err != nil {
		t.Fatalf("ReadAt after the drop: %v", err)
	}
	if !bytes.Equal(buf, want[600:616]) {
		t.Errorf("read after the drop gives other bytes")
	}
	if f.totalFetches() != before+1 {
		t.Errorf("fetched %d chunks for one read after the drop, want 1 (no read-ahead)", f.totalFetches()-before)
	}
}

// PXARReader.DropCache drops the caches of both streams of a split archive
// (the TUI and app restores call it once every file is written), and a
// reader over something else is left alone.
func TestPXARReaderDropCache(t *testing.T) {
	payloads := payloadsOf(4, 512)
	f := newFakePBSWithDIDX(t, "a.didx", makeDIDX(t, nil, payloads...), nil)
	var rs []*DIDXReaderAt
	for i := 0; i < 2; i++ {
		r, _, err := f.NewDIDXReaderAt("a.didx", 8, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.SetPrefetchEnabled(false)
		if _, err := r.ReadAt(make([]byte, 4*512), 0); err != nil {
			t.Fatal(err)
		}
		rs = append(rs, r)
	}
	pr := &PXARReader{ra: rs[0], payloadRA: rs[1]}
	pr.DropCache()
	for i, r := range rs {
		if n := r.cache.ll.Len(); n != 0 {
			t.Fatalf("stream %d still holds %d chunks", i, n)
		}
	}
	(&PXARReader{ra: bytes.NewReader(nil)}).DropCache()
	(&PXARReader{}).DropCache()
}
