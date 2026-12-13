package pbscommon

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/maphash"
	"io"
	"sort"
	"sync"
)

// The details of a large restore kept on disk.
//
// Decoded, the details take about 300 bytes a file (issue #180: 302 MB for a
// million files of a Windows volume), and a restore kept them from before the
// first file was written until the last detail was put back. Past
// FileMetaSpillAt entries the decoder writes an archive's entries to a
// temporary file (spill_file.go) instead, each as the JSON it came as, and keeps
// only an index: for each entry the hash of its path and where it is in the
// file, 16 bytes. Everything a restore looks details up by goes by path
// (FileMetaList, the lookups the reader gets, the folders' times), through
// EachEntry or the index; nothing needs them all in memory at once.
//
// The details are not in the order the archive is: each system's collector
// records them as its walk meets them, and an older backup's order is
// whatever it was. So they are found by path, through the index, rather than
// read side by side with the archive.

// FileMetaSpillAt is how many entries of one archive the decoder keeps in
// memory before it moves them to disk. Tests set it lower.
var FileMetaSpillAt = 100000

// entryRef is where one entry is: the hash of its path, and its position (in
// the file for an entryStore, in Entries for an in-memory index).
type entryRef struct {
	h   uint64
	off int64
}

// entryIndex finds entries by path: refs sorted by hash, then by position, so
// that of two entries with the same path the later one is found (as a map
// filled in order keeps the last).
type entryIndex struct {
	seed maphash.Seed
	refs []entryRef
	// testHash, when set, replaces the hash (tests make paths share one).
	testHash func(string) uint64
}

func newEntryIndex(n int) *entryIndex {
	return &entryIndex{seed: maphash.MakeSeed(), refs: make([]entryRef, 0, n)}
}

func (x *entryIndex) hash(path string) uint64 {
	if x.testHash != nil {
		return x.testHash(path)
	}
	return maphash.String(x.seed, path)
}

func (x *entryIndex) add(path string, off int64) {
	x.refs = append(x.refs, entryRef{h: x.hash(path), off: off})
}

func (x *entryIndex) sort() {
	sort.Slice(x.refs, func(i, j int) bool {
		a, b := x.refs[i], x.refs[j]
		return a.h < b.h || a.h == b.h && a.off < b.off
	})
}

// candidates calls fn with the positions of the entries whose path has the
// hash of path, the last first, until fn returns true.
func (x *entryIndex) candidates(path string, fn func(off int64) bool) {
	h := x.hash(path)
	i := sort.Search(len(x.refs), func(i int) bool { return x.refs[i].h > h })
	for i--; i >= 0 && x.refs[i].h == h; i-- {
		if fn(x.refs[i].off) {
			return
		}
	}
}

// entryStore is an archive's entries in a temporary file: each its length and
// JSON, one after the other in the order decoded.
type entryStore struct {
	file *spillFile
	n    int
	idx  *entryIndex
	err  error

	mu  sync.Mutex // buf, for readAt
	buf []byte
}

func newEntryStore(hint int) (*entryStore, error) {
	f, err := newSpillFile()
	if err != nil {
		return nil, err
	}
	return &entryStore{file: f, idx: newEntryIndex(hint)}, nil
}

func (s *entryStore) add(e *FileMetaEntry) error {
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return s.addRaw(e.Path, b)
}

// addRaw adds the entry of path whose JSON is b.
func (s *entryStore) addRaw(path string, b []byte) error {
	rec := binary.AppendUvarint(make([]byte, 0, len(b)+binary.MaxVarintLen64), uint64(len(b)))
	off, err := s.file.write(append(rec, b...))
	if err != nil {
		return err
	}
	if s.idx != nil {
		s.idx.add(path, off)
	}
	s.n++
	return nil
}

