package pbscommon

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The set takes exactly what the rule written out takes (pathMatches,
// pathSelected), for any paths.
func TestPathSelectionIsTheRule(t *testing.T) {
	rng := rand.New(rand.NewSource(180))
	names := []string{"a", "b", "ab", "a.b", "a b", "", "ä"}
	randPath := func() string {
		parts := make([]string, 1+rng.Intn(5))
		for i := range parts {
			parts[i] = names[rng.Intn(len(names))]
		}
		return strings.Trim(strings.Join(parts, "/"), "/")
	}
	for round := 0; round < 3000; round++ {
		in := make([]string, rng.Intn(6))
		for i := range in {
			in[i] = randPath()
		}
		in = NormalizeIncludes(in)
		s := newPathSelection(in)
		for i := 0; i < 20; i++ {
			p := randPath()
			if got, want := s.matches(p), pathMatches(p, in); got != want {
				t.Fatalf("selection %q matches %q: %v, want %v", in, p, got, want)
			}
			if got, want := s.takes(p), pathSelected(p, in); got != want {
				t.Fatalf("selection %q takes %q: %v, want %v", in, p, got, want)
			}
		}
	}
}

// scatterTree is 40 folders with a 60 KiB file before and one after a small
// one, so that small files picked from several folders are far apart.
func scatterTree(t *testing.T) string {
	t.Helper()
	src := t.TempDir()
	for d := 0; d < 40; d++ {
		dir := filepath.Join(src, fmt.Sprintf("group%d", d%4), fmt.Sprintf("folder%02d", d))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, f := range []struct {
			name string
			size int
		}{{"a-large.bin", 60 << 10}, {"small.txt", 100}, {"z-large.bin", 60 << 10}} {
			if err := os.WriteFile(filepath.Join(dir, f.name), bytes.Repeat([]byte{byte(d), byte(f.size >> 10), 7}, f.size/3), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	return src
}

// inChunks serves stream in chunks of 4 KiB through a DIDXReaderAt.
func inChunks(t *testing.T, stream []byte) *DIDXReaderAt {
	t.Helper()
	var chunks [][]byte
	for raw := stream; len(raw) > 0; {
		n := min(len(raw), 4<<10)
		chunks = append(chunks, raw[:n])
		raw = raw[n:]
	}
	srv, _ := newFakeChunkServer(t, chunks, 0)
	t.Cleanup(srv.Close)
	r := newTestReaderAt(&PBSClient{BaseURL: srv.URL, Client: readerTestClient(srv)}, buildFakeIndex(chunks))
	r.cache = newByteChunkCache(256 << 10) // 64 of the chunks
	return r
}

// openInChunks is the archive of src read in chunks, with the stream its
// content is in.
func openInChunks(t *testing.T, src string, split bool) (pr *PXARReader, meta, data *DIDXReaderAt) {
	t.Helper()
	m, p, _ := writeArchive(t, src, split)
	meta = inChunks(t, m)
	if !split {
		return NewPXARReaderAt(meta, int64(len(m))), meta, meta
	}
	data = inChunks(t, p)
	pr, err := NewSplitPXARReaderAt(meta, int64(len(m)), data, int64(len(p)))
	if err != nil {
		t.Fatal(err)
	}
	return pr, meta, data
}

// Files picked from all over an archive are restored by reading the chunks
// they are in, not those between, whichever kind of archive and extraction
// (issue #180: a pattern that picked 3 MiB fetched the whole content).
func TestScatteredSelectionReadsItsChunksOnly(t *testing.T) {
	src := scatterTree(t)
	var includes []string
	for d := 1; d < 40; d += 3 {
		includes = append(includes, fmt.Sprintf("group%d/folder%02d/small.txt", d%4, d))
	}
	for _, split := range []bool{true, false} {
		for _, parallel := range []bool{false, true} {
			name := fmt.Sprintf("split %v parallel %v", split, parallel)
			pr, meta, data := openInChunks(t, src, split)
			dst := t.TempDir()
			to := func(p string) string { return filepath.Join(dst, filepath.FromSlash(p)) }
			var err error
			if parallel {
				_, err = pr.ExtractWithRewriterParallel(to, includes, true, 3)
			} else {
				_, err = pr.ExtractWithRewriter(to, includes, true)
			}
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			settleReader(data)
			// A file is in one chunk or two. A classic archive has the folder
			// tables there too: of the top folder, of the 4 groups, and each
			// folder's start and its table, each in up to two chunks.
			want := 1 + 2*len(includes)
			if !split {
				want += 2*5 + 2*4 + 4*len(includes)
			}
			if st := data.Stats(); st.ChunksFetched > want || st.ChunksRefetched > 0 {
				t.Errorf("%s: %d of %d chunks fetched, %d again; want at most %d", name, st.ChunksFetched, len(data.idx.digests), st.ChunksRefetched, want)
			}
			// The metadata is read once to find the files and their content,
			// and once to restore them.
			if split {
				settleReader(meta)
				if st := meta.Stats(); st.ChunksFetched > 2*len(meta.idx.digests) {
					t.Errorf("%s: %d metadata chunks fetched, there are %d", name, st.ChunksFetched, len(meta.idx.digests))
				}
			}
			n := 0
			_ = filepath.WalkDir(dst, func(p string, d os.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					n++
					rel, _ := filepath.Rel(dst, p)
					got, _ := os.ReadFile(p)
					if orig, _ := os.ReadFile(filepath.Join(src, rel)); len(got) == 0 || !bytes.Equal(got, orig) {
						t.Errorf("%s: %s differs", name, rel)
					}
				}
				return nil
			})
			if n != len(includes) {
				t.Errorf("%s: %d files restored, want %d", name, n, len(includes))
			}
		}
	}
}

// A path that is not in the archive makes the restore walk all of it. In a
// classic archive that passes over the other files' content without reading
// it.
func TestMissingPathDoesNotReadTheContent(t *testing.T) {
	src := t.TempDir()
	for i := 0; i < 6; i++ {
		if err := os.WriteFile(filepath.Join(src, fmt.Sprintf("f%d.bin", i)), bytes.Repeat([]byte{byte(i), 1}, 200<<10), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, split := range []bool{true, false} {
		pr, _, data := openInChunks(t, src, split)
		dst := t.TempDir()
		res, err := pr.ExtractFiltered(dst, []string{"f3.bin", "nowhere/x"}, true)
		if err != nil {
			t.Fatal(err)
		}
		settleReader(data)
		want := 101 + 2 // the file's own chunks
		if !split {
			// Where each of the others starts and the tables, and what was read
			// ahead past the end of the file.
			want += 5*2 + 2 + chunkPrefetchWindow
		}
		if st := data.Stats(); st.ChunksFetched > want {
			t.Errorf("split %v: %d of %d chunks fetched, want at most %d", split, st.ChunksFetched, len(data.idx.digests), want)
		}
		if fi, err := os.Stat(filepath.Join(dst, "f3.bin")); err != nil || fi.Size() != 400<<10 {
			t.Errorf("split %v: f3.bin not restored: %v, %v", split, err, res)
		}
		if !data.following {
			t.Errorf("split %v: read-ahead no longer follows the reads", split)
		}
	}
}

// Limits of one restore do not hold the next one back, and the figures given
// first are the extraction's, found once.
func TestLimitToSelection(t *testing.T) {
	src := scatterTree(t)
	for _, split := range []bool{true, false} {
		pr, meta, data := openInChunks(t, src, split)
		sel := []string{"group1/folder05", "group2/folder10/small.txt"}
		got, err := pr.LimitToSelection(sel)
		if err != nil {
			t.Fatal(err)
		}
		if got.Ranges != 2 || got.Chunks < 31 || got.Chunks > 34 || got.Bytes < 120<<10 {
			t.Errorf("split %v: %+v", split, got)
		}
		found := pr.found
		dst := t.TempDir()
		to := func(p string) string { return filepath.Join(dst, filepath.FromSlash(p)) }
		if _, err := pr.ExtractWithRewriter(func(p string) string {
			if pr.found != found {
				t.Error("looked up again")
			}
			return to(p)
		}, sel, true); err != nil {
			t.Fatal(err)
		}
		if pr.found != nil || data.prefetchAllowed == nil {
			t.Errorf("split %v: found %v kept, or the limits were gone", split, pr.found)
		}
		if _, err := pr.ExtractWithRewriter(to, nil, true); err != nil {
			t.Fatal(err)
		}
		if data.prefetchAllowed != nil || meta.prefetchAllowed != nil {
			t.Errorf("split %v: a whole restore is still held to the earlier selection", split)
		}
		if _, err := pr.LimitToSelection([]string{"", "/"}); err == nil {
			t.Error("an empty selection was narrowed")
		}
	}
}

// Every selected path is found where the lookup one by one finds it; those
// inside another and those given twice are dropped.
func TestResolveManyIncludes(t *testing.T) {
	m, _, _ := writeArchive(t, scatterTree(t), true)
	meta := bytes.NewReader(m)
	pr, err := NewSplitMetadataReaderAt(meta, int64(len(m)))
	if err != nil {
		t.Fatal(err)
	}
	var includes, want []string
	for d := 0; d < 40; d++ {
		dir := fmt.Sprintf("group%d/folder%02d", d%4, d)
		includes = append(includes, dir+"/small.txt", dir+"/z-large.bin")
		if d%5 == 0 {
			includes = append(includes, dir, dir)
			want = append(want, dir)
		} else {
			want = append(want, dir+"/small.txt", dir+"/z-large.bin")
		}
	}
	spans, ok := pr.resolveIncludeSpans(includes)
	if !ok || len(spans) != len(want) {
		t.Fatalf("%d spans, %v; want %d", len(spans), ok, len(want))
	}
	byStart := map[int64]includeSpan{}
	for _, s := range spans {
		byStart[s.start] = s
	}
	for _, p := range want {
		start, end, parent, err := pr.ResolveArchivePathBST(p)
		if err != nil {
			t.Fatal(err)
		}
		if s, ok := byStart[start]; !ok || s.end != end || s.parent() != parent {
			t.Errorf("%s: found %+v, want %d to %d in %s", p, s, start, end, parent)
		}
	}
	if !slices.IsSortedFunc(spans, func(a, b includeSpan) int { return int(a.start - b.start) }) {
		t.Error("the spans are not in the archive's order")
	}
}

// failsOnceReader fails one read, the nth.
type failsOnceReader struct {
	*bytes.Reader
	nth int
}

func (f *failsOnceReader) ReadAt(p []byte, off int64) (int, error) {
	if f.nth--; f.nth == 0 {
		return 0, errors.New("connection reset")
	}
	return f.Reader.ReadAt(p, off)
}

// A read that fails during the lookup does not count as a path that is not
// there: the next lookup is made again. One that is not there is not looked
// for twice.
func TestLookupTriesAgainAfterAFailedRead(t *testing.T) {
	archive, _, _ := writeArchive(t, scatterTree(t), false)
	ra := &failsOnceReader{Reader: bytes.NewReader(archive), nth: 4}
	pr := NewPXARReaderAt(ra, int64(len(archive)))
	sel := []string{"group1/folder05/small.txt"}
	if _, ok := pr.resolveIncludeSpans(sel); ok || ra.nth > 0 {
		t.Fatal("the read did not fail")
	}
	if spans, ok := pr.resolveIncludeSpans(sel); !ok || len(spans) != 1 {
		t.Error("the failed read was taken for a missing path")
	}
	missing := []string{"group1/nothing"}
	if _, ok := pr.resolveIncludeSpans(missing); ok {
		t.Error("a missing path was found")
	}
	before := ra.nth
	if _, ok := pr.resolveIncludeSpans(missing); ok || ra.nth != before {
		t.Error("the missing path was looked for again")
	}
}

// Paths given in any order are looked up in the archive's, so the metadata is
// not gone through again and again.
func TestLookupGoesByTheArchivesOrder(t *testing.T) {
	m, _, _ := writeArchive(t, scatterTree(t), true)
	meta := inChunks(t, m)
	meta.cache = newByteChunkCache(8 << 10) // 2 of the chunks
	pr, err := NewSplitMetadataReaderAt(meta, int64(len(m)))
	if err != nil {
		t.Fatal(err)
	}
	meta.SetPrefetchEnabled(false) // its extent depends on the timing
	var includes []string
	for d := 0; d < 40; d++ {
		includes = append(includes, fmt.Sprintf("group%d/folder%02d/small.txt", d%4, d))
	}
	fetched := func(in []string) int {
		pr.found = nil
		before := meta.Stats().ChunksFetched
		if _, ok := pr.resolveIncludeSpans(in); !ok {
			t.Fatal("not found")
		}
		return meta.Stats().ChunksFetched - before
	}
	inOrder := slices.Sorted(slices.Values(includes))
	fetched(inOrder) // so that both start with the same chunks held
	mixed := fetched(includes)
	if sorted := fetched(inOrder); mixed != sorted {
		t.Errorf("%d chunks fetched, %d with the paths in order", mixed, sorted)
	}
}

// An overwrite of some kinds only looks for links in the selection, without
// reading any content.
func TestOverwriteRewriterReadsNoContent(t *testing.T) {
	src := scatterTree(t)
	if err := os.Symlink("small.txt", filepath.Join(src, "group1", "folder05", "link")); err != nil {
		t.Skip("no symbolic links here: ", err)
	}
	pr, _, data := openInChunks(t, src, true)
	settleReader(data)
	before := data.Stats().ChunksFetched
	if before > 1 {
		t.Errorf("opening the archive fetched %d chunks of content", before)
	}
	dst := t.TempDir()
	if err := os.WriteFile(filepath.Join(dst, "there"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, includes := range [][]string{nil, {"group1/folder05"}} {
		rw, err := RestoreChoices{Overwrite: OverwriteKinds{Files: true}}.OverwriteRewriter(pr, includes, func(string) string { return filepath.Join(dst, "there") })
		if err != nil {
			t.Fatal(err)
		}
		if rw("group1/folder05/link") != "" || rw("group1/folder05/small.txt") == "" {
			t.Errorf("selection %v: the link may be replaced, or the file not", includes)
		}
	}
	settleReader(data)
	if n := data.Stats().ChunksFetched - before; n != 0 {
		t.Errorf("%d chunks of content fetched", n)
	}
}

// numberedReader is a reader over n chunks of 10 bytes and a count of what a
// read of one chunk fetches.
func numberedReader(t *testing.T, n int) (*DIDXReaderAt, func(ci int) int) {
	t.Helper()
	var chunks [][]byte
	for i := 0; i < n; i++ {
		chunks = append(chunks, []byte(fmt.Sprintf("chunk-%04d", i)))
	}
	srv, _ := newFakeChunkServer(t, chunks, 0)
	t.Cleanup(srv.Close)
	r := newTestReaderAt(&PBSClient{BaseURL: srv.URL, Client: readerTestClient(srv)}, buildFakeIndex(chunks))
	return r, func(ci int) int {
		before := r.Stats().ChunksFetched
		if _, err := r.chunkAt(ci); err != nil {
			t.Fatal(err)
		}
		settleReader(r)
		return r.Stats().ChunksFetched - before
	}
}

// Following the reads: nothing after a jump, more the longer they go straight
// on, and the limits set apply again afterwards.
func TestFollowPrefetch(t *testing.T) {
	r, read := numberedReader(t, 400)
	r.LimitPrefetchToRanges([][2]int64{{3900, 3950}})
	r.followPrefetch(true)
	for _, ci := range []int{200, 300, 100} {
		if n := read(ci); n != 1 {
			t.Errorf("a jump to %d fetched %d chunks, want 1", ci, n)
		}
	}
	if n := read(101); n != 1+2 {
		t.Errorf("the chunk after it fetched %d, want itself and 2", n)
	}
	total := 0
	for ci := 102; ci < 112; ci++ {
		total += read(ci)
	}
	if total < 14 || total > 16*2 {
		t.Errorf("going on fetched %d chunks for 10 reads", total)
	}
	r.followPrefetch(false)
	if n := read(50); n != 1 {
		t.Errorf("limited again: a read elsewhere fetched %d chunks, want 1", n)
	}
	if n := read(390); n != 5 {
		t.Errorf("limited again: %d chunks fetched, want the 5 of the range", n)
	}
}

// Chunks far apart that a selection needs are read ahead too, once the reads
// go from one to the next.
func TestPrefetchJumpsToTheNextRange(t *testing.T) {
	r, read := numberedReader(t, 2000)
	var ranges [][2]int64
	for ci := 0; ci < 2000; ci += 100 {
		ranges = append(ranges, [2]int64{int64(ci * 10), int64(ci*10 + 5)})
	}
	if n := r.LimitPrefetchToRanges(ranges); n != 20 {
		t.Fatalf("%d chunks in the ranges, want 20", n)
	}
	if n := read(0); n != 1 {
		t.Errorf("the first read fetched %d chunks, want 1", n)
	}
	if n := read(100); n != 3 {
		t.Errorf("the second fetched %d chunks, want itself and 2", n)
	}
	waits := 0
	for ci := 200; ci < 2000; ci += 100 {
		if !r.cache.has(ci) {
			waits++
		}
		read(ci)
	}
	if waits != 0 {
		t.Errorf("%d chunks had to be waited for", waits)
	}
	if st := r.Stats(); st.ChunksFetched != 20 || st.ChunksRefetched != 0 {
		t.Errorf("%d fetched, %d again; want the 20 needed", st.ChunksFetched, st.ChunksRefetched)
	}
}

func TestAllowedNeighbours(t *testing.T) {
	runs := [][2]int{{2, 4}, {9, 9}}
	for ci, want := range map[int][2]int{0: {-1, 2}, 2: {-1, 3}, 3: {2, 4}, 4: {3, 9}, 6: {4, 9}, 9: {4, -1}, 12: {9, -1}} {
		if got := [2]int{allowedBefore(runs, ci), allowedAfter(runs, ci)}; got != want {
			t.Errorf("around %d: %v, want %v", ci, got, want)
		}
	}
	if allowedBefore(nil, 5) != 4 || allowedAfter(nil, 5) != 6 || allowedAfter([][2]int{}, 5) != -1 {
		t.Error("without runs any chunk is allowed, with none none")
	}
}

// BenchmarkScatteredSelection: 50,000 files picked from an archive of 100,000.
func BenchmarkScatteredSelection(b *testing.B) {
	var includes []string
	for i := 0; i < 50000; i++ {
		includes = append(includes, fmt.Sprintf("d%03d/f%05d", i%500, i*2))
	}
	for i := 0; i < b.N; i++ {
		s := newPathSelection(includes)
		for j := 0; j < 100000; j++ {
			s.matches(fmt.Sprintf("d%03d/f%05d", j%500, j))
		}
	}
}
