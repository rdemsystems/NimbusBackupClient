package pbscommon

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// chunkFetchTimeout bounds a SINGLE chunk fetch (see GetChunkData's doc
// comment for why this exists — a stuck HTTP/2 stream on an otherwise-healthy
// connection can hang forever with no other protection). Chunks are at most
// ~16MB (the chunker's own max size), so even a slow link should comfortably
// finish well inside this.
const chunkFetchTimeout = 60 * time.Second

// chunkPrefetchWindow/chunkPrefetchConcurrency bound the background read-ahead
// added 2026-09-23 after a restore measured at ~6MB/s: chunkAt used to fetch
// exactly one chunk at a time, fully sequential (request, wait for the full
// round-trip, only then request the next), so throughput was bounded by
// per-chunk latency rather than link bandwidth. Since PXAR extraction walks
// the stream in mostly-linear order, whichever chunk chunkAt just resolved
// triggers background fetches of the next few indices into the same LRU
// cache, so by the time the sequential reader actually asks for them they are
// often already there. HTTP/2 (already in use for the PBS connection)
// multiplexes concurrent streams over the one connection, so this needs no
// extra connections, just extra goroutines issuing concurrent requests.
const (
	chunkPrefetchWindow      = 32 // how many chunks ahead of the one just resolved to prefetch
	chunkPrefetchConcurrency = 16 // max background prefetch fetches in flight at once
)

// ErrReadCancelled is returned by a DIDXReaderAt read once its cancel predicate
// reports true, so a long lazy walk (e.g. a cross-snapshot search) can be
// aborted between chunk fetches instead of running to completion.
var ErrReadCancelled = errors.New("read cancelled")

// DIDXReaderAt is an io.ReaderAt over a PBS dynamic-index archive that fetches
// referenced chunks from the server ON DEMAND, with a small LRU cache, instead
// of downloading and reassembling the whole archive into a temp file first.
//
// This is what makes selective restore cheap: PXARReader.walk skips the payload
// of files the caller did not select (it never ReadAt's those byte ranges), so
// the chunks that hold only unselected payload are never fetched. It also removes
// the "free %TEMP% space == archive size" requirement of the temp-file path,
// which is the prerequisite for backing up large drives without splitting.
//
// A cache is mandatory, not an optimization: walking reads many tiny headers
// (16 bytes) that fall inside the same multi-MB chunk, so without caching the
// last-used chunks every header read would re-download and re-decompress a whole
// chunk.
type DIDXReaderAt struct {
	pbs      *PBSClient
	idx      *didxIndex
	cache    *chunkCache
	blobs    *chunkCache // optional second level: chunks as stored on the server, see SetBlobCacheBytes
	progress func(fetched, total int)
	cancel   func() bool // optional; when it returns true, reads abort with ErrReadCancelled

	// ctx is the parent for each chunk fetch's own chunkFetchTimeout deadline
	// (see that const's doc comment). Cancelling ctx (e.g. a user-triggered
	// restore cancel) aborts an in-flight fetch immediately, same as the
	// timeout firing on its own if nothing cancels it first. Defaults to
	// context.Background() when the caller has none to offer (e.g. plain
	// browsing calls that don't go through a cancellable restore).
	ctx context.Context

	mu      sync.Mutex // serializes fetch bookkeeping (fetched counter, prefetch bound)
	fetched int

	// prefetchOff disables read-ahead entirely; prefetchLimit, when > 0, is an
	// EXCLUSIVE upper bound on the chunk index triggerPrefetch may fetch — see
	// LimitPrefetchTo. Zero values mean unbounded read-ahead (the original,
	// whole-archive-restore behavior), so a DIDXReaderAt built without
	// NewDIDXReaderAt still prefetches.
	prefetchOff   bool
	prefetchLimit int
	// paused counts the pausePrefetch calls not yet ended.
	paused int
	// following makes the read-ahead follow the reads, see followPrefetch.
	following bool
	// followed is the chunk the read-ahead was last done for while following:
	// a listing reads thousands of small records from one chunk.
	followed int
	// prefetchWindow is how many chunks ahead to read (0 = chunkPrefetchWindow).
	prefetchWindow int
	// readers is how many goroutines read at places of their own now (0 = 1):
	// each reads ahead within its part of the cache's bytes, see addReaders.
	readers int
	// seen marks every chunk index fetched at least once, so a second fetch
	// of the same chunk (it fell out of the cache before it was used again)
	// is counted as a refetch.
	seen      []bool
	refetched int
	// prefetchAllowed, when non-nil, restricts read-ahead to these inclusive
	// [first, last] chunk-index runs, sorted — see LimitPrefetchToRanges.
	prefetchAllowed [][2]int

	// inflight coalesces concurrent requests for the SAME chunk index (from
	// ReadAt's own caller racing a background prefetch worker, or two
	// prefetch triggers overlapping) into a single network fetch instead of
	// issuing duplicate requests. Keyed by chunk index; the channel is closed
	// once that chunk's fetch attempt finishes (success or failure).
	inflightMu sync.Mutex
	inflight   map[int]chan struct{}

	// prefetchSem bounds how many background prefetch fetches run at once,
	// independent of however many ReadAt callers exist.
	prefetchSem chan struct{}

	// fetchNanos/hashNanos accumulate wall-clock time spent in GetChunkData
	// (network round-trip + zstd decompression) and in the SHA-256 digest
	// check, across every chunk this reader has fetched — including
	// background prefetch workers, all summing into the same counters.
	// Diagnostic only (see Stats' doc comment): added 2026-09-23 to find out
	// where restore time actually goes once network latency was no longer
	// the dominant cost after prefetching landed.
	fetchNanos atomic.Int64
	hashNanos  atomic.Int64
}

