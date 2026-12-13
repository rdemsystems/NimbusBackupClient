package pbscommon

import (
	"hash/maphash"
	"strings"
)

// The previous snapshot's files, as metadata change detection looks them up.
//
// There is one for every file of the previous snapshot, kept for the whole
// backup (issue #180: 12.9 million). A map from the path to a PreviousFile
// took about 190 bytes a file plus the path as its own string (430 MB for 2
// million files). Here each file is a record of 64 bytes in blocks, with its
// folder as a number (each folder's path is kept once) and its name packed
// with the others in blocks of bytes; a map from a hash of the folder and
// name to the record takes about 30 bytes more. Keeping whole paths instead
// of names took 676 MB of the 1.1 GB for 5 million files with long paths. A
// lookup compares the folder and the name, so two files with the same hash
// are told apart (the second goes in a small map of its own).

const (
	prevRecBlock  = 1 << 16 // records in a block
	prevNameBlock = 4 << 20 // bytes of names in a block (a longer name has a block of its own)
)

type prevRec struct {
	size, offset uint64
	secs         int64
	name         uint64 // block << 32 | offset of the name in prevFiles.names
	mode, uid    uint32
	gid, nanos   uint32
	nameLen      uint32
	dir          uint32 // prevFiles.dirNames index of the folder
	meta         uint32 // 0: no reuse key, else prevFiles.metas[meta-1]
}

type prevFiles struct {
	seed     maphash.Seed
	byHash   map[uint64]uint32 // hash of the folder and name -> record
	more     map[string]uint32 // a path whose hash an earlier file has -> record
	recs     [][]prevRec
	names    [][]byte
	dirs     map[string]uint32 // folder path ("" for the top) -> its number
	dirNames []string
	metas    [][]byte          // distinct reuse keys
	metaOf   map[string]uint32 // reuse key -> its index + 1
	n        int
}

func (f *prevFiles) init() {
	if f.byHash == nil {
		f.seed = maphash.MakeSeed()
		f.byHash = map[uint64]uint32{}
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

func (f *prevFiles) hash(dir uint32, name string) uint64 {
	return maphash.String(f.seed, name) ^ (uint64(dir)+1)*0x9e3779b97f4a7c15
}

func (f *prevFiles) rec(i uint32) *prevRec {
	return &f.recs[i/prevRecBlock][i%prevRecBlock]
}

func (f *prevFiles) nameOf(r *prevRec) []byte {
	b := f.names[r.name>>32]
	off := uint32(r.name)
	return b[off : off+r.nameLen]
}

func (f *prevFiles) relOf(r *prevRec) string {
	if d := f.dirNames[r.dir]; d != "" {
		return d + "/" + string(f.nameOf(r))
	}
	return string(f.nameOf(r))
}

func (f *prevFiles) addName(name string) uint64 {
	last := len(f.names) - 1
	if last < 0 || len(f.names[last])+len(name) > cap(f.names[last]) {
		f.names = append(f.names, make([]byte, 0, max(prevNameBlock, len(name))))
		last++
	}
	off := len(f.names[last])
	f.names[last] = append(f.names[last], name...)
	return uint64(last)<<32 | uint64(off)
}

// find returns the record of the archive path rel, if there is one.
func (f *prevFiles) find(rel string) (uint32, bool) {
	if f.byHash == nil {
		return 0, false
	}
	dirPath, name := splitRel(rel)
	dir, ok := f.dirs[dirPath]
	if !ok {
		return 0, false
	}
	i, ok := f.byHash[f.hash(dir, name)]
	if !ok {
		return 0, false
	}
	if r := f.rec(i); r.dir == dir && string(f.nameOf(r)) == name {
		return i, true
	}
	i, ok = f.more[rel]
	return i, ok
}

// put records pf under the archive path rel; a path recorded before is
// replaced (as a map keeps the last value).
func (f *prevFiles) put(rel string, pf PreviousFile) {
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
	if i, ok := f.find(rel); ok {
		old := f.rec(i)
		r.name, r.nameLen, r.dir = old.name, old.nameLen, old.dir
		*old = r
		return
	}
	dirPath, name := splitRel(rel)
	dir, ok := f.dirs[dirPath]
	if !ok {
		dir = uint32(len(f.dirNames))
		f.dirNames = append(f.dirNames, dirPath)
		f.dirs[dirPath] = dir
	}
	r.name, r.nameLen, r.dir = f.addName(name), uint32(len(name)), dir
	if f.n%prevRecBlock == 0 {
		f.recs = append(f.recs, make([]prevRec, 0, prevRecBlock))
	}
	b := len(f.recs) - 1
	f.recs[b] = append(f.recs[b], r)
	i := uint32(f.n)
	f.n++
	h := f.hash(dir, name)
	if _, taken := f.byHash[h]; taken {
		if f.more == nil {
			f.more = map[string]uint32{}
		}
		f.more[rel] = i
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
			fn(p.files.relOf(&b[i]), p.files.file(&b[i]))
		}
	}
}

// put records a previous file (tests make a previous snapshot with it).
func (p *PreviousSplitArchive) put(rel string, pf PreviousFile) { p.files.put(rel, pf) }
