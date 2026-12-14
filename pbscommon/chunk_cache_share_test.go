package pbscommon

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// newTestGroup is two caches under one limit of 100 bytes, 25 of them the
// first's own part and 75 the second's.
func newTestGroup() (g *cacheGroup, a, b *chunkCache) {
	g = &cacheGroup{max: 100}
	return g, g.newCache(25), g.newCache(75)
}

// A cache may use what the other leaves free, and gives it back once the
// other needs its own part; neither is pushed below its part.
func TestCacheGroupBorrowsAndGivesBack(t *testing.T) {
	_, a, b := newTestGroup()
	for i := 0; i < 12; i++ {
		a.put(i, make([]byte, 10))
	}
	if a.bytes != 100 {
		t.Fatalf("alone, the first cache holds %d bytes, want the whole 100", a.bytes)
	}
	for i := 0; i < 20; i++ {
		b.put(i, make([]byte, 10))
		if a.bytes+b.bytes > 100 {
			t.Fatalf("after %d puts the group holds %d bytes", i+1, a.bytes+b.bytes)
		}
	}
	if a.bytes < 20 || a.bytes > 30 || b.bytes < 70 {
		t.Errorf("the caches hold %d and %d bytes, want about 25 and 75", a.bytes, b.bytes)
	}
	if _, ok := a.get(11); !ok {
		t.Error("the first cache lost its newest chunk to the other's reads")
	}
	if _, ok := b.get(19); !ok {
		t.Error("the chunk just stored must stay")
	}
}

// A chunk over the whole limit is kept while it is the newest, as in a cache
// on its own.
func TestCacheGroupKeepsAnOversizeChunk(t *testing.T) {
	_, a, b := newTestGroup()
	a.put(1, make([]byte, 10))
	b.put(1, make([]byte, 500))
	if _, ok := b.get(1); !ok {
		t.Error("the oversize chunk must stay until something newer arrives")
	}
	if _, ok := a.get(1); !ok {
		t.Error("the other cache is within its part and keeps its chunk")
	}
	b.put(2, make([]byte, 10))
	if a.bytes+b.bytes != 20 {
		t.Errorf("the group holds %d bytes, want 20", a.bytes+b.bytes)
	}
}

func TestCacheGroupConcurrent(t *testing.T) {
	g, a, b := newTestGroup()
	var wg sync.WaitGroup
	for n := 0; n < 8; n++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			c := a
			if n%2 == 1 {
				c = b
			}
			for i := 0; i < 500; i++ {
				c.put((n*31+i)%64, bytes.Repeat([]byte{1}, 1+i%9))
				c.get(i % 64)
				if i%100 == 99 {
					c.clear()
				}
			}
		}(n)
	}
	wg.Wait()
	g.makeRoom()
	if n := a.bytes + b.bytes; n > 100 || n < 0 {
		t.Errorf("the group holds %d bytes, limit 100", n)
	}
}