// DIDXReaderAtStats is a snapshot of where this reader's cumulative fetch
// time went. Nanos are SUMMED across however many chunks/goroutines did the
// work, not wall-clock — with prefetch running several fetches concurrently,
// this can exceed the restore's real elapsed time. That's fine for its
// purpose: comparing FetchNanos against HashNanos (and, in the caller, against
// the extraction/write side's own totals) shows which phase dominates the
// real work, without needing per-chunk log spam.
type DIDXReaderAtStats struct {
	FetchNanos    int64 // cumulative time inside GetChunkData (network + decompress)
	HashNanos     int64 // cumulative time verifying each chunk's SHA-256
	ChunksFetched int   // count of chunks actually fetched from the server (cache hits don't count)
	// ChunksRefetched is the part of ChunksFetched that fetched a chunk a
	// second (or later) time because it had left the cache.
	ChunksRefetched int
}

// Stats returns a snapshot of this reader's cumulative fetch/hash time so far.
func (r *DIDXReaderAt) Stats() DIDXReaderAtStats {
	r.mu.Lock()
	fetched, refetched := r.fetched, r.refetched
	r.mu.Unlock()
	return DIDXReaderAtStats{
		FetchNanos:      r.fetchNanos.Load(),
		HashNanos:       r.hashNanos.Load(),
		ChunksFetched:   fetched,
		ChunksRefetched: refetched,
	}
}

// SetPrefetchWindow sets how many chunks ahead of each read are fetched in the
// background. Several readers sharing one cache (parallel extraction workers)
// each read ahead, so with the default window they push each other's chunks
// out before they are used; a smaller window keeps all of them inside the
// cache. n <= 0 restores the default.
func (r *DIDXReaderAt) SetPrefetchWindow(n int) {
	r.mu.Lock()
	r.prefetchWindow = n
	r.mu.Unlock()
}

// addReaders says that n more goroutines (fewer, below 0) read through this
// reader at places of their own: a parallel extraction's workers and its
// walker. Each reads ahead within its part of the cache's bytes, so they do
// not push each other's chunks out before they are used (3,744 fetched for
// 3,620 needed on a file server).
func (r *DIDXReaderAt) addReaders(n int) {
	r.mu.Lock()
	r.readers += n
	r.mu.Unlock()
}

// SetCancelCheck installs a predicate polled before each read and chunk fetch;
// once it returns true the reader aborts with ErrReadCancelled. Pass nil to
// disable. Set it immediately after construction and before the first read —
// it is read without locking and is not safe to change concurrently with reads.
func (r *DIDXReaderAt) SetCancelCheck(fn func() bool) { r.cancel = fn }

