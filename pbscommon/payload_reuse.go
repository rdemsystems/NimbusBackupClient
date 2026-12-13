package pbscommon

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
)

// Metadata change detection ("metadata" mode, as in the official
// proxmox-backup-client): a file whose metadata and size match the previous
// snapshot is not read at all. Its content is taken from the previous
// snapshot's payload stream by appending the chunks that hold it to the new
// payload index (they are already on the server), and its PXAR_PAYLOAD_REF
// points at where its PXAR_PAYLOAD record lands in the new payload stream.
//
// Chunks are whole, so reusing a file usually drags in some neighbouring
// bytes (other files' old content, padding). Those bytes are never referenced
// and cost nothing on the server (the chunks are shared), but they make the
// payload stream longer than its content, so the waste is budgeted: a file is
// reused only while the padding stays within PaddingRatio of the reused bytes
// (plus a small allowance so the first files of a run are not rejected
// before their neighbours have had a chance to use the rest of the chunk).
// Otherwise the file is read and written normally.
//
// Rules taken from the official client and its later fixes:
//   - every metadata field we write (mode, flags, uid, gid, mtime to the
//     nanosecond) and the size must match;
//   - reused ranges are appended in strictly increasing order of their
//     previous offset; a file that lies before the end of the run so far
//     starts a new run (its chunks are appended again, which is allowed);
//   - chunks are identified by their position in the previous index, never
//     by digest alone, so a repeated chunk is not mistaken for the last one.

// PreviousFile is a regular file of the previous snapshot's split archive
// (kept in a smaller form, payload_reuse_files.go).
type PreviousFile struct {
	Mode   uint32
	UID    uint32
	GID    uint32
	Nanos  uint32
	Secs   int64
	Size   uint64
	Offset uint64 // position of its PXAR_PAYLOAD header in the previous payload stream
	// Meta is EntryMeta.ReuseKey of the previous entry: flags and metadata
	// records; nil for most files.
	Meta []byte
}

// PreviousSplitArchive is what metadata change detection knows about the
// previous snapshot of one split archive: its files, looked up by archive
// path ("dir/file.txt", File), and its payload index.
type PreviousSplitArchive struct {
	files   prevFiles // payload_reuse_files.go
	ends    []uint64  // payload chunk end offsets
	digests [][32]byte
	dead    []uint64 // per chunk: bytes no file of this snapshot refers to (deadBytes)
}

// deadBytes gives, per chunk of the previous payload stream, how many bytes
// no file of that snapshot refers to: what an earlier reuse left in a chunk
// that held other files, or files since deleted or changed. Reusing the chunk
// again costs all of them as padding, however the files are walked.
// A backup works them out when it loads the previous snapshot (prepare); a
// snapshot that tests make with put has them worked out on first use.
func (p *PreviousSplitArchive) deadBytes() []uint64 {
	if p.dead != nil || len(p.ends) == 0 {
		return p.dead
	}
	dead, err := p.countDead()
	if err != nil {
		return nil
	}
	p.dead = dead
	return dead
}

func (p *PreviousSplitArchive) countDead() ([]uint64, error) {
	dead := make([]uint64, len(p.ends))
	start := uint64(0)
	for i, e := range p.ends {
		dead[i] = e - start
		start = e
	}
	err := p.files.each(func(r *prevRec, _ []byte) {
		p.addLive(dead, r.offset, r.offset+16+r.size)
	})
	return dead, err
}

// prepare makes the lookup ready once the last previous file is recorded,
// and works out the dead bytes (they need every file's range, which is on
// disk for a large snapshot).
func (p *PreviousSplitArchive) prepare() error {
	p.files.mu.Lock()
	err := p.files.finish()
	p.files.mu.Unlock()
	if err != nil {
		return err
	}
	if len(p.ends) > 0 {
		dead, err := p.countDead()
		if err != nil {
			return err
		}
		p.dead = dead
	}
	return nil
}