// rewrite makes a new store of s's entries in order, each as fn returns its
// JSON (fn may return raw itself), and leaves s as it was. A store with an
// index is not rewritten: only a backup's collector's are (SpillStreams).
func (s *entryStore) rewrite(fn func(raw []byte) ([]byte, error)) (*entryStore, error) {
	if s.idx != nil {
		return nil, errors.New("file details kept on disk: an indexed store is not rewritten")
	}
	f, err := newSpillFile()
	if err != nil {
		return nil, err
	}
	ns := &entryStore{file: f}
	err = s.eachRaw(func(raw []byte) error {
		b, err := fn(raw)
		if err != nil {
			return err
		}
		return ns.addRaw("", b)
	})
	if err == nil {
		err = ns.done()
	}
	if err != nil {
		_ = ns.close()
		return nil, err
	}
	return ns, nil
}

// done makes the store readable once every entry is in.
func (s *entryStore) done() error {
	if s.idx != nil {
		s.idx.sort()
	}
	return s.file.flush()
}

// eachRaw calls fn with each entry's JSON, as it was written, in order. The
// slice is only valid during the call.
func (s *entryStore) eachRaw(fn func(raw []byte) error) error {
	return s.eachRawAt(func(_ int64, raw []byte) error { return fn(raw) })
}

// eachRawAt is eachRaw, with where each entry starts in the file.
func (s *entryStore) eachRawAt(fn func(off int64, raw []byte) error) error {
	r := bufio.NewReaderSize(s.file.section(), 256<<10)
	var body []byte
	var off int64
	for i := 0; i < s.n; i++ {
		n, err := binary.ReadUvarint(r)
		if err != nil {
			return fmt.Errorf("file details kept on disk, entry %d: %w", i+1, err)
		}
		if uint64(cap(body)) < n {
			body = make([]byte, n)
		}
		body = body[:n]
		if _, err := io.ReadFull(r, body); err != nil {
			return fmt.Errorf("file details kept on disk, entry %d: %w", i+1, err)
		}
		if err := fn(off, body); err != nil {
			return err
		}
		off += int64(uvarintLen(n)) + int64(n)
	}
	return nil
}

// uvarintLen is how many bytes binary.AppendUvarint writes for x.
func uvarintLen(x uint64) int {
	n := 1
	for ; x >= 0x80; x >>= 7 {
		n++
	}
	return n
}

// buildIndex makes the index of a store written without one (a backup's
// collector's), from the file.
func (s *entryStore) buildIndex() (*entryIndex, error) {
	idx := newEntryIndex(s.n)
	err := s.eachRawAt(func(off int64, raw []byte) error {
		var p struct {
			Path string `json:"p"`
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			return fmt.Errorf("file details kept on disk: %w", err)
		}
		idx.add(p.Path, off)
		return nil
	})
	idx.sort()
	return idx, err
}

// readAt decodes the entry that starts at off.
func (s *entryStore) readAt(off int64, e *FileMetaEntry) error {
	_, _, err := s.readEntry(off, nil, e)
	return err
}

// readEntry decodes the entry that starts at off into e, and returns where
// the next one starts. With want set (the JSON an entry of the path wanted
// starts with, entryPrefix) an entry that does not start so is not decoded,
// and ok is false.
func (s *entryStore) readEntry(off int64, want []byte, e *FileMetaEntry) (end int64, ok bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if off < 0 || off >= s.file.size {
		return 0, false, errBadRecord
	}
	if cap(s.buf) < 1024 {
		s.buf = make([]byte, 1024)
	}
	head := s.buf[:min(int64(cap(s.buf)), s.file.size-off)]
	if _, err := s.file.f.ReadAt(head, off); err != nil && err != io.EOF {
		return 0, false, err
	}
	n, k := binary.Uvarint(head)
	if k <= 0 || off+int64(k)+int64(n) > s.file.size {
		return 0, false, errBadRecord
	}
	end = off + int64(k) + int64(n)
	if want != nil {
		avail := head[k:min(int64(len(head)), int64(k)+int64(n))]
		if n < uint64(len(want)) || len(avail) >= len(want) && !bytes.HasPrefix(avail, want) {
			return end, false, nil // not decoded, nor read whole
		}
	}
	if int64(len(head)) < int64(k)+int64(n) {
		s.buf = make([]byte, int64(k)+int64(n))
		head = s.buf
		if _, err := s.file.f.ReadAt(head, off); err != nil && err != io.EOF {
			return 0, false, err
		}
	}
	body := head[k : int64(k)+int64(n)]
	if want != nil && !bytes.HasPrefix(body, want) {
		return end, false, nil
	}
	*e = FileMetaEntry{}
	return end, true, json.Unmarshal(body, e)
}