// SetContext installs the parent context each chunk fetch's own
// chunkFetchTimeout deadline derives from (see the ctx field's doc comment).
// Pass nil to reset to context.Background(). Set immediately after
// construction and before the first read, same rule as SetCancelCheck.
func (r *DIDXReaderAt) SetContext(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	r.ctx = ctx
}

// NewDIDXReaderAt downloads and parses the .didx index for archiveName and
// returns a lazy reader over the reconstructed stream plus its total size. The
// PBSClient must stay Connected (reader session) for the lifetime of the reader,
// since chunks are fetched as the caller reads. cacheChunks defaults to 32; the
// chunks kept are also held to ChunkCacheBytes.
// progress (optional) is called with (chunksFetchedSoFar, totalChunks) each time
// a NEW chunk is fetched from the server (cache hits do not advance it).
// An encrypted archive and a key that cannot read it are refused first, with
// a *SnapshotKeyError (CheckArchiveKey).
func (pbs *PBSClient) NewDIDXReaderAt(archiveName string, cacheChunks int, progress func(fetched, total int)) (*DIDXReaderAt, int64, error) {
	if cacheChunks <= 0 {
		cacheChunks = 32
	}
	if err := pbs.CheckArchiveKey(archiveName); err != nil {
		return nil, 0, err
	}
	idx, err := pbs.downloadDIDXIndex(archiveName)
	if err != nil {
		return nil, 0, err
	}
	cache := newChunkCache(cacheChunks)
	cache.maxBytes = ChunkCacheBytes
	return &DIDXReaderAt{
		pbs:         pbs,
		idx:         idx,
		cache:       cache,
		progress:    progress,
		ctx:         context.Background(),
		inflight:    make(map[int]chan struct{}),
		prefetchSem: make(chan struct{}, chunkPrefetchConcurrency),
	}, int64(idx.total), nil
}

// SetPrefetchEnabled turns background read-ahead off (false) or back on,
// unbounded (true). Used around ResolveArchivePathBST, whose GOODBYE-table
// lookups are random access: each one would otherwise trigger a useless
// 32-chunk prefetch past the table it just read.
func (r *DIDXReaderAt) SetPrefetchEnabled(enabled bool) {
	r.mu.Lock()
	r.prefetchOff = !enabled
	r.prefetchLimit = 0
	r.prefetchAllowed = nil
	r.mu.Unlock()
}

// pausePrefetch stops read-ahead until the function it returns is called,
// whatever limits are set meanwhile or were set before: for lookups that jump
// about the archive, whose read-ahead is of no use and pushes the chunks they
// come back to out of the cache.
func (r *DIDXReaderAt) pausePrefetch() (resume func()) {
	r.mu.Lock()
	r.paused++
	r.mu.Unlock()
	return func() {
		r.mu.Lock()
		r.paused--
		r.mu.Unlock()
	}
}

// followPrefetch makes the read-ahead follow the reads, whatever limits are
// set, or ends that: nothing after a jump, then twice as many chunks as were
// read one after another. For a walk over an archive whose content is passed
// over: past small files it goes straight through the chunks, past large ones
// it jumps, and what lies between is never read.
func (r *DIDXReaderAt) followPrefetch(on bool) {
	r.mu.Lock()
	r.following, r.followed = on, -1
	r.mu.Unlock()
}

// LimitPrefetchToRanges restricts background read-ahead to chunks that
// overlap one of the byte ranges [start, end), and returns how many distinct
// chunks those ranges cover. A selective restore passes the ranges it will
// read (PXARReader.SelectionRanges), so read-ahead never fetches a chunk that
// holds only unselected data, and the returned count is the restore's real
// chunk total. Reads outside the ranges still work (fetched on demand); they
// just never trigger read-ahead into chunks the ranges do not reach. No
// ranges disables read-ahead.
func (r *DIDXReaderAt) LimitPrefetchToRanges(ranges [][2]int64) int {
	total := int64(r.idx.total)
	sorted := append([][2]int64(nil), ranges...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i][0] < sorted[j][0] })
	runs := make([][2]int, 0, len(sorted))
	for _, rg := range sorted {
		start, end := rg[0], rg[1]
		if start < 0 {
			start = 0
		}
		if end > total {
			end = total
		}
		if end <= start {
			continue
		}
		first := r.chunkIndexAt(uint64(start))
		last := r.chunkIndexAt(uint64(end - 1))
		if n := len(runs); n > 0 && first <= runs[n-1][1]+1 {
			if last > runs[n-1][1] {
				runs[n-1][1] = last
			}
			continue
		}
		runs = append(runs, [2]int{first, last})
	}
	count := 0
	for _, run := range runs {
		count += run[1] - run[0] + 1
	}
	r.mu.Lock()
	r.prefetchOff = false
	r.prefetchLimit = 0
	r.prefetchAllowed = runs // not nil, so no ranges allow nothing
	r.mu.Unlock()
	return count
}

