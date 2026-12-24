package pbscommon

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// The stream store: where a backup keeps the content of alternate data
// streams that do not fit the details file (a stream over MaxStreamBytes, or
// more than MaxStreamBytesTotal in one archive), with no size limit. It is an
// ordinary dynamic index of the snapshot, "<archive>.pstr1.didx", holding the
// streams' bytes one after the other; each StreamEntry in the details file
// says where its content is (Ref, Off, Size). The content is cut into chunks
// like any archive, so it is compressed, deduplicated against earlier
// snapshots and encrypted with the snapshot's key like the rest. The official
// client lists it and restores the folder archive as before, ignoring it (tested
// with proxmox-backup-client 4.2: a restore of backup.pxar is unchanged).

// StreamStoreSuffix ends the name of every stream store.
const StreamStoreSuffix = ".pstr1.didx"

// SpillStoreName is the store a backup puts small streams in when the details
// file would pass PBS's blob limit and the details store (FileMetaStoreName)
// could not be written: the fallback of UploadFileMeta.
const SpillStoreName = "meta-spill" + StreamStoreSuffix

// StreamStoreName is the store of the archive named base (without
// ".pxar.didx").
func StreamStoreName(base string) string { return base + StreamStoreSuffix }

// PendingStream is a large stream a backup has noted and will store: the
// entry to complete, and the path to read the stream from ("file:name").
type PendingStream struct {
	Entry *StreamEntry
	Path  string

	// data is the content the walk read already (early set), until the
	// collector moves it to its temporary file: held, at off, n bytes. A
	// stream that is held is stored from there, without opening the file
	// again; one that is not is read from Path.
	data  []byte
	early bool
	held  *spillFile
	off   int64
	n     int64
}

const (
	streamStoreWorkers = 4
	streamChunkAvg     = 4 << 20
)

type ssChunk struct {
	offset, size uint64
	digest       [32]byte
	ok           bool
}

type ssJob struct {
	c    *ssChunk
	data []byte
}

// StreamStoreWriter writes one stream store.
type StreamStoreWriter struct {
	client *PBSClient
	name   string
	wrid   uint64

	chunker Chunker
	cur     []byte
	buf     []byte // AddReader's read buffer
	pos     uint64
	chunks  []*ssChunk

	known sync.Map
	jobs  chan ssJob
	wg    sync.WaitGroup
	errMu sync.Mutex
	err   error
	done  atomic.Bool

	// New and Reused count the chunks sent and the chunks PBS already had.
	New, Reused atomic.Int64
}

// NewStreamStoreWriter opens a new store called name on the session client is
// writing a snapshot to.
func NewStreamStoreWriter(client *PBSClient, name string) (*StreamStoreWriter, error) {
	w := &StreamStoreWriter{client: client, name: name}
	if prev, err := client.DownloadPreviousToBytes(name); err == nil {
		for _, d := range ParsePreviousDIDXChunkDigests(prev) {
			w.known.Store(d, true)
		}
	}
	id, err := client.CreateDynamicIndex(name)
	if err != nil {
		return nil, err
	}
	w.wrid = id
	w.chunker.New(streamChunkAvg)
	w.cur = make([]byte, 0, streamChunkAvg)
	w.jobs = make(chan ssJob, streamStoreWorkers*2)
	w.wg.Add(streamStoreWorkers)
	for i := 0; i < streamStoreWorkers; i++ {
		go w.worker()
	}
	return w, nil
}

func (w *StreamStoreWriter) fail(err error) {
	w.errMu.Lock()
	if w.err == nil {
		w.err = err
	}
	w.errMu.Unlock()
}

func (w *StreamStoreWriter) failure() error {
	w.errMu.Lock()
	defer w.errMu.Unlock()
	return w.err
}

func (w *StreamStoreWriter) worker() {
	defer w.wg.Done()
	for job := range w.jobs {
		if w.failure() != nil {
			continue
		}
		job.c.digest = w.client.ChunkDigest(job.data)
		hexd := hex.EncodeToString(job.c.digest[:])
		if _, known := w.known.LoadOrStore(hexd, true); known {
			w.Reused.Add(1)
			job.c.ok = true
			continue
		}
		var err error
		for attempt := 1; attempt <= 5; attempt++ {
			if err = w.client.UploadDynamicCompressedChunk(w.wrid, hexd, job.data); err == nil {
				break
			}
			time.Sleep(time.Duration(attempt) * time.Second)
		}
		if err != nil {
			w.known.Delete(hexd)
			w.fail(fmt.Errorf("upload of a stream chunk: %w", err))
			continue
		}
		w.New.Add(1)
		job.c.ok = true
	}
}

