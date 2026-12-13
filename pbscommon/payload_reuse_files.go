package pbscommon

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
)

// The previous snapshot's files, as metadata change detection looks them up.
//
// There is one for every file of the previous snapshot, kept for the whole
// backup (issue #180: 12.9 million). A map from the path to a PreviousFile
// took about 190 bytes a file plus the path; records of 64 bytes in memory
// with each folder's path kept once still took about 160 bytes a file live
// (768 MiB for 5 million files, about twice that in the process).
//
// Past PrevFilesSpillAt files the records go to a temporary file
// (spill_file.go: deleted on close on Windows, without a name on Unix, so a
// stopped or crashed backup leaves nothing), and memory keeps only an index:
// for each file the hash of its archive path and where its record is, 16
// bytes (entryIndex, as the restore's details use). Each folder's path is
// kept once, as a record has the folder's number and only the file's name. A
// lookup reads the records whose hash matches and compares the folder and the
// name, so a hash shared by two paths only costs a second read.
//
// The walk looks a file up twice (the read-ahead asks whether it will be
// reused, then the file is written), so the last lookups are kept in a small
// map and the second one does not read the file again.

// PrevFilesSpillAt is how many files of the previous snapshot are kept in
// memory before their records move to a temporary file. Tests set it lower.
var PrevFilesSpillAt = 50000

const (
	prevRecHead = 52      // a record's fixed part; the name follows
	prevMemoMax = 1 << 14 // lookups remembered (prevFiles.memo)
)

type prevRec struct {
	size, offset uint64
	secs         int64
	mode, uid    uint32
	gid, nanos   uint32
	dir          uint32 // prevFiles.dirNames index of the folder
	meta         uint32 // 0: no reuse key, else prevFiles.metas[meta-1]
}

func (r *prevRec) encode(b []byte, name string) []byte {
	b = binary.LittleEndian.AppendUint64(b, r.size)
	b = binary.LittleEndian.AppendUint64(b, r.offset)
	b = binary.LittleEndian.AppendUint64(b, uint64(r.secs))
	b = binary.LittleEndian.AppendUint32(b, r.mode)
	b = binary.LittleEndian.AppendUint32(b, r.uid)
	b = binary.LittleEndian.AppendUint32(b, r.gid)
	b = binary.LittleEndian.AppendUint32(b, r.nanos)
	b = binary.LittleEndian.AppendUint32(b, r.dir)
	b = binary.LittleEndian.AppendUint32(b, r.meta)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(name)))
	return append(b, name...)
}

// decodePrevRec reads a record's fixed part from b and returns the name's
// length.
func decodePrevRec(b []byte, r *prevRec) int {
	le := binary.LittleEndian
	*r = prevRec{
		size: le.Uint64(b[0:]), offset: le.Uint64(b[8:]), secs: int64(le.Uint64(b[16:])),
		mode: le.Uint32(b[24:]), uid: le.Uint32(b[28:]), gid: le.Uint32(b[32:]), nanos: le.Uint32(b[36:]),
		dir: le.Uint32(b[40:]), meta: le.Uint32(b[44:]),
	}
	return int(le.Uint32(b[48:]))
}

var errPrevClosed = errors.New("previous snapshot's files already closed")

type prevFiles struct {
	mu sync.Mutex

	idx     *entryIndex // hash of the archive path -> where its record starts
	sorted  bool
	dropped map[int64]struct{} // records a later one of the same path replaced

	mem      []byte     // the records while there are few, or when no temporary file can be made
	file     *spillFile // the records once there are many
	spillOff bool
	size     int64 // bytes of records
	err      error // writing to the temporary file failed
	closed   bool

	n     int    // files (a path recorded again counts once)
	total uint64 // the sum of their sizes

	dirs     map[string]uint32 // folder path ("" for the top) -> its number
	dirNames []string
	metas    [][]byte          // distinct reuse keys
	metaOf   map[string]uint32 // reuse key -> its index + 1

	enc  []byte             // a record being written
	buf  []byte             // a record being read
	memo map[string]prevRec // the last lookups that found a file
}

func (f *prevFiles) init() {
	if f.idx == nil {
		f.idx = newEntryIndex(0)
		f.metaOf = map[string]uint32{}
		f.dirs = map[string]uint32{}
	}
}

// splitRel splits an archive path into its folder ("" at the top) and name.
func splitRel(rel string) (dir, name string) {
	if i := strings.LastIndexByte(rel, '/'); i >= 0 {
		return rel[:i], rel[i+1:]
	}
	return "", rel
}

func (f *prevFiles) relOf(dir uint32, name []byte) string {
	if d := f.dirNames[dir]; d != "" {
		return d + "/" + string(name)
	}
	return string(name)
}