// allowedAfter is the first chunk after ci that lies in one of the runs (nil:
// any chunk), -1 when there is none.
func allowedAfter(runs [][2]int, ci int) int {
	if runs == nil {
		return ci + 1
	}
	i := sort.Search(len(runs), func(i int) bool { return runs[i][1] > ci })
	if i == len(runs) {
		return -1
	}
	return max(ci+1, runs[i][0])
}

// allowedBefore is the last chunk before ci that lies in one of the runs (nil:
// any chunk), -1 when there is none.
func allowedBefore(runs [][2]int, ci int) int {
	if runs == nil {
		return ci - 1
	}
	i := sort.Search(len(runs), func(i int) bool { return runs[i][0] >= ci }) - 1
	if i < 0 {
		return -1
	}
	return min(ci-1, runs[i][1])
}

// readBefore counts how many of the chunks before ci that lie in the runs are
// still held, going back from it and at most most: how far the reads have come
// one after another.
func (r *DIDXReaderAt) readBefore(runs [][2]int, ci, most int) int {
	n := 0
	for n < most {
		if ci = allowedBefore(runs, ci); ci < 0 || !r.cache.has(ci) {
			break
		}
		n++
	}
	return n
}

// LimitPrefetchTo restricts background read-ahead so it never fetches chunks
// lying wholly past byte offset endOffset (exclusive). Added 2026-10-01 after
// a real selective restore of one ~5.8GB folder out of a 458GB archive showed
// its fetched-chunk counter running past the folder's own chunk count (2453
// of 1698, ~107%) and the restored output still short when stopped:
// triggerPrefetch (2026-09-23) was written when a DIDXReaderAt only ever
// served a whole-archive walk, so it kept prefetching up to chunkPrefetchWindow
// chunks past the one just read even after the BST fast path had narrowed
// the walk to a small span, spending bandwidth and the shared HTTP/2
// connection on chunks that walk would never read, and counting every one of
// them toward progress. Call this after a successful ResolveArchivePathBST,
// passing the resolved targetEnd. endOffset <= 0 or >= the archive size
// restores unbounded prefetch.
func (r *DIDXReaderAt) LimitPrefetchTo(endOffset int64) {
	limit := 0
	if endOffset > 0 && endOffset < int64(r.idx.total) {
		limit = r.chunkIndexAt(uint64(endOffset-1)) + 1
	}
	r.mu.Lock()
	r.prefetchOff = false
	r.prefetchLimit = limit
	r.prefetchAllowed = nil
	r.mu.Unlock()
}

// chunkIndexAt returns the index of the chunk whose [start,end) span contains pos.
func (r *DIDXReaderAt) chunkIndexAt(pos uint64) int {
	// offsets[i] is the cumulative END offset of chunk i (ascending), so the chunk
	// containing pos is the first one whose end offset is strictly greater than pos.
	return sort.Search(len(r.idx.offsets), func(i int) bool {
		return r.idx.offsets[i] > pos
	})
}

// ChunkCountInRange returns how many of the archive's indexed chunks cover
// any part of the byte range [start, end) — added 2026-10-01 for selective
// restore's progress reporting, which used to report progress against
// len(digests) (the WHOLE archive's chunk count) even when only a small
// selection within it was being restored, making a small selection's
// progress bar look stuck near zero while chunk-for-chunk it was actually
// nearly done. Uses the exact same chunkIndexAt lookup chunkAt itself uses,
// so this is precise, not an estimate.
func (r *DIDXReaderAt) ChunkCountInRange(start, end int64) int {
	if start < 0 {
		start = 0
	}
	total := int64(r.idx.total)
	if end > total {
		end = total
	}
	if end <= start {
		return 0
	}
	first := r.chunkIndexAt(uint64(start))
	last := r.chunkIndexAt(uint64(end - 1))
	count := last - first + 1
	if count < 1 {
		count = 1
	}
	return count
}