// addLive takes the bytes [s, e) of the payload stream, which a file of the
// previous snapshot refers to, off the dead bytes of the chunks holding them.
func (p *PreviousSplitArchive) addLive(dead []uint64, s, e uint64) {
	i := sort.Search(len(p.ends), func(i int) bool { return p.ends[i] > s })
	for ; i < len(p.ends) && s < e; i++ {
		cs := uint64(0)
		if i > 0 {
			cs = p.ends[i-1]
		}
		lo, hi := max(s, cs), min(e, p.ends[i])
		if hi > lo {
			dead[i] -= min(dead[i], hi-lo)
		}
		s = hi
	}
}

// PayloadSize is the length of the previous payload stream.
func (p *PreviousSplitArchive) PayloadSize() uint64 {
	if len(p.ends) == 0 {
		return 0
	}
	return p.ends[len(p.ends)-1]
}

// parseDIDX parses a dynamic index body into chunk end offsets and digests,
// rejecting anything malformed.
func parseDIDX(b []byte) ([]uint64, [][32]byte, error) {
	if len(b) < didxHeaderSize || !bytes.HasPrefix(b, didxMagic) {
		return nil, nil, fmt.Errorf("not a dynamic index")
	}
	entries := b[didxHeaderSize:]
	if len(entries)%didxEntrySize != 0 {
		return nil, nil, fmt.Errorf("dynamic index entries are %d bytes, not a multiple of %d", len(entries), didxEntrySize)
	}
	n := len(entries) / didxEntrySize
	ends := make([]uint64, n)
	digests := make([][32]byte, n)
	prev := uint64(0)
	for i := 0; i < n; i++ {
		base := i * didxEntrySize
		ends[i] = binary.LittleEndian.Uint64(entries[base : base+8])
		if ends[i] <= prev {
			return nil, nil, fmt.Errorf("dynamic index offset %d at entry %d does not increase", ends[i], i)
		}
		prev = ends[i]
		copy(digests[i][:], entries[base+8:base+40])
	}
	return ends, digests, nil
}

// NewPreviousSplitArchive builds the lookup from a metadata-only listing of
// the previous archive (NewSplitMetadataReaderAt) and the previous payload
// index body. Files whose reference falls outside the payload stream are left
// out, so they are simply read again.
func NewPreviousSplitArchive(entries []PXARTreeEntry, payloadIndex []byte) (*PreviousSplitArchive, error) {
	p, err := newPreviousSplitArchive(payloadIndex)
	if err != nil {
		return nil, err
	}
	for i := range entries {
		if err := p.add(&entries[i]); err != nil {
			_ = p.Close()
			return nil, err
		}
	}
	if err := p.prepare(); err != nil {
		_ = p.Close()
		return nil, err
	}
	return p, nil
}

// previousSplitArchiveOf is NewPreviousSplitArchive for the previous metadata
// stream itself: it records each file as the walk meets it, so the listing of
// every entry (about 300 bytes a file with its flags, issue #180) is never
// made, only the lookup. The caller closes it (its temporary file).
func previousSplitArchiveOf(reader *PXARReader, payloadIndex []byte) (*PreviousSplitArchive, error) {
	p, err := newPreviousSplitArchive(payloadIndex)
	if err != nil {
		return nil, err
	}
	err = reader.walk(func(e PXARTreeEntry, _ *io.SectionReader) error {
		return p.add(&e)
	})
	if err == nil {
		err = p.prepare()
	}
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	return p, nil
}

func newPreviousSplitArchive(payloadIndex []byte) (*PreviousSplitArchive, error) {
	ends, digests, err := parseDIDX(payloadIndex)
	if err != nil {
		return nil, fmt.Errorf("previous payload index: %w", err)
	}
	return &PreviousSplitArchive{ends: ends, digests: digests}, nil
}

// add records e if it is a file whose content can be reused.
func (p *PreviousSplitArchive) add(e *PXARTreeEntry) error {
	if e.IsDir || e.IsSymlink || !e.HasPayloadRef {
		return nil
	}
	total := p.PayloadSize()
	if e.Size > total || e.PayloadOffset > total || e.PayloadOffset+16+e.Size > total {
		return nil
	}
	return p.files.put(e.Path, PreviousFile{
		Mode: e.Mode, UID: e.UID, GID: e.GID, Secs: e.ModTime, Nanos: e.ModNanos,
		Size: e.Size, Offset: e.PayloadOffset, Meta: e.Meta.ReuseKey(),
	})
}