// put records pf under the archive path rel; a path recorded before is
// replaced (as a map keeps the last value).
func (f *prevFiles) put(rel string, pf PreviousFile) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return errPrevClosed
	}
	if f.err != nil {
		return f.err
	}
	f.init()
	var meta uint32
	if pf.Meta != nil {
		k := string(pf.Meta)
		if meta = f.metaOf[k]; meta == 0 {
			f.metas = append(f.metas, pf.Meta)
			meta = uint32(len(f.metas))
			f.metaOf[k] = meta
		}
	}
	dirPath, name := splitRel(rel)
	dir, ok := f.dirs[dirPath]
	if !ok {
		dir = uint32(len(f.dirNames))
		f.dirNames = append(f.dirNames, dirPath)
		f.dirs[dirPath] = dir
	}
	r := prevRec{size: pf.Size, offset: pf.Offset, secs: pf.Secs, mode: pf.Mode, uid: pf.UID, gid: pf.GID, nanos: pf.Nanos, dir: dir, meta: meta}
	f.enc = r.encode(f.enc[:0], name)
	off := f.size
	if f.file == nil && !f.spillOff && len(f.idx.refs) >= PrevFilesSpillAt {
		if sf, err := newSpillFile(); err != nil {
			f.spillOff = true // kept in memory, as before
		} else {
			f.file = sf
			if _, err := sf.write(f.mem); err != nil {
				f.err = fmt.Errorf("previous snapshot's files kept on disk: %w", err)
				return f.err
			}
			f.mem = nil
		}
	}
	if f.file != nil {
		if _, err := f.file.write(f.enc); err != nil {
			f.err = fmt.Errorf("previous snapshot's files kept on disk: %w", err)
			return f.err
		}
	} else {
		f.mem = append(f.mem, f.enc...)
	}
	f.size += int64(len(f.enc))
	f.idx.add(rel, off)
	f.n++
	f.total += pf.Size
	f.sorted = false
	clear(f.memo)
	return nil
}

// readAt reads the record that starts at off; name is valid until the next
// read.
func (f *prevFiles) readAt(off int64, r *prevRec) (name []byte, err error) {
	if f.closed {
		return nil, errPrevClosed
	}
	if off < 0 || off+prevRecHead > f.size {
		return nil, errBadRecord
	}
	if f.file == nil {
		n := decodePrevRec(f.mem[off:], r)
		if off+prevRecHead+int64(n) > f.size {
			return nil, errBadRecord
		}
		return f.mem[off+prevRecHead : off+prevRecHead+int64(n)], nil
	}
	if cap(f.buf) < prevRecHead+256 {
		f.buf = make([]byte, prevRecHead+256)
	}
	b := f.buf[:min(int64(cap(f.buf)), f.size-off)]
	if _, err := f.file.f.ReadAt(b, off); err != nil && err != io.EOF {
		return nil, err
	}
	n := decodePrevRec(b, r)
	if off+prevRecHead+int64(n) > f.size {
		return nil, errBadRecord
	}
	if len(b) < prevRecHead+n {
		f.buf = make([]byte, prevRecHead+n)
		b = f.buf
		if _, err := f.file.f.ReadAt(b, off); err != nil && err != io.EOF {
			return nil, err
		}
	}
	return b[prevRecHead : prevRecHead+n], nil
}

// finish makes the records readable and the index ready, once the last file
// is recorded (find does it when needed). Of two records of the same path the
// later one stays.
func (f *prevFiles) finish() error {
	if f.sorted || f.idx == nil {
		return f.err
	}
	if f.err != nil {
		return f.err
	}
	if f.file != nil {
		if err := f.file.flush(); err != nil {
			f.err = fmt.Errorf("previous snapshot's files kept on disk: %w", err)
			return f.err
		}
	}
	f.idx.sort()
	refs := f.idx.refs
	out := refs[:0]
	for i := 0; i < len(refs); {
		j := i + 1
		for j < len(refs) && refs[j].h == refs[i].h {
			j++
		}
		if j-i == 1 {
			out = append(out, refs[i])
			i = j
			continue
		}
		// Paths with the same hash: the same path recorded again, or two paths
		// (rare). Read them; keep each path's last record (refs are in the
		// order written within a hash).
		run := append([]entryRef(nil), refs[i:j]...)
		paths := make([]string, len(run))
		for k := range run {
			var r prevRec
			name, err := f.readAt(run[k].off, &r)
			if err != nil {
				f.err = fmt.Errorf("previous snapshot's files kept on disk: %w", err)
				return f.err
			}
			paths[k] = f.relOf(r.dir, name)
		}
		for k := range run {
			later := false
			for m := k + 1; m < len(run); m++ {
				if paths[m] == paths[k] {
					later = true
					break
				}
			}
			if later {
				var r prevRec
				if _, err := f.readAt(run[k].off, &r); err == nil {
					f.total -= r.size
				}
				if f.dropped == nil {
					f.dropped = map[int64]struct{}{}
				}
				f.dropped[run[k].off] = struct{}{}
				f.n--
				continue
			}
			out = append(out, run[k])
		}
		i = j
	}
	f.idx.refs = out
	f.sorted = true
	return nil
}