// chunkAt returns the decompressed bytes of chunk ci, from cache or by fetching
// it from the server (verifying size and SHA-256 against the index digest).
// On a cache miss it also kicks off background prefetch of the next several
// chunks, so a mostly-linear walk (the common case) turns most subsequent
// fetches into cache hits instead of a fresh network round-trip each time.
func (r *DIDXReaderAt) chunkAt(ci int) ([]byte, error) {
	if r.cancel != nil && r.cancel() {
		return nil, ErrReadCancelled
	}
	data, err := r.ensureChunk(ci)
	if err != nil {
		return nil, err
	}
	r.triggerPrefetch(ci)
	return data, nil
}

// ensureChunk returns chunk ci's bytes, from cache if present, otherwise by
// fetching it — coalescing concurrent requests for the SAME index (ReadAt's
// caller racing a background prefetch worker, or two overlapping prefetch
// triggers) into a single network fetch via the inflight map.
func (r *DIDXReaderAt) ensureChunk(ci int) ([]byte, error) {
	if data, ok := r.cachedChunk(ci); ok {
		return data, nil
	}

	r.inflightMu.Lock()
	// Look again: another fetch of ci may have finished between the miss above
	// and taking the lock. fetchOnce caches before its inflight entry goes, so
	// with ci not in flight the cache is now the whole truth. Without this the
	// chunk was fetched twice, about 1 run in 8 of TestDIDXReaderAtCachesChunks.
	if data, ok := r.cachedChunk(ci); ok {
		r.inflightMu.Unlock()
		return data, nil
	}
	if ch, ok := r.inflight[ci]; ok {
		r.inflightMu.Unlock()
		<-ch
		if data, ok := r.cachedChunk(ci); ok {
			return data, nil
		}
		// The in-flight attempt failed and isn't propagated to a second
		// waiter by design (keeps this simple) — retry once, synchronously.
		return r.fetchOnce(ci)
	}
	ch := make(chan struct{})
	r.inflight[ci] = ch
	r.inflightMu.Unlock()

	data, err := r.fetchOnce(ci)

	r.inflightMu.Lock()
	delete(r.inflight, ci)
	r.inflightMu.Unlock()
	close(ch)

	return data, err
}

// cachedChunk returns chunk ci from the decompressed cache or, when there is a
// blob cache and the chunk is in it, decoded from there (and put back in the
// decompressed cache). A blob that no longer decodes counts as not cached.
func (r *DIDXReaderAt) cachedChunk(ci int) ([]byte, bool) {
	if data, ok := r.cache.get(ci); ok {
		return data, true
	}
	if r.blobs == nil {
		return nil, false
	}
	blob, ok := r.blobs.get(ci)
	if !ok {
		return nil, false
	}
	data, err := r.pbs.decodeChunkBlob(blob, r.idx.digests[ci])
	if err != nil {
		return nil, false
	}
	r.cache.put(ci, data)
	return data, true
}