// ReuseStats counts what metadata change detection did for one archive.
type ReuseStats struct {
	Files       uint64 // files reused without reading them
	Bytes       uint64 // their payload records (content + 16-byte headers)
	Padding     uint64 // bytes of appended chunks no file uses
	Chunks      uint64 // chunks appended from the previous payload index
	ChunkBytes  uint64
	Candidates  uint64 // unchanged files found (reused or not)
	OverPadding uint64 // unchanged files read anyway to keep padding in budget

	// Why the other files were read: not in the previous snapshot, or there
	// with another size, another time, or other attributes (mode, owner,
	// extended attributes and the like; the archive, hidden and system
	// attributes do not count).
	MissNew, MissSize, MissTime, MissAttrs uint64
}

// MissSummary says in a few words why files were read although the previous
// snapshot has a file of the name, for the log; "" when nothing is to say.
func (s ReuseStats) MissSummary() string {
	if s.MissNew+s.MissSize+s.MissTime+s.MissAttrs == 0 {
		return ""
	}
	return fmt.Sprintf("files read: %d new or renamed, %d with another size, %d with another time, %d with other attributes",
		s.MissNew, s.MissSize, s.MissTime, s.MissAttrs)
}

// PayloadReuse decides, file by file, whether to reuse a previous payload
// range and appends the chunks for it.
type PayloadReuse struct {
	prev *PreviousSplitArchive

	// ForceBoundary must end the payload chunk in progress so that the next
	// payload byte starts a new chunk.
	ForceBoundary func() error
	// InjectChunk must append a chunk of the previous payload index to the new
	// payload index without its data (it is already on the server).
	InjectChunk func(digest [32]byte, size uint64) error

	PaddingRatio     float64
	PaddingAllowance uint64

	run          bool
	runPrevStart uint64 // previous-stream offset of the run's first chunk
	runNewStart  uint64 // new-stream offset where that chunk was appended
	lastIdx      int    // last chunk appended in this run
	lastEnd      uint64 // previous-stream end of the last file reused in this run

	Stats ReuseStats
}

// NewPayloadReuse returns a planner over prev with the official client's
// padding ratio (10%) and a one-average-chunk allowance.
func NewPayloadReuse(prev *PreviousSplitArchive, forceBoundary func() error, inject func([32]byte, uint64) error) *PayloadReuse {
	return &PayloadReuse{
		prev: prev, ForceBoundary: forceBoundary, InjectChunk: inject,
		PaddingRatio: 0.1, PaddingAllowance: 4 * 1024 * 1024,
		lastIdx: -1,
	}
}

// Lookup returns the previous file at archive path rel if its metadata and
// size are unchanged. metaKey is EntryMeta.Key of the file now: its flags,
// extended attributes, ACL, capabilities and project id must match too.
func (r *PayloadReuse) Lookup(rel string, mode uint32, uid, gid uint32, secs int64, nanos uint32, size uint64, metaKey []byte) (PreviousFile, bool) {
	return r.lookup(rel, mode, uid, gid, secs, nanos, size, metaKey, true)
}

func (r *PayloadReuse) lookup(rel string, mode uint32, uid, gid uint32, secs int64, nanos uint32, size uint64, metaKey []byte, checkMeta bool) (PreviousFile, bool) {
	pf, ok := r.prev.File(rel)
	switch {
	case !ok:
		r.Stats.MissNew++
		return PreviousFile{}, false
	case pf.Size != size:
		r.Stats.MissSize++
		return PreviousFile{}, false
	case pf.Secs != secs || pf.Nanos != nanos:
		r.Stats.MissTime++
		return PreviousFile{}, false
	case pf.Mode != mode || pf.UID != uid || pf.GID != gid:
		r.Stats.MissAttrs++
		return PreviousFile{}, false
	}
	if checkMeta && !bytes.Equal(pf.Meta, metaKey) {
		r.Stats.MissAttrs++
		return PreviousFile{}, false
	}
	return pf, true
}

func (r *PayloadReuse) chunkStart(i int) uint64 {
	if i == 0 {
		return 0
	}
	return r.prev.ends[i-1]
}

// chunkAt returns the index of the chunk holding previous-stream offset off.
func (r *PayloadReuse) chunkAt(off uint64) int {
	return sort.Search(len(r.prev.ends), func(i int) bool { return r.prev.ends[i] > off })
}