// entryPrefix is how the JSON of path's entry starts ({"p":"path", and the
// comma or brace after it): its path is the first field, and an entry that
// starts so is that path's.
func entryPrefix(path string) []byte {
	q, err := json.Marshal(path)
	if err != nil {
		return nil
	}
	return append(append([]byte(`{"p":`), q...), ',')
}

// each decodes the entries in order.
func (s *entryStore) each(fn func(e *FileMetaEntry) bool) error {
	errStop := errors.New("stop")
	i := 0
	err := s.eachRaw(func(body []byte) error {
		i++
		var e FileMetaEntry
		if err := json.Unmarshal(body, &e); err != nil {
			return fmt.Errorf("file details kept on disk, entry %d: %w", i, err)
		}
		if !fn(&e) {
			return errStop
		}
		return nil
	})
	if errors.Is(err, errStop) {
		return nil
	}
	return err
}

func (s *entryStore) close() error {
	if s == nil {
		return nil
	}
	return s.file.close()
}

// EntriesOnDisk reports whether m's entries are kept in a temporary file
// rather than in Entries.
func (m *BackupFileMeta) EntriesOnDisk() bool { return m != nil && m.store != nil }

// EntryCount is the number of m's entries, in memory and on disk.
func (m *BackupFileMeta) EntryCount() int {
	switch {
	case m == nil:
		return 0
	case m.store != nil:
		return m.store.n + len(m.Entries)
	}
	return len(m.Entries)
}

// EachEntry calls fn with each of m's entries in order, those on disk first,
// until fn returns false. An entry kept on disk is decoded for the call: fn
// may keep it (it is its own copy) but changing it changes nothing in m.
func (m *BackupFileMeta) EachEntry(fn func(e *FileMetaEntry) bool) error {
	if m == nil {
		return nil
	}
	if m.store != nil {
		more := true
		if err := m.store.each(func(e *FileMetaEntry) bool {
			more = fn(e)
			return more
		}); err != nil || !more {
			return err
		}
	}
	for i := range m.Entries {
		if !fn(&m.Entries[i]) {
			break
		}
	}
	return nil
}

// The details a backup collects, kept on disk.
//
// A backup's collector records one entry for every file and folder, about
// 300 bytes each in memory, and kept them all until the details were stored
// at the end: 600 MB for 2 million files and about 4 GB for the 12.9 million
// of issue #180, on top of what the backup itself needs. Past
// CollectorSpillAt entries in memory the collector moves them to a temporary
// file (spill_file.go), as the JSON they are stored as, and the details are
// written from there (WriteFileMetaJSON). Entries the backup still completes
// after the walk (a large stream it stores at the end, StoreStreams) stay in
// memory; they are written after those on disk. A reader finds the entries by
// path, so their order does not matter.

// CollectorSpillAt is how many entries a backup's collector keeps in memory
// before it moves them to disk. Tests set it lower.
var CollectorSpillAt = 50000