// fetchOnce does the actual network fetch, validation, cache population and
// progress bump for chunk ci. Callers arrange for it to run at most once per
// index at a time (see ensureChunk) — this does no coalescing of its own.
func (r *DIDXReaderAt) fetchOnce(ci int) ([]byte, error) {
	digest := r.idx.digests[ci]
	ctx := r.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	fetchStart := time.Now()
	fetchCtx, cancelFetch := context.WithTimeout(ctx, chunkFetchTimeout)
	var chunk, blob []byte
	var err error
	if r.blobs != nil {
		if blob, err = r.pbs.getChunkBlob(fetchCtx, digest); err == nil {
			chunk, err = r.pbs.decodeChunkBlob(blob, digest)
		}
	} else {
		chunk, err = r.pbs.GetChunkData(fetchCtx, digest)
	}
	cancelFetch()
	r.fetchNanos.Add(int64(time.Since(fetchStart)))
	if err != nil {
		return nil, fmt.Errorf("fetch chunk %s (index %d/%d): %w", digest, ci, len(r.idx.digests), err)
	}
	start, end := r.idx.chunkRange(ci)
	if uint64(len(chunk)) != end-start {
		return nil, fmt.Errorf("chunk %s (index %d): decompressed size %d != expected %d", digest, ci, len(chunk), end-start)
	}
	hashStart := time.Now()
	// PBS dynamic-index digests are the SHA-256 of the chunk plaintext, or the
	// id_key-salted digest for an encrypted snapshot (see PBSClient.ChunkDigest;
	// with a key loaded both are accepted, for snapshots taken without it).
	// A mismatch means a corrupted or tampered chunk, so fail rather than serve
	// wrong data.
	digestOK := r.pbs.ChunkMatchesDigest(chunk, digest)
	r.hashNanos.Add(int64(time.Since(hashStart)))
	if !digestOK {
		return nil, fmt.Errorf("chunk %s (index %d): content hash mismatch", digest, ci)
	}
	r.cache.put(ci, chunk)
	if r.blobs != nil {
		r.blobs.put(ci, blob)
	}

	r.mu.Lock()
	r.fetched++
	if r.seen == nil {
		r.seen = make([]bool, len(r.idx.digests))
	}
	if r.seen[ci] {
		r.refetched++
	}
	r.seen[ci] = true
	fetched := r.fetched
	r.mu.Unlock()
	if r.progress != nil {
		r.progress(fetched, len(r.idx.digests))
	}
	return chunk, nil
}

// triggerPrefetch schedules background fetches for the chunkPrefetchWindow
// chunks following ci that read-ahead is allowed to fetch, skipping any already
// cached or already in flight, bounded by prefetchSem so at most
// chunkPrefetchConcurrency run at once. A full semaphore just means this call
// schedules fewer than the full window: the next chunkAt along the walk tries
// again from its own position.
//
// With ranges (LimitPrefetchToRanges) the next allowed chunk may be far off:
// files picked from all over a backup, each in a chunk of its own. Those are
// read ahead too, or they would come one round trip at a time, but only as the
// reads prove to go from one to the next: a restore that leaves out the files
// that are already there needs few of them.
func (r *DIDXReaderAt) triggerPrefetch(ci int) {
	total := len(r.idx.digests)
	r.mu.Lock()
	off, limit, allowed, window, readers := r.prefetchOff || r.paused > 0, r.prefetchLimit, r.prefetchAllowed, r.prefetchWindow, r.readers
	follow := r.following
	done := follow && r.followed == ci
	r.mu.Unlock()
	if off || done {
		return
	}
	if follow {
		limit, allowed = 0, nil
	}
	if limit > 0 && limit < total {
		total = limit
	}
	if window <= 0 {
		window = chunkPrefetchWindow
	}
	// Never read further ahead than the cache holds beside the chunk just
	// read: the later prefetches would evict the earlier ones before they
	// are used, and those chunks would be fetched twice (a reader with a
	// 1-chunk cache fetched the next chunk again about 1 run in 50).
	if room := r.cache.cap - 1; r.cache.cap > 0 && window > room {
		window = room
	}
	// The same in bytes: the chunk just read and those ahead of it fit in
	// this reader's part of the cache.
	room := int64(math.MaxInt64)
	if r.cache.maxBytes > 0 {
		start, end := r.idx.chunkRange(ci)
		room = r.cache.maxBytes/int64(max(readers, 1)) - int64(end-start)
	}
	near := ci + window // up to here without the proof of earlier reads
	if follow {
		near = ci
	}
	proven := -1 // counted when first needed
	next := ci
	for n := 1; n <= window; n++ {
		if next = allowedAfter(allowed, next); next < 0 || next >= total {
			break
		}
		if next > near {
			if proven < 0 {
				proven = 2 * r.readBefore(allowed, ci, (window+1)/2)
			}
			if n > proven {
				break
			}
		}
		start, end := r.idx.chunkRange(next)
		if room -= int64(end - start); room < 0 {
			break
		}
		if _, ok := r.cache.get(next); ok {
			continue
		}
		r.inflightMu.Lock()
		_, already := r.inflight[next]
		r.inflightMu.Unlock()
		if already {
			continue
		}
		select {
		case r.prefetchSem <- struct{}{}:
		default:
			return // worker pool full — try again from a later chunkAt call
		}
		go func(idx int) {
			defer func() { <-r.prefetchSem }()
			if r.ctx != nil {
				select {
				case <-r.ctx.Done():
					return
				default:
				}
			}
			if r.cancel != nil && r.cancel() {
				return
			}
			_, _ = r.ensureChunk(idx) // best-effort; the real consumer surfaces any error when it gets here
		}(next)
	}
	if follow {
		r.mu.Lock()
		r.followed = ci
		r.mu.Unlock()
	}
}