// trail is the part of the run's last chunk after the last reused file.
func (r *PayloadReuse) trail() uint64 {
	if !r.run || r.lastIdx < 0 {
		return 0
	}
	return r.prev.ends[r.lastIdx] - r.lastEnd
}

// Break ends the current run: payload data that is not reused has been
// written, so the next reused file needs a chunk boundary of its own.
func (r *PayloadReuse) Break() {
	if r.run {
		r.Stats.Padding += r.trail()
		r.run = false
	}
}

// Reuse appends the chunks holding pf's payload record, if the padding
// budget allows, and returns where that record now sits in the new payload
// stream. payloadPos is the new payload stream's length so far, all of it
// already handed to the chunk layer. injected is how many bytes the appended
// chunks add to the new payload stream. ok is false when the file should be
// read and written normally instead.
func (r *PayloadReuse) Reuse(pf PreviousFile, payloadPos uint64) (newOffset, injected uint64, ok bool, err error) {
	r.Stats.Candidates++
	s := pf.Offset
	e := s + 16 + pf.Size
	if e > r.prev.PayloadSize() {
		return 0, 0, false, nil
	}
	ci, cj := r.chunkAt(s), r.chunkAt(e-1)

	continuing := r.run && s >= r.lastEnd && ci <= r.lastIdx+1
	var lead uint64 // padding this file adds in front of itself
	if continuing {
		lead = s - r.lastEnd
	} else {
		lead = s - r.chunkStart(ci) + r.trail()
	}
	// The chunks this file adds, and what in them no file of the previous
	// snapshot refers to: that is padding whatever follows. Without it, a run
	// that reused a few files from big chunks full of old content made the
	// next snapshot hold the same chunks, and the budget was spent by the
	// first files every day after (issue #180: a few hundred files reused out
	// of millions, for ever).
	first := ci
	if continuing {
		first = r.lastIdx + 1
	}
	var deadNew uint64
	if dead := r.prev.deadBytes(); dead != nil {
		for k := first; k <= cj; k++ {
			deadNew += dead[k]
		}
	}
	need := max(lead, deadNew)
	budget := uint64(r.PaddingRatio*float64(r.Stats.Bytes+(e-s))) + r.PaddingAllowance
	if need > 0 && r.Stats.Padding+need > budget {
		r.Stats.OverPadding++
		return 0, 0, false, nil
	}

	if !continuing {
		r.Break()
		if err := r.ForceBoundary(); err != nil {
			return 0, 0, false, err
		}
		r.run = true
		r.runPrevStart = r.chunkStart(ci)
		r.runNewStart = payloadPos
		r.lastIdx = ci - 1
		r.lastEnd = s
		r.Stats.Padding += s - r.chunkStart(ci)
	} else {
		r.Stats.Padding += s - r.lastEnd
	}
	for k := r.lastIdx + 1; k <= cj; k++ {
		size := r.prev.ends[k] - r.chunkStart(k)
		if err := r.InjectChunk(r.prev.digests[k], size); err != nil {
			return 0, 0, false, err
		}
		injected += size
		r.Stats.Chunks++
		r.Stats.ChunkBytes += size
	}
	if cj > r.lastIdx {
		r.lastIdx = cj
	}
	r.lastEnd = e
	r.Stats.Files++
	r.Stats.Bytes += e - s
	return r.runNewStart + (s - r.runPrevStart), injected, true, nil
}

