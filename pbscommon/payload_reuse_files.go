package pbscommon

import "hash/maphash"

// The previous snapshot's files, as metadata change detection looks them up.
//
// There is one for every file of the previous snapshot, kept for the whole
// backup (issue #180: 12.9 million). A map from the path to a PreviousFile
// took about 190 bytes a file plus the path as its own string (430 MB for 2
// million files). Here each file is a record of 56 bytes in blocks, its path
// is packed with the others in blocks of bytes, and a map from a hash of the
// path to the record takes about 30 bytes: roughly 90 bytes and the path. A
// lookup compares the whole path, so two paths with the same hash are told
// apart (the second goes in a small map of its own).

const (
	prevRecBlock  = 1 << 16 // records in a block
	prevNameBlock = 4 << 20 // bytes of paths in a block (a longer path has a block of its own)
)

type prevRec struct {
	size, offset uint64
	secs         int64
	name         uint64 // block << 32 | offset of the path in prevFiles.names
	mode, uid    uint32
	gid, nanos   uint32
	nameLen      uint32
	meta         uint32 // 0: no reuse key, else prevFiles.metas[meta-1]
}

type prevFiles struct {
	seed   maphash.Seed
	byHash map[uint64]uint32 // hash of the path -> record
	more   map[string]uint32 // a path whose hash an earlier path has -> record
	recs   [][]prevRec
	names  [][]byte
	metas  [][]byte          // distinct reuse keys
	metaOf map[string]uint32 // reuse key -> its index + 1
	n      int
}

func (f *prevFiles) init() {
	if f.byHash == nil {
		f.seed = maphash.MakeSeed()
		f.byHash = map[uint64]uint32{}
		f.metaOf = map[string]uint32{}
	}
}

func (f *prevFiles) rec(i uint32) *prevRec {
	return &f.recs[i/prevRecBlock][i%prevRecBlock]
}

func (f *prevFiles) nameOf(r *prevRec) []byte {
	b := f.names[r.name>>32]
	off := uint32(r.name)
	return b[off : off+r.nameLen]
}

func (f *prevFiles) addName(path string) uint64 {
	last := len(f.names) - 1
	if last < 0 || len(f.names[last])+len(path) > cap(f.names[last]) {
		f.names = append(f.names, make([]byte, 0, max(prevNameBlock, len(path))))
		last++
	}
	off := len(f.names[last])
	f.names[last] = append(f.names[last], path...)
	return uint64(last)<<32 | uint64(off)
}

// find returns the record of path, if there is one.
func (f *prevFiles) find(path string) (uint32, bool) {
	if f.byHash == nil {
		return 0, false
	}
	i, ok := f.byHash[maphash.String(f.seed, path)]
	if !ok {
		return 0, false
	}
	if string(f.nameOf(f.rec(i))) == path {
		return i, true
	}
	i, ok = f.more[path]
	return i, ok
}

// put records pf under path; a path recorded before is replaced (as a map
// keeps the last value).
func (f *prevFiles) put(path string, pf PreviousFile) {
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
	r := prevRec{size: pf.Size, offset: pf.Offset, secs: pf.Secs, mode: pf.Mode, uid: pf.UID, gid: pf.GID, nanos: pf.Nanos, meta: meta}
	if i, ok := f.find(path); ok {
		old := f.rec(i)
		r.name, r.nameLen = old.name, old.nameLen
		*old = r
		return
	}
	r.name, r.nameLen = f.addName(path), uint32(len(path))
	if f.n%prevRecBlock == 0 {
		f.recs = append(f.recs, make([]prevRec, 0, prevRecBlock))
	}
	b := len(f.recs) - 1
	f.recs[b] = append(f.recs[b], r)
	i := uint32(f.n)
	f.n++
	h := maphash.String(f.seed, path)
	if _, taken := f.byHash[h]; taken {
		if f.more == nil {
			f.more = map[string]uint32{}
		}
		f.more[path] = i
		return
	}
	f.byHash[h] = i
}

func (f *prevFiles) file(r *prevRec) PreviousFile {
	pf := PreviousFile{Mode: r.mode, UID: r.uid, GID: r.gid, Nanos: r.nanos, Secs: r.secs, Size: r.size, Offset: r.offset}
	if r.meta != 0 {
		pf.Meta = f.metas[r.meta-1]
	}
	return pf
}

// Len is the number of files of the previous snapshot whose content can be
// reused.
func (p *PreviousSplitArchive) Len() int { return p.files.n }

// File returns the previous file at archive path rel ("dir/file.txt").
func (p *PreviousSplitArchive) File(rel string) (PreviousFile, bool) {
	i, ok := p.files.find(rel)
	if !ok {
		return PreviousFile{}, false
	}
	return p.files.file(p.files.rec(i)), true
}

// TotalSize is the sum of the previous files' sizes.
func (p *PreviousSplitArchive) TotalSize() uint64 {
	var n uint64
	for _, b := range p.files.recs {
		for i := range b {
			n += b[i].size
		}
	}
	return n
}

// Each calls fn with every previous file, in the order recorded.
func (p *PreviousSplitArchive) Each(fn func(rel string, pf PreviousFile)) {
	for _, b := range p.files.recs {
		for i := range b {
			fn(string(p.files.nameOf(&b[i])), p.files.file(&b[i]))
		}
	}
}

// put records a previous file (tests make a previous snapshot with it).
func (p *PreviousSplitArchive) put(rel string, pf PreviousFile) { p.files.put(rel, pf) }