func (w *StreamStoreWriter) queue() {
	c := &ssChunk{offset: w.pos, size: uint64(len(w.cur))}
	w.chunks = append(w.chunks, c)
	w.pos += c.size
	w.jobs <- ssJob{c: c, data: w.cur}
	w.cur = make([]byte, 0, streamChunkAvg)
}

func (w *StreamStoreWriter) write(b []byte) error {
	for {
		if err := w.failure(); err != nil {
			return err
		}
		p := w.chunker.Scan(b)
		if p == 0 {
			w.cur = append(w.cur, b...)
			return nil
		}
		w.cur = append(w.cur, b[:p]...)
		w.queue()
		b = b[p:]
	}
}

// AddReader appends everything r gives to the store and returns where it
// starts and how long it is. With aligned the stream starts a new chunk, so
// the same content makes the same chunks wherever it sits in a store (and is
// found again by the next snapshot); small streams are packed together
// without it.
func (w *StreamStoreWriter) AddReader(r io.Reader, aligned bool) (off, n int64, err error) {
	if aligned && len(w.cur) > 0 {
		w.queue()
	}
	if aligned {
		w.chunker.Reset()
	}
	off = int64(w.pos) + int64(len(w.cur))
	// One buffer for every call: a store of many small streams made a new
	// 1 MiB buffer for each of them.
	if w.buf == nil {
		w.buf = make([]byte, 1<<20)
	}
	buf := w.buf
	for {
		k, rerr := r.Read(buf)
		if k > 0 {
			if err := w.write(buf[:k]); err != nil {
				return off, n, err
			}
			n += int64(k)
		}
		if rerr == io.EOF {
			return off, n, nil
		}
		if rerr != nil {
			return off, n, rerr
		}
	}
}

// Close sends what is left and closes the index. It always closes the index
// as far as it was written (PBS finishes nothing with an index left open):
// stored is how many bytes at the start of the store are intact, and err says
// why it is less than was added, if it is.
func (w *StreamStoreWriter) Close() (stored int64, err error) {
	if w.done.Swap(true) {
		return 0, errors.New("stream store already closed")
	}
	if len(w.cur) > 0 {
		w.queue()
	}
	close(w.jobs)
	w.wg.Wait()
	err = w.failure()
	// The intact part: the chunks up to the first that did not get there.
	var good []*ssChunk
	for _, c := range w.chunks {
		if !c.ok {
			break
		}
		good = append(good, c)
	}
	h := sha256.New()
	var total uint64
	digests := make([]string, 0, len(good))
	offsets := make([]uint64, 0, len(good))
	for _, c := range good {
		var end [8]byte
		binary.LittleEndian.PutUint64(end[:], c.offset+c.size)
		h.Write(end[:])
		h.Write(c.digest[:])
		digests = append(digests, hex.EncodeToString(c.digest[:]))
		offsets = append(offsets, c.offset)
		total = c.offset + c.size
	}
	for k := 0; k < len(digests); k += 128 {
		k2 := min(k+128, len(digests))
		var aerr error
		for attempt := 1; attempt <= 5; attempt++ {
			if aerr = w.client.AssignDynamicChunks(w.wrid, digests[k:k2], offsets[k:k2]); aerr == nil {
				break
			}
			time.Sleep(time.Duration(attempt) * time.Second)
		}
		if aerr != nil {
			return 0, errors.Join(err, fmt.Errorf("assigning stream store chunks: %w", aerr))
		}
	}
	var cerr error
	for attempt := 1; attempt <= 5; attempt++ {
		if cerr = w.client.CloseDynamicIndex(w.wrid, hex.EncodeToString(h.Sum(nil)), total, uint64(len(good))); cerr == nil {
			break
		}
		time.Sleep(time.Duration(attempt) * time.Second)
	}
	if cerr != nil {
		return 0, errors.Join(err, fmt.Errorf("closing the stream store: %w", cerr))
	}
	return int64(total), err
}