// settleReader waits until nothing is being read ahead, so that a test's
// outcome does not go by timing.
func settleReader(r *DIDXReaderAt) {
	for i := 0; i < 2000; i++ {
		r.inflightMu.Lock()
		n := len(r.inflight)
		r.inflightMu.Unlock()
		if n == 0 && len(r.prefetchSem) == 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

// The chunks of a restore are held to the byte limit whatever their size, and
// the read-ahead stays inside it: a walk that reads the metadata and the
// content in turn, with now and then a file of many chunks, fetches each chunk
// once.
func TestSharedCacheFetchesEachChunkOnce(t *testing.T) {
	chunksOf := func(n int) (cs [][]byte) {
		for i := 0; i < n; i++ {
			cs = append(cs, bytes.Repeat([]byte(fmt.Sprintf("%04d", i)), 3+i%10)) // 12 to 48 bytes
		}
		return cs
	}
	meta, payload := chunksOf(40), chunksOf(35*4+5*48)
	open := func(chunks [][]byte) *DIDXReaderAt {
		srv, _ := newFakeChunkServer(t, chunks, 0)
		t.Cleanup(srv.Close)
		return newTestReaderAt(&PBSClient{BaseURL: srv.URL, Client: readerTestClient(srv)}, buildFakeIndex(chunks))
	}
	m, p := open(meta), open(payload)
	ShareChunkCache(m, p)
	g := m.cache.group
	if g == nil || p.cache.group != g || g.max != ChunkCacheBytes || m.cache.maxBytes+p.cache.maxBytes != g.max {
		t.Fatalf("the readers do not share one limit: %+v", g)
	}
	// The same proportions in bytes: 128 for the metadata, 384 for the content.
	g.max, m.cache.maxBytes, p.cache.maxBytes = 512, 128, 384

	next, most := 0, int64(0)
	for ci := range meta {
		files := 4
		if ci%8 == 7 {
			files = 48 // a large file
		}
		for step := 0; step < files && next < len(payload); step++ {
			if step == 0 || files == 4 { // the walk looks at the metadata between small files
				if _, err := m.chunkAt(ci); err != nil {
					t.Fatal(err)
				}
				settleReader(m)
			}
			got, err := p.chunkAt(next)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, payload[next]) {
				t.Fatalf("payload chunk %d: wrong bytes", next)
			}
			next++
			settleReader(p)
			most = max(most, m.cache.bytes+p.cache.bytes)
		}
	}
	if next != len(payload) {
		t.Fatalf("read %d of %d payload chunks", next, len(payload))
	}
	for name, r := range map[string]*DIDXReaderAt{"metadata": m, "payload": p} {
		if st := r.Stats(); st.ChunksRefetched != 0 || st.ChunksFetched != len(r.idx.digests) {
			t.Errorf("%s: %d fetched, %d again; want %d and none", name, st.ChunksFetched, st.ChunksRefetched, len(r.idx.digests))
		}
	}
	if most > 512 {
		t.Errorf("the caches held %d bytes, limit 512", most)
	}
}

// readerCount is an archive in memory that notes the most readers it was told
// of at once, those left, and the count at each read of file content.
type readerCount struct {
	*bytes.Reader
	mu        sync.Mutex
	now, most int
	atRead    map[int]int
}

func (c *readerCount) addReaders(n int) {
	c.mu.Lock()
	c.now += n
	c.most = max(c.most, c.now)
	c.mu.Unlock()
}

func (c *readerCount) ReadAt(p []byte, off int64) (int, error) {
	if len(p) > 4096 {
		c.mu.Lock()
		c.atRead[c.now]++
		c.mu.Unlock()
	}
	return c.Reader.ReadAt(p, off)
}

// A parallel extraction counts as readers only those at work: one large file
// alone is read with the whole read-ahead, many files with a part each, and
// none are left at the end.
func TestParallelExtractionCountsReadersAtWork(t *testing.T) {
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "big.bin"), bytes.Repeat([]byte("0123456789abcdef"), 1<<18), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		if err := os.WriteFile(filepath.Join(src, fmt.Sprintf("small%03d.bin", i)), bytes.Repeat([]byte{byte(i)}, 20<<10), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	a := &PXARArchive{ArchiveName: "t.pxar.didx",
		WriteCB:        func(b []byte) error { buf.Write(b); return nil },
		CatalogWriteCB: func([]byte) error { return nil }}
	a.Create()
	if _, err := a.WriteDir(src, "", true); err != nil {
		t.Fatal(err)
	}
	run := func(includes []string) *readerCount {
		c := &readerCount{Reader: bytes.NewReader(buf.Bytes()), atRead: map[int]int{}}
		dst := t.TempDir()
		_, err := NewPXARReaderAt(c, int64(buf.Len())).ExtractWithRewriterParallel(
			func(p string) string { return filepath.Join(dst, filepath.FromSlash(p)) }, includes, true, 4)
		if err != nil {
			t.Fatal(err)
		}
		if c.now != 0 {
			t.Errorf("%v: %d readers left at the end", includes, c.now)
		}
		return c
	}
	if c := run([]string{"big.bin"}); c.most > 2 || len(c.atRead) == 0 {
		t.Errorf("one file: up to %d readers, reads by count %v; want the worker and at first the walker", c.most, c.atRead)
	}
	if c := run(nil); c.most < 2 || c.most > 5 {
		t.Errorf("all files: up to %d readers, want 2 to 5", c.most)
	}
}

// Workers that read at places of their own (addReaders) keep their read-ahead
// in the cache together; each with the whole of it, they do not.
func TestSharedCacheReadersFitTogether(t *testing.T) {
	var chunks [][]byte
	for i := 0; i < 250; i++ {
		chunks = append(chunks, bytes.Repeat([]byte(fmt.Sprintf("%04d", i)), 5)) // 20 bytes
	}
	srv, _ := newFakeChunkServer(t, chunks, 0)
	defer srv.Close()
	run := func(readers int) DIDXReaderAtStats {
		r := newTestReaderAt(&PBSClient{BaseURL: srv.URL, Client: readerTestClient(srv)}, buildFakeIndex(chunks))
		r.cache = newByteChunkCache(500) // 25 chunks
		r.addReaders(readers)
		for step := 0; step < 40; step++ {
			for w := 0; w < 5; w++ {
				// 10 chunks between one's last and the next one's first, so
				// none reads ahead into what another has been through.
				if _, err := r.chunkAt(w*50 + step); err != nil {
					t.Fatal(err)
				}
				settleReader(r)
			}
		}
		return r.Stats()
	}
	if st := run(0); st.ChunksRefetched == 0 {
		t.Errorf("five readers each reading ahead over the whole cache should fetch chunks again: %+v", st)
	}
	if st := run(5); st.ChunksRefetched != 0 || st.ChunksFetched < 200 {
		t.Errorf("five readers sharing it: %d fetched, %d again; want at least 200 and none", st.ChunksFetched, st.ChunksRefetched)
	}
}

// Read-ahead stops while paused and goes on as it was set before.
func TestPausePrefetch(t *testing.T) {
	var chunks [][]byte
	for i := 0; i < 60; i++ {
		chunks = append(chunks, []byte(fmt.Sprintf("chunk-%04d", i))) // 10 bytes
	}
	srv, _ := newFakeChunkServer(t, chunks, 0)
	defer srv.Close()
	r := newTestReaderAt(&PBSClient{BaseURL: srv.URL, Client: readerTestClient(srv)}, buildFakeIndex(chunks))
	r.LimitPrefetchToRanges([][2]int64{{0, 10}, {300, 350}})
	read := func(ci int) int {
		before := r.Stats().ChunksFetched
		if _, err := r.chunkAt(ci); err != nil {
			t.Fatal(err)
		}
		settleReader(r)
		return r.Stats().ChunksFetched - before
	}
	one, two := r.pausePrefetch(), r.pausePrefetch()
	if n := read(0); n != 1 {
		t.Errorf("paused: a read fetched %d chunks, want 1", n)
	}
	one()
	if n := read(30); n != 1 {
		t.Errorf("still paused by the second: a read fetched %d chunks, want 1", n)
	}
	two()
	if n := read(30); n != 4 {
		t.Errorf("resumed: %d chunks read ahead, want the 4 left of the range", n)
	}
}

// Finding many selected files in a classic archive, whose folder tables lie
// between the files' content, fetches only the chunks with the tables on the
// way: read-ahead at each of them fetched the content too, and pushed the
// tables out of the cache again.
func TestSelectionLookupReadsNoContent(t *testing.T) {
	src := t.TempDir()
	var includes []string
	for d := 0; d < 6; d++ {
		dir := filepath.Join(src, fmt.Sprintf("folder%d", d))
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 3; i++ {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("small%d.txt", i)), []byte{byte(d), byte(i)}, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, "big.bin"), bytes.Repeat([]byte{byte(d + 1)}, 100<<10), 0o644); err != nil {
			t.Fatal(err)
		}
		includes = append(includes, fmt.Sprintf("folder%d/small1.txt", d))
	}
	var buf bytes.Buffer
	a := &PXARArchive{ArchiveName: "t.pxar.didx",
		WriteCB:        func(b []byte) error { buf.Write(b); return nil },
		CatalogWriteCB: func([]byte) error { return nil }}
	a.Create()
	if _, err := a.WriteDir(src, "", true); err != nil {
		t.Fatal(err)
	}
	var chunks [][]byte
	for raw := buf.Bytes(); len(raw) > 0; {
		n := min(len(raw), 4<<10)
		chunks = append(chunks, raw[:n])
		raw = raw[n:]
	}
	srv, _ := newFakeChunkServer(t, chunks, 0)
	defer srv.Close()
	r := newTestReaderAt(&PBSClient{BaseURL: srv.URL, Client: readerTestClient(srv)}, buildFakeIndex(chunks))
	r.cache = newByteChunkCache(64 << 10) // 16 of the chunks
	spans, ok := NewPXARReaderAt(r, int64(buf.Len())).resolveIncludeSpans(includes)
	settleReader(r)
	if !ok || len(spans) != len(includes) {
		t.Fatalf("%d of %d selected files found, ok %v", len(spans), len(includes), ok)
	}
	// At most the table of the top, and for each folder its start, its table
	// and the selected file, each over two chunks.
	if st := r.Stats(); st.ChunksFetched > 2+6*len(includes) || st.ChunksRefetched > 0 {
		t.Errorf("%d of %d chunks fetched, %d again", st.ChunksFetched, len(chunks), st.ChunksRefetched)
	}
}

// A reader on its own is held to the limit too.
func TestNewDIDXReaderAtByteLimit(t *testing.T) {
	a := makeDIDX(t, nil, payloadsOf(2, 64)...)
	r, _, err := newFakePBSWithDIDX(t, "a.didx", a, nil).NewDIDXReaderAt("a.didx", 64, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.cache.maxBytes != ChunkCacheBytes || r.cache.cap != 64 {
		t.Errorf("limits %d bytes and %d chunks, want %d and 64", r.cache.maxBytes, r.cache.cap, ChunkCacheBytes)
	}
}