// addCollected appends e to m, the details a backup's collector is making.
// Past CollectorSpillAt entries in memory it moves them to m's temporary
// file, all but those held says the backup still completes. When no temporary
// file can be made the entries stay in memory, as before. When writing to it
// fails (the temporary folder is full, say) the file keeps the moves that
// were written whole, the entries of the failed one stay in memory with all
// later ones, and the error is returned and kept for SpillNote: no entry is
// left out.
func (m *BackupFileMeta) addCollected(e FileMetaEntry, held func(*FileMetaEntry) bool) error {
	m.Entries = append(m.Entries, e)
	// The first m.held entries were held at an earlier move and stay.
	if len(m.Entries)-m.held <= CollectorSpillAt || m.spillOff {
		return nil
	}
	if m.store == nil {
		f, err := newSpillFile()
		if err != nil {
			m.spillOff = true
			return nil
		}
		m.store = &entryStore{file: f} // no index: a backup does not look entries up
	}
	// Each move is written and flushed whole before its entries leave
	// memory, so that a failed write loses none of them.
	goodOff, goodN := m.store.file.size, m.store.n
	var werr error
	for i := m.held; i < len(m.Entries) && werr == nil; i++ {
		if held == nil || !held(&m.Entries[i]) {
			werr = m.store.add(&m.Entries[i])
		}
	}
	if werr == nil {
		werr = m.store.file.flush()
	}
	if werr != nil {
		m.spillFailed(goodOff, goodN, werr)
		return m.spillErr
	}
	kept := m.Entries[:m.held]
	for i := m.held; i < len(m.Entries); i++ {
		if held != nil && held(&m.Entries[i]) {
			kept = append(kept, m.Entries[i])
		}
	}
	// What moved to disk is no longer referred to from the array, so it can
	// be freed; the array is used again for the next entries.
	clear(m.Entries[len(kept):])
	m.Entries = kept
	m.held = len(kept)
	return nil
}

// spillFailed undoes a move to disk that could not be written: the file goes
// back to the goodN entries (goodOff bytes) of the moves before, which were
// flushed whole, or is closed when there were none, and no more entries are
// moved to it.
func (m *BackupFileMeta) spillFailed(goodOff int64, goodN int, err error) {
	m.spillOff, m.spillErr = true, err
	s := m.store
	if goodN == 0 {
		_ = s.close()
		m.store = nil
		return
	}
	s.n = goodN
	s.file.size = goodOff
	// The writer keeps its error and what it had not written; nothing more
	// is written, but done flushes it.
	s.file.w.Reset(io.NewOffsetWriter(s.file.f, goodOff))
	_ = s.file.f.Truncate(goodOff) // what follows goodOff is never read in any case
}

// SpillNote is the warning for the backup's log when m's entries could not
// all be moved to the temporary file ("" when they could): they were kept in
// memory instead, none left out.
func (m *BackupFileMeta) SpillNote() string {
	if m == nil || m.spillErr == nil {
		return ""
	}
	return fmt.Sprintf("WARNING: the temporary file for the file details (permissions, attributes, streams) could not be written (%v): the details from there on were kept in memory instead, none are left out, but the backup needs more memory", m.spillErr)
}

// finishCollected makes the entries on disk readable, once the collector has
// recorded the last one.
func (m *BackupFileMeta) finishCollected() error {
	if m == nil || m.store == nil {
		return nil
	}
	if err := m.store.done(); err != nil {
		return fmt.Errorf("file details kept on disk: %w", err)
	}
	return nil
}

// Close frees the temporary file of m's entries, if they have one; they are
// all gone then. The file goes when the process ends in any case.
func (m *BackupFileMeta) Close() error {
	if m == nil || m.store == nil {
		return nil
	}
	err := m.store.close()
	m.store = nil
	return err
}