// StreamStoreResult is what StoreStreams did.
type StreamStoreResult struct {
	Streams int   // streams stored
	Bytes   int64 // their bytes
	Failed  int   // streams that could not be stored (marked Skipped)
	New     int64 // chunks sent
	Reused  int64 // chunks PBS already had
}

var (
	errNotHeld   = errors.New("the stream was not read during the walk")
	errHeldShort = errors.New("the copy of the stream read during the walk is incomplete")
)

// StoreStreams reads each pending stream and writes it into a new store
// called name, completing its entry (Ref, Off, Size). A stream that cannot be
// read or stored is marked Skipped with the reason, so the snapshot says
// plainly what it does not hold. It does nothing when pending is empty. Call
// it while the files can still be read (inside the volume snapshot).
func StoreStreams(client *PBSClient, name string, pending []PendingStream) (StreamStoreResult, error) {
	var res StreamStoreResult
	if len(pending) == 0 {
		return res, nil
	}
	w, err := NewStreamStoreWriter(client, name)
	if err != nil {
		for _, p := range pending {
			p.Entry.pending, p.Entry.Skipped = false, "stream store could not be created: "+err.Error()
			res.Failed++
		}
		return res, err
	}
	for _, p := range pending {
		e := p.Entry
		// A large stream starts its own chunk, so unchanged content is found
		// again by the next snapshot whatever came before it; the many small
		// ones that passed the details file's budget are packed together.
		aligned := e.Size >= 256<<10
		var off, n int64
		rerr := errNotHeld
		if p.held != nil && p.held.f != nil {
			// Read during the walk: from the collector's temporary file. Should
			// that fail, the stream is read from the file below; what was added
			// of it stays in the store unused.
			off, n, rerr = w.AddReader(io.NewSectionReader(p.held.f, p.off, p.n), aligned)
			if rerr == nil && n != p.n {
				rerr = errHeldShort
			}
		}
		if rerr != nil {
			f, oerr := openStreamSource(p.Path)
			if oerr != nil {
				e.pending, e.Skipped = false, oerr.Error()
				res.Failed++
				continue
			}
			off, n, rerr = w.AddReader(f, aligned)
			_ = f.Close()
		}
		if rerr != nil {
			e.pending, e.Skipped = false, rerr.Error()
			res.Failed++
			continue
		}
		e.pending, e.Ref, e.Off, e.Size = false, name, off, n
		e.Data = nil
		res.Streams++
		res.Bytes += n
	}
	stored, cerr := w.Close()
	res.New, res.Reused = w.New.Load(), w.Reused.Load()
	if cerr != nil || uint64(stored) < w.pos {
		// Streams that reach past the intact part are not in the store.
		for _, p := range pending {
			e := p.Entry
			if e.Ref == name && e.Off+e.Size > stored {
				e.Ref, e.Off = "", 0
				e.Skipped = "the stream store could not be written to the end"
				res.Streams--
				res.Bytes -= e.Size
				res.Failed++
			}
		}
	}
	return res, cerr
}

// spillable reports whether s is a stream kept inside the details that
// SpillStreams moves.
func spillable(s *StreamEntry) bool {
	return s.Skipped == "" && s.Ref == "" && len(s.Data) > 0
}