// PreviousBackupTime asks the backup (writer) session which snapshot it
// treats as the previous one: the same snapshot /previous serves indexes
// from, kept locked by the server for the whole session. ok is false when
// there is none.
func (pbs *PBSClient) PreviousBackupTime() (t int64, ok bool, err error) {
	req, err := http.NewRequest("GET", pbs.BaseURL+"/previous_backup_time", nil)
	if err != nil {
		return 0, false, err
	}
	pbs.setAuth(req)
	resp, err := pbs.Client.Do(req)
	if err != nil {
		return 0, false, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, false, err
	}
	if resp.StatusCode != http.StatusOK {
		return 0, false, fmt.Errorf("previous_backup_time: HTTP %d: %s", resp.StatusCode, bytes.TrimSpace(body))
	}
	var r struct {
		Data *int64 `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return 0, false, fmt.Errorf("previous_backup_time: %w", err)
	}
	if r.Data == nil {
		return 0, false, nil
	}
	return *r.Data, true, nil
}

// LoadPreviousSplitArchive prepares metadata change detection for one
// archive of this backup (writer) session: it finds the previous snapshot,
// checks it holds metaName and payloadName encrypted the same way as this
// backup (reused chunks are not re-encrypted, so a different key or mode
// would produce a snapshot that cannot be restored), and lists the previous
// metadata stream through a separate reader session. payloadIndex is the
// previous payload index as downloaded through this session's /previous,
// which is also what makes its chunks usable here.
func (pbs *PBSClient) LoadPreviousSplitArchive(metaName, payloadName string, payloadIndex []byte) (*PreviousSplitArchive, int64, error) {
	prevTime, ok, err := pbs.PreviousBackupTime()
	if err != nil {
		return nil, 0, err
	}
	if !ok {
		return nil, 0, fmt.Errorf("no previous snapshot")
	}
	rc := &PBSClient{
		BaseURL:          pbs.BaseURL,
		CertFingerPrint:  pbs.CertFingerPrint,
		APIToken:         pbs.APIToken,
		Secret:           pbs.Secret,
		AuthID:           pbs.AuthID,
		Username:         pbs.Username,
		Password:         pbs.Password,
		Ticket:           pbs.Ticket,
		CSRFToken:        pbs.CSRFToken,
		Datastore:        pbs.Datastore,
		Namespace:        pbs.Namespace,
		Insecure:         pbs.Insecure,
		CompressionLevel: pbs.CompressionLevel,
		Crypt:            pbs.Crypt,
		Manifest:         BackupManifest{BackupID: pbs.Manifest.BackupID, BackupTime: prevTime},
	}
	rc.Connect(true, pbs.Manifest.BackupType)
	defer rc.Close()

	raw, err := rc.DownloadBlob("index.json.blob")
	if err != nil {
		return nil, prevTime, fmt.Errorf("previous manifest: %w", err)
	}
	var m BackupManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, prevTime, fmt.Errorf("previous manifest: %w", err)
	}
	want := pbs.defaultCryptMode()
	for _, name := range []string{metaName, payloadName} {
		found := false
		for _, f := range m.Files {
			if f.Filename != name {
				continue
			}
			found = true
			mode := f.CryptMode
			if mode == "" {
				mode = CryptModeNone
			}
			if mode != want {
				return nil, prevTime, fmt.Errorf("previous %s is crypt-mode %s, this backup is %s", name, mode, want)
			}
		}
		if !found {
			return nil, prevTime, fmt.Errorf("previous snapshot has no %s", name)
		}
	}
	if pbs.Crypt != nil {
		fp := pbs.Crypt.Fingerprint()
		if m.Unprotected.KeyFingerprint == nil || *m.Unprotected.KeyFingerprint != fp {
			return nil, prevTime, fmt.Errorf("previous snapshot was encrypted with a different key")
		}
	}

	// The metadata stream is read once, from start to end: a few chunks in
	// the cache are enough. With 64 (and 32 read ahead) the decoded chunks
	// took 260 MB for 2 million files (issue #180).
	ra, size, err := rc.NewDIDXReaderAt(metaName, prevMetaCacheChunks, nil)
	if err != nil {
		return nil, prevTime, fmt.Errorf("open previous %s: %w", metaName, err)
	}
	ra.SetPrefetchWindow(prevMetaCacheChunks / 2)
	reader, err := NewSplitMetadataReaderAt(ra, size)
	if err != nil {
		return nil, prevTime, fmt.Errorf("previous %s: %w", metaName, err)
	}
	prev, err := previousSplitArchiveOf(reader, payloadIndex)
	if err != nil {
		return nil, prevTime, fmt.Errorf("list previous %s: %w", metaName, err)
	}
	return prev, prevTime, nil
}

// prevMetaCacheChunks is how many chunks of the previous metadata stream
// LoadPreviousSplitArchive keeps decoded; half of them are read ahead.
const prevMetaCacheChunks = 16