// Close frees the temporary files of the archives' entries (see
// BackupFileMeta.Close).
func (m *CombinedBackupFileMeta) Close() error {
	if m == nil {
		return nil
	}
	var first error
	for _, a := range m.Archives {
		if err := a.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// entryFinder looks up an archive's entries by path. For entries in memory it
// is an index made for the purpose (16 bytes an entry, where a map of the
// paths took about 100); entries on disk have theirs.
//
// On disk, the entry after the last one found is tried first: the details are
// in the order the backup walked, which is nearly the order a restore lists
// its files in, so most lookups read on from the last instead of going to a
// random place in a file larger than the memory (issue #180: about a
// thousand lookups a second for 5 million files, read four times over).
//
// A backup's collector keeps some entries on disk, without an index, and the
// rest in Entries (addCollected): for those the index of the file is made
// here, and Entries, which come after the entries on disk, have their own.
type entryFinder struct {
	meta *BackupFileMeta
	idx  *entryIndex // the store's, or of Entries when there is no store
	mem  *entryIndex // with a store, of Entries when there are any
	err  error       // the store's index could not be made
	next int64       // on disk: where the entry after the last one found starts, -1 when none
	seq  int         // lookups the entry after the last one answered (tests)
}

func newEntryFinder(meta *BackupFileMeta) *entryFinder {
	if meta.store == nil {
		return &entryFinder{meta: meta, idx: memIndex(meta.Entries)}
	}
	f := &entryFinder{meta: meta, idx: meta.store.idx, next: -1}
	if f.idx == nil {
		f.idx, f.err = meta.store.buildIndex()
	}
	if len(meta.Entries) > 0 {
		f.mem = memIndex(meta.Entries)
	}
	return f
}

// memIndex indexes entries in memory by their position.
func memIndex(entries []FileMetaEntry) *entryIndex {
	idx := newEntryIndex(len(entries))
	for i := range entries {
		idx.add(entries[i].Path, int64(i))
	}
	idx.sort()
	return idx
}

// findInMemory is find for entries in memory indexed by idx.
func findInMemory(idx *entryIndex, entries []FileMetaEntry, path string) (e FileMetaEntry, ok bool) {
	idx.candidates(path, func(off int64) bool {
		if entries[off].Path == path {
			e, ok = entries[off], true
			return true
		}
		return false
	})
	return e, ok
}

// lastOfPath reports whether no entry with path's hash starts after off, so
// that the entry at off, of path, is the one find gives (of two with the same
// path, the later). Read from the index only.
func (f *entryFinder) lastOfPath(path string, off int64) bool {
	h := f.idx.hash(path)
	refs := f.idx.refs
	i := sort.Search(len(refs), func(i int) bool { return refs[i].h > h })
	return i > 0 && refs[i-1].h == h && refs[i-1].off == off
}

// maybe reports whether an entry may be recorded for path: certainly for
// entries in memory, by the hash of the path for entries on disk (which are
// not read for it).
func (f *entryFinder) maybe(path string) bool {
	if f.meta.store == nil {
		_, ok := findInMemory(f.idx, f.meta.Entries, path)
		return ok
	}
	if f.err != nil {
		return true // find reports it
	}
	if f.mem != nil {
		if _, ok := findInMemory(f.mem, f.meta.Entries, path); ok {
			return true
		}
	}
	found := false
	f.idx.candidates(path, func(int64) bool {
		found = true
		return true
	})
	return found
}

// find returns the entry recorded for path (the last one, when there are
// several), and whether there is one. An entry in memory is a copy of m's.
func (f *entryFinder) find(path string) (e FileMetaEntry, ok bool, err error) {
	if f.meta.store == nil {
		e, ok = findInMemory(f.idx, f.meta.Entries, path)
		return e, ok, nil
	}
	if f.mem != nil {
		// Entries in memory come after those on disk: of two, theirs is later.
		if e, ok = findInMemory(f.mem, f.meta.Entries, path); ok {
			return e, true, nil
		}
	}
	if f.err != nil {
		return e, false, f.err
	}
	if s := f.meta.store; f.next >= 0 && f.next < s.file.size {
		// The entry after the last one found, when it is path's (and the
		// later one of two with that path, as below: no other has its hash
		// further on).
		end, hit, rerr := s.readEntry(f.next, entryPrefix(path), &e)
		if rerr == nil && hit && e.Path == path && f.lastOfPath(path, f.next) {
			f.next = end
			f.seq++
			return e, true, nil
		}
		e = FileMetaEntry{}
	}
	f.idx.candidates(path, func(off int64) bool {
		var got FileMetaEntry
		var end int64
		if end, _, err = f.meta.store.readEntry(off, nil, &got); err != nil {
			return true
		}
		if got.Path == path {
			e, ok = got, true
			f.next = end
			return true
		}
		return false
	})
	return e, ok, err
}