// SpillStreams moves the content of the small streams kept inside the
// details file into the spill store, for when the details file would
// otherwise be too large for one PBS blob. It returns how many it moved.
// Entries a backup's collector keeps on disk (addCollected) are read for
// their streams, and written to a new temporary file with the streams moved;
// when that file cannot be written their streams stay inside.
func SpillStreams(client *PBSClient, m *CombinedBackupFileMeta) (int, error) {
	if m == nil {
		return 0, nil
	}
	names := make([]string, 0, len(m.Archives))
	for name, a := range m.Archives {
		if a != nil {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	var w *StreamStoreWriter
	var werr error
	// add writes data to the spill store, made at the first stream; ok is
	// false once a write failed (the streams from there on stay inside).
	add := func(data []byte) (off int64, ok bool) {
		if werr != nil {
			return 0, false
		}
		if w == nil {
			if w, werr = NewStreamStoreWriter(client, SpillStoreName); werr != nil {
				w = nil
				return 0, false
			}
		}
		if off, _, werr = w.AddReader(bytesReader(data), false); werr != nil {
			return 0, false
		}
		return off, true
	}
	type moved struct {
		s   *StreamEntry
		off int64
		n   int64
	}
	var mv []moved
	for _, name := range names {
		a := m.Archives[name]
		for i := range a.Entries {
			for j := range a.Entries[i].Streams {
				s := &a.Entries[i].Streams[j]
				if !spillable(s) {
					continue
				}
				off, ok := add(s.Data)
				if !ok {
					break
				}
				mv = append(mv, moved{s, off, int64(len(s.Data))})
			}
		}
	}
	// The streams of the entries on disk, in the order they are there: where
	// each went in the store, for the rewrite below.
	diskMoves := map[string][]moved{}
	errStop := errors.New("stop")
	for _, name := range names {
		a := m.Archives[name]
		if a.store == nil || werr != nil {
			continue
		}
		var list []moved
		_ = a.store.eachRaw(func(raw []byte) error {
			if !bytes.Contains(raw, []byte(`"t":[`)) {
				return nil
			}
			var e FileMetaEntry
			if err := json.Unmarshal(raw, &e); err != nil {
				return err
			}
			for j := range e.Streams {
				if !spillable(&e.Streams[j]) {
					continue
				}
				off, ok := add(e.Streams[j].Data)
				if !ok {
					return errStop
				}
				list = append(list, moved{nil, off, int64(len(e.Streams[j].Data))})
			}
			return nil
		})
		if len(list) > 0 {
			diskMoves[name] = list
		}
	}
	if w == nil {
		return 0, werr
	}
	stored, cerr := w.Close()
	n := 0
	for _, x := range mv {
		if x.off+x.n <= stored {
			x.s.Ref, x.s.Off, x.s.Data = SpillStoreName, x.off, nil
			n++
		}
	}
	for _, name := range names {
		list := diskMoves[name]
		if len(list) == 0 {
			continue
		}
		a := m.Archives[name]
		k, done := 0, 0
		ns, err := a.store.rewrite(func(raw []byte) ([]byte, error) {
			if k >= len(list) || !bytes.Contains(raw, []byte(`"t":[`)) {
				return raw, nil
			}
			var e FileMetaEntry
			if err := json.Unmarshal(raw, &e); err != nil {
				return nil, err
			}
			changed := false
			for j := range e.Streams {
				s := &e.Streams[j]
				if !spillable(s) || k >= len(list) {
					continue
				}
				x := list[k]
				k++
				if x.off+x.n <= stored {
					s.Ref, s.Off, s.Data = SpillStoreName, x.off, nil
					done++
					changed = true
				}
			}
			if !changed {
				return raw, nil
			}
			return json.Marshal(&e)
		})
		if err != nil {
			continue // the streams stay inside the entries on disk
		}
		_ = a.store.close()
		a.store = ns
		n += done
	}
	return n, errors.Join(werr, cerr)
}

type sliceReader struct {
	b []byte
}

func (r *sliceReader) Read(p []byte) (int, error) {
	if len(r.b) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.b)
	r.b = r.b[n:]
	return n, nil
}

func bytesReader(b []byte) io.Reader { return &sliceReader{b} }

// streamStores gives restores access to the stream stores of the snapshot a
// reader session is open on, each opened once.
type streamStores struct {
	pbs *PBSClient
	mu  sync.Mutex
	m   map[string]*DIDXReaderAt
}

func (s *streamStores) open(name string) (io.ReaderAt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, ok := s.m[name]; ok {
		return r, nil
	}
	ra, _, err := s.pbs.NewDIDXReaderAt(name, 16, nil)
	if err != nil {
		return nil, fmt.Errorf("stream store %s: %w", name, err)
	}
	if s.m == nil {
		s.m = map[string]*DIDXReaderAt{}
	}
	s.m[name] = ra
	return ra, nil
}

// AttachStreamStores sets OpenStore on every archive of meta that has a
// stream held in a store, reading through pbs (a reader session on the
// snapshot, which must stay open while the restore runs).
func AttachStreamStores(pbs *PBSClient, meta *CombinedBackupFileMeta) {
	var st *streamStores
	for _, a := range meta.Archives {
		if a == nil {
			continue
		}
		used := false
		_ = a.EachEntry(func(e *FileMetaEntry) bool {
			for _, s := range e.Streams {
				if s.Ref != "" {
					used = true
				}
			}
			return !used
		})
		if !used {
			continue
		}
		if st == nil {
			st = &streamStores{pbs: pbs}
		}
		a.OpenStore = st.open
	}
}