// ReadAt implements io.ReaderAt over the reconstructed stream, fetching only the
// chunks that overlap [off, off+len(p)). It satisfies the io.ReaderAt contract:
// it fills p fully unless it reaches the end of the stream, in which case it
// returns the bytes read and io.EOF.
func (r *DIDXReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if r.cancel != nil && r.cancel() {
		return 0, ErrReadCancelled
	}
	if off < 0 {
		return 0, fmt.Errorf("didx readerat: negative offset %d", off)
	}
	total := int64(r.idx.total)
	if off >= total {
		return 0, io.EOF
	}
	n := 0
	for n < len(p) {
		pos := uint64(off) + uint64(n)
		if pos >= r.idx.total {
			break
		}
		ci := r.chunkIndexAt(pos)
		chunk, err := r.chunkAt(ci)
		if err != nil {
			return n, err
		}
		start, _ := r.idx.chunkRange(ci)
		n += copy(p[n:], chunk[pos-start:])
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// chunkCache is an LRU cache of chunks keyed by chunk index. It is bounded by a
// chunk count (cap, the usual kind, holding decompressed chunks) or by the
// bytes it holds (maxBytes, see newByteChunkCache, for the blob level of a
// disk image reader). Both bounds apply when both are set. The chunk just
// stored is always kept, even when it alone is over maxBytes.
type chunkCache struct {
	mu       sync.Mutex
	cap      int         // most chunks held, 0 = no count limit
	maxBytes int64       // most bytes held, 0 = no byte limit; in a group, its part
	bytes    int64       // bytes held now
	group    *cacheGroup // shares its byte limit with other caches, nil = none
	ll       *list.List
	items    map[int]*list.Element
}

type chunkCacheEntry struct {
	idx  int
	data []byte
}

func newChunkCache(capacity int) *chunkCache {
	return &chunkCache{
		cap:   capacity,
		ll:    list.New(),
		items: make(map[int]*list.Element, capacity),
	}
}

// newByteChunkCache is a cache that holds up to maxBytes of chunk data however
// many chunks that is. It fills as chunks are read, so a small read never
// uses the whole allowance.
func newByteChunkCache(maxBytes int64) *chunkCache {
	return &chunkCache{
		maxBytes: maxBytes,
		ll:       list.New(),
		items:    make(map[int]*list.Element),
	}
}

// ChunkCacheBytes is how much decompressed chunk data one restore keeps, both
// streams of a split archive together, and any other reader of a dynamic
// index. A chunk is 1 to 4 MiB on average and 16 MiB at most. Counted in chunks
// (64 for each stream) a restore kept about 340 MB, most of it the metadata of
// files long restored (issue #180).
const ChunkCacheBytes = 128 << 20

// metaCacheBytes is the part of ChunkCacheBytes that is the metadata stream's
// when the payload stream needs the rest: a 4 MiB chunk of it describes tens of
// thousands of files, so little of it is needed ahead.
const metaCacheBytes = ChunkCacheBytes / 4

// ShareChunkCache puts the two readers of a split archive, its metadata and its
// payload, under one limit of ChunkCacheBytes. Each is sure of its own part,
// so a large file's content does not push out the metadata the walk is at, and
// may use what the other leaves free: finding the selected files, before any
// content is read, jumps about the metadata. Call it before the first read.
func ShareChunkCache(meta, payload *DIDXReaderAt) {
	g := &cacheGroup{max: ChunkCacheBytes}
	meta.cache = g.newCache(metaCacheBytes)
	payload.cache = g.newCache(ChunkCacheBytes - metaCacheBytes)
}

// cacheGroup is a byte limit several caches share.
type cacheGroup struct {
	mu      sync.Mutex // held while making room, taken before a member's
	max     int64
	members []*chunkCache
}

// newCache adds a cache to the group that is sure of part bytes. The parts add
// up to the limit.
func (g *cacheGroup) newCache(part int64) *chunkCache {
	c := newByteChunkCache(part)
	c.group = g
	g.members = append(g.members, c)
	return c
}

// makeRoom evicts until the members are within the limit together: each time
// the oldest chunk of the one furthest over its own part.
func (g *cacheGroup) makeRoom() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for {
		var total, most int64
		var from *chunkCache
		for _, c := range g.members {
			c.mu.Lock()
			total += c.bytes
			if over := c.bytes - c.maxBytes; over > most && c.ll.Len() > 1 {
				most, from = over, c
			}
			c.mu.Unlock()
		}
		if total <= g.max || from == nil {
			return
		}
		from.mu.Lock()
		from.evictOldest()
		from.mu.Unlock()
	}
}

// ImageBrowseCacheBytes is how much compressed chunk data a disk image
// browsing session keeps beside its decompressed chunks (see SetBlobCacheBytes).
// Reading a file system's metadata jumps between the same few hundred chunks.
// Decompressed they are 4 MiB each, far more than fits in memory (listing a
// 285 MB image touched 217 chunks, 868 MiB decompressed), but as stored they
// are a fifth of that, so 192 MiB of them holds the lot. 32-bit builds (an
// address space of 2 GiB on Windows) keep a quarter of it.
func ImageBrowseCacheBytes() int64 {
	if bits.UintSize == 32 {
		return 48 << 20
	}
	return 192 << 20
}

// SetBlobCacheBytes adds a second cache level that holds up to n bytes of
// chunks as they came from the server (compressed, and encrypted when the
// snapshot is). The usual cache keeps a few chunks decompressed; a chunk that
// leaves it is decoded again from here, which takes milliseconds, instead of
// being fetched again, which takes a round trip and the chunk's bytes over the
// link (and a read from S3 on an S3 datastore). n <= 0 adds nothing. Call it
// right after construction, before the first read.
func (r *DIDXReaderAt) SetBlobCacheBytes(n int64) {
	if n <= 0 {
		return
	}
	r.blobs = newByteChunkCache(n)
}

// DropCache frees the chunks the reader holds and stops its read-ahead, for
// a reader whose walk is over (a restore once every file is written: the
// passes after it took an hour on 2 million files, with the chunks kept for
// nothing). Reads still work afterwards; they fetch what they need again.
func (r *DIDXReaderAt) DropCache() {
	r.SetPrefetchEnabled(false)
	r.cache.clear()
	if r.blobs != nil {
		r.blobs.clear()
	}
}

func (c *chunkCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ll.Init()
	clear(c.items)
	c.bytes = 0
}

func (c *chunkCache) get(idx int) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[idx]; ok {
		c.ll.MoveToFront(el)
		return el.Value.(*chunkCacheEntry).data, true
	}
	return nil, false
}