// find returns the record of the archive path rel, if there is one.
func (f *prevFiles) find(rel string) (prevRec, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.idx == nil || f.closed {
		return prevRec{}, false
	}
	if r, ok := f.memo[rel]; ok {
		return r, true
	}
	if f.finish() != nil {
		return prevRec{}, false
	}
	dirPath, name := splitRel(rel)
	dir, ok := f.dirs[dirPath]
	if !ok {
		return prevRec{}, false
	}
	var hit prevRec
	found := false
	f.idx.candidates(rel, func(off int64) bool {
		var r prevRec
		got, err := f.readAt(off, &r)
		if err != nil {
			return true // not found: the file is read
		}
		if r.dir == dir && string(got) == name {
			hit, found = r, true
			return true
		}
		return false
	})
	if found {
		if f.memo == nil || len(f.memo) >= prevMemoMax {
			f.memo = make(map[string]prevRec, 256)
		}
		f.memo[rel] = hit
	}
	return hit, found
}

// each calls fn with every record in the order recorded, but those a later
// record of the same path replaced. name is valid during the call.
//
// The records are read without the lock held, so fn may look files up; no
// file may be recorded meanwhile.
func (f *prevFiles) each(fn func(r *prevRec, name []byte)) error {
	f.mu.Lock()
	if f.idx == nil {
		f.mu.Unlock()
		return nil
	}
	if f.closed {
		f.mu.Unlock()
		return errPrevClosed
	}
	if err := f.finish(); err != nil {
		f.mu.Unlock()
		return err
	}
	mem, size, dropped := f.mem, f.size, f.dropped
	var src *bufio.Reader
	if f.file != nil {
		src = bufio.NewReaderSize(f.file.section(), 256<<10)
	}
	f.mu.Unlock()

	var head [prevRecHead]byte
	var name []byte
	var r prevRec
	for off := int64(0); off < size; {
		var n int
		if src == nil {
			n = decodePrevRec(mem[off:], &r)
			name = mem[off+prevRecHead : off+prevRecHead+int64(n)]
		} else {
			if _, err := io.ReadFull(src, head[:]); err != nil {
				return fmt.Errorf("previous snapshot's files kept on disk: %w", err)
			}
			n = decodePrevRec(head[:], &r)
			if cap(name) < n {
				name = make([]byte, n)
			}
			name = name[:n]
			if _, err := io.ReadFull(src, name); err != nil {
				return fmt.Errorf("previous snapshot's files kept on disk: %w", err)
			}
		}
		if _, gone := dropped[off]; !gone {
			fn(&r, name)
		}
		off += prevRecHead + int64(n)
	}
	return nil
}

func (f *prevFiles) file1(r *prevRec) PreviousFile {
	pf := PreviousFile{Mode: r.mode, UID: r.uid, GID: r.gid, Nanos: r.nanos, Secs: r.secs, Size: r.size, Offset: r.offset}
	if r.meta != 0 {
		pf.Meta = f.metas[r.meta-1]
	}
	return pf
}

func (f *prevFiles) close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	f.mem, f.memo = nil, nil
	if f.idx != nil {
		f.idx.refs = nil
	}
	err := f.file.close()
	f.file = nil
	return err
}

// Len is the number of files of the previous snapshot whose content can be
// reused.
func (p *PreviousSplitArchive) Len() int {
	p.files.mu.Lock()
	defer p.files.mu.Unlock()
	_ = p.files.finish()
	return p.files.n
}

// File returns the previous file at archive path rel ("dir/file.txt").
func (p *PreviousSplitArchive) File(rel string) (PreviousFile, bool) {
	r, ok := p.files.find(rel)
	if !ok {
		return PreviousFile{}, false
	}
	return p.files.file1(&r), true
}

// TotalSize is the sum of the previous files' sizes.
func (p *PreviousSplitArchive) TotalSize() uint64 {
	p.files.mu.Lock()
	defer p.files.mu.Unlock()
	_ = p.files.finish()
	return p.files.total
}

// Each calls fn with every previous file, in the order recorded.
func (p *PreviousSplitArchive) Each(fn func(rel string, pf PreviousFile)) error {
	return p.files.each(func(r *prevRec, name []byte) {
		fn(p.files.relOf(r.dir, name), p.files.file1(r))
	})
}

// OnDisk reports whether the previous files' records are in a temporary
// file.
func (p *PreviousSplitArchive) OnDisk() bool {
	p.files.mu.Lock()
	defer p.files.mu.Unlock()
	return p.files.file != nil
}

// Close frees the temporary file of the previous files' records, if there is
// one; nothing is found after it. The file goes when the process ends in any
// case.
func (p *PreviousSplitArchive) Close() error {
	if p == nil {
		return nil
	}
	return p.files.close()
}

// put records a previous file (tests make a previous snapshot with it).
func (p *PreviousSplitArchive) put(rel string, pf PreviousFile) { _ = p.files.put(rel, pf) }