// has reports whether chunk idx is held, without counting as a use of it.
func (c *chunkCache) has(idx int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.items[idx]
	return ok
}

func (c *chunkCache) put(idx int, data []byte) {
	c.store(idx, data)
	if c.group != nil {
		c.group.makeRoom()
	}
}

func (c *chunkCache) store(idx int, data []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[idx]; ok {
		c.ll.MoveToFront(el)
		e := el.Value.(*chunkCacheEntry)
		c.bytes += int64(len(data)) - int64(len(e.data))
		e.data = data
	} else {
		el := c.ll.PushFront(&chunkCacheEntry{idx: idx, data: data})
		c.items[idx] = el
		c.bytes += int64(len(data))
	}
	for c.ll.Len() > 1 && ((c.cap > 0 && c.ll.Len() > c.cap) || (c.maxBytes > 0 && c.group == nil && c.bytes > c.maxBytes)) {
		c.evictOldest()
	}
}

// evictOldest drops the least recently used chunk. c.mu is held.
func (c *chunkCache) evictOldest() {
	oldest := c.ll.Back()
	if oldest == nil {
		return
	}
	e := oldest.Value.(*chunkCacheEntry)
	c.ll.Remove(oldest)
	delete(c.items, e.idx)
	c.bytes -= int64(len(e.data))
}
