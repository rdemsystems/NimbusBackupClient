package pbscommon

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
)

// The list of what a restore wrote, kept on disk once it is long.
//
// A restore keeps a record of every file and folder it writes until its last
// pass (the folders' times and modes, the recorded details, the attributes),
// which for millions of files took gigabytes (issue #180: 3.2 GB for two
// million). Past ExtractedSpillAt records an ExtractedList writes them to a
// temporary file (spill_file.go) as they come, in the order written, and the
// later passes read them back in that order: only the record at hand is in
// memory. A small restore keeps its records in memory as before.

// ExtractedSpillAt is how many records an ExtractedList keeps in memory before
// it moves them to disk. Tests set it lower.
var ExtractedSpillAt = 100000

// RestoredFiles is a list of what a restore wrote, read in order: a
// FileSlice, an ExtractedList, or several of them in turn (RestoredSet).
type RestoredFiles interface {
	// Len is the number of records.
	Len() int
	// Each calls fn with each record and its position in the list, in order,
	// until fn returns false. f is valid only during the call and must not be
	// changed (ExtractedList.Set changes a record). The error is one reading
	// the records back from disk.
	Each(fn func(i int, f *PXARExtractedFile) bool) error
}

// FileSlice is a list of records held in memory.
type FileSlice []PXARExtractedFile

// Len is the number of records.
func (s FileSlice) Len() int { return len(s) }

// Each calls fn with each record in turn.
func (s FileSlice) Each(fn func(i int, f *PXARExtractedFile) bool) error {
	for i := range s {
		if !fn(i, &s[i]) {
			break
		}
	}
	return nil
}

// RestoredSet is several lists read one after the other (the archives of one
// restore), numbered as one list.
type RestoredSet []RestoredFiles

// Len is the number of records of all the lists.
func (s RestoredSet) Len() int {
	n := 0
	for _, l := range s {
		if l != nil {
			n += l.Len()
		}
	}
	return n
}

// Each calls fn with each record of each list in turn.
func (s RestoredSet) Each(fn func(i int, f *PXARExtractedFile) bool) error {
	base := 0
	for _, l := range s {
		if l == nil {
			continue
		}
		stop := false
		err := l.Each(func(i int, f *PXARExtractedFile) bool {
			if !fn(base+i, f) {
				stop = true
				return false
			}
			return true
		})
		if err != nil || stop {
			return err
		}
		base += l.Len()
	}
	return nil
}

// ExtractedList is the list of what one extraction wrote, in memory while it is
// short and in a temporary file past ExtractedSpillAt records. Append adds to
// it; it is read with Each. Close frees the file. Not safe for use by several
// goroutines at once.
type ExtractedList struct {
	mem  []PXARExtractedFile
	disk *spillFile
	n    int
	// err is the first failure to write a record to disk: the list cannot be
	// read back whole, and Each returns it.
	err error
	// patch holds the records changed (Set) after they were written to disk.
	patch map[int]PXARExtractedFile
	buf   []byte
	// relocks holds the folders whose protective flags the extraction
	// cleared to write into them, with what it cleared (settleFlagUnlocks),
	// until RelockFolderFlags or Close puts them back. Never on disk.
	relocks map[string]uint64
	// flags says which files have the attributes the archive records already.
	flags flagMarks
	// guard is the place guard of the extraction that wrote the list
	// (SetPlaceGuard), asked again by the passes after it (placeGuardOf).
	guard func(fullPath string) string
}

// WithPlaceGuard gives files the place guard of the restore that wrote them
// (PXARReader.SetPlaceGuard, RestoreNames.SetPlaceGuard): the passes after
// the extraction (folder modes and times, recorded details, attributes) ask
// it about each file and folder right before they change it, and leave out
// one it refuses, with the reason in their notes or log. A folder swapped for
// a link to another place while the restore ran is so not changed through
// it. A list the reader made has its guard already. nil guard: files as they
// are.
func WithPlaceGuard(files RestoredFiles, guard func(fullPath string) string) RestoredFiles {
	if guard == nil || files == nil {
		return files
	}
	switch l := files.(type) {
	case *ExtractedList:
		if l != nil {
			l.guard = guard
		}
		return l
	case RestoredSet:
		out := make(RestoredSet, len(l))
		for i, f := range l {
			out[i] = WithPlaceGuard(f, guard)
		}
		return out
	}
	return guardedFiles{files, guard}
}

// guardedFiles is a list of files with the place guard of its restore
// (WithPlaceGuard), for a list that has no place of its own for it.
type guardedFiles struct {
	RestoredFiles
	guard func(fullPath string) string
}

// placeGuardOf is the place guard of files (WithPlaceGuard), nil when it has
// none.
func placeGuardOf(files RestoredFiles) func(fullPath string) string {
	switch l := files.(type) {
	case *ExtractedList:
		if l != nil {
			return l.guard
		}
	case guardedFiles:
		return l.guard
	case RestoredSet:
		for _, f := range l {
			if g := placeGuardOf(f); g != nil {
				return g
			}
		}
	}
	return nil
}

// PlaceGuardOf is placeGuardOf, for the passes of the app's own restore.
func PlaceGuardOf(files RestoredFiles) func(fullPath string) string { return placeGuardOf(files) }

// guardAsk asks guard (placeGuardOf) about fullPath: "" when there is no
// guard or it lets the file or folder be changed.
func guardAsk(guard func(string) string, fullPath string) string {
	if guard == nil {
		return ""
	}
	return guard(fullPath)
}

// NewExtractedList returns an empty list.
func NewExtractedList() *ExtractedList {
	return &ExtractedList{mem: make([]PXARExtractedFile, 0, 64)}
}

// Len is the number of records; a nil list has none.
func (l *ExtractedList) Len() int {
	if l == nil {
		return 0
	}
	return l.n
}

// OnDisk reports whether the records are in a temporary file.
func (l *ExtractedList) OnDisk() bool { return l != nil && l.disk != nil }

// Err is the first failure to keep a record, nil when there was none.
func (l *ExtractedList) Err() error {
	if l == nil {
		return nil
	}
	return l.err
}

// Append adds a record at the end.
func (l *ExtractedList) Append(f PXARExtractedFile) {
	l.n++
	if l.disk == nil {
		l.mem = append(l.mem, f)
		if len(l.mem) > ExtractedSpillAt {
			l.spill()
		}
		return
	}
	l.writeRecord(&f)
}

// spill moves the records to a new temporary file. When none can be made
// (no room, no temporary folder) they stay in memory.
func (l *ExtractedList) spill() {
	d, err := newSpillFile()
	if err != nil {
		return
	}
	l.disk = d
	for i := range l.mem {
		l.writeRecord(&l.mem[i])
	}
	l.mem = nil
}

func (l *ExtractedList) writeRecord(f *PXARExtractedFile) {
	if l.err != nil {
		return
	}
	var err error
	l.buf, err = appendExtractedRecord(l.buf[:0], f)
	if err == nil {
		_, err = l.disk.write(l.buf)
	}
	if err != nil {
		l.err = fmt.Errorf("the list of restored files could not be kept on disk: %w", err)
	}
}

// Set replaces record i.
func (l *ExtractedList) Set(i int, f PXARExtractedFile) {
	if i < 0 || i >= l.n {
		return
	}
	if l.disk == nil {
		l.mem[i] = f
		return
	}
	if l.patch == nil {
		l.patch = map[int]PXARExtractedFile{}
	}
	l.patch[i] = f
}

// Each calls fn with each record in order (see RestoredFiles).
func (l *ExtractedList) Each(fn func(i int, f *PXARExtractedFile) bool) error {
	if l == nil {
		return nil
	}
	if l.disk == nil {
		return FileSlice(l.mem).Each(fn)
	}
	if l.err != nil {
		return l.err
	}
	if err := l.disk.flush(); err != nil {
		l.err = fmt.Errorf("the list of restored files could not be kept on disk: %w", err)
		return l.err
	}
	r := bufio.NewReaderSize(l.disk.section(), 256<<10)
	var body []byte
	for i := 0; i < l.n; i++ {
		var f PXARExtractedFile
		var err error
		if body, err = readExtractedRecord(r, body, &f); err != nil {
			return fmt.Errorf("the list of restored files could not be read back (record %d of %d): %w", i+1, l.n, err)
		}
		if p, ok := l.patch[i]; ok {
			f = p
		}
		if !fn(i, &f) {
			break
		}
	}
	return nil
}

// Slice returns the records as a slice: the list's own while it is in memory,
// otherwise a copy read from disk.
func (l *ExtractedList) Slice() ([]PXARExtractedFile, error) {
	if l.disk == nil {
		return l.mem, nil
	}
	out := make([]PXARExtractedFile, 0, l.n)
	err := l.Each(func(_ int, f *PXARExtractedFile) bool {
		out = append(out, *f)
		return true
	})
	return out, err
}

// Reset empties the list for a new start (an extraction that starts over).
func (l *ExtractedList) Reset() {
	l.n, l.err, l.patch, l.flags = 0, nil, nil, flagMarks{}
	l.mem = l.mem[:0]
	if l.disk != nil {
		if err := l.disk.truncate(); err != nil {
			l.err = fmt.Errorf("the list of restored files could not be kept on disk: %w", err)
		}
	}
}

// Close frees the list and its temporary file. A closed list is empty. A
// folder whose protective flags the extraction cleared and that the restore
// has not given back yet (a restore stopped before its last pass) gets them
// back here.
func (l *ExtractedList) Close() error {
	if l == nil {
		return nil
	}
	l.relockFolders()
	err := l.disk.close()
	l.disk, l.mem, l.patch, l.n, l.flags = nil, nil, nil, 0, flagMarks{}
	return err
}

// The form of a record on disk: its length, then the bits of its flags and
// what they say is there, the paths and numbers, and the rare details (Meta,
// Ext) as JSON, which keeps the difference between nil and empty.

const (
	recModTimeSet = 1 << iota
	recIsDir
	recSkipped
	recExpected
	recKeepOwnTime
	recExisted
	recTimesOnly
	recUnlocked
	recFixedPerms
	recOptXattrs
	recOptAttributes
	recOptNoACLs
	recOptNoPlainXattrs
	recMeta
	recExt
	recKeepACLMode
	recSynoClosed
)

func appendExtractedRecord(dst []byte, f *PXARExtractedFile) ([]byte, error) {
	var bits uint64
	set := func(on bool, bit uint64) {
		if on {
			bits |= bit
		}
	}
	set(f.ModTimeSet, recModTimeSet)
	set(f.IsDir, recIsDir)
	set(f.Skipped, recSkipped)
	set(f.Expected, recExpected)
	set(f.KeepOwnTime, recKeepOwnTime)
	set(f.Existed, recExisted)
	set(f.TimesOnly, recTimesOnly)
	set(f.Unlocked, recUnlocked)
	set(f.FixedPerms, recFixedPerms)
	set(f.MetaOpts.Xattrs, recOptXattrs)
	set(f.MetaOpts.Attributes, recOptAttributes)
	set(f.MetaOpts.NoACLs, recOptNoACLs)
	set(f.MetaOpts.NoPlainXattrs, recOptNoPlainXattrs)
	set(f.Meta != nil, recMeta)
	set(f.Ext != nil, recExt)
	set(f.KeepACLMode, recKeepACLMode)
	set(f.SynoClosed, recSynoClosed)

	body := make([]byte, 0, 64+len(f.Path)+len(f.ArchivePath))
	body = binary.AppendUvarint(body, bits)
	body = appendString(body, f.Path)
	body = appendString(body, f.ArchivePath)
	body = binary.AppendUvarint(body, f.Size)
	body = binary.AppendVarint(body, f.ModTime)
	body = binary.AppendUvarint(body, uint64(f.Mode))
	body = binary.AppendUvarint(body, uint64(f.RawMode))
	body = binary.AppendUvarint(body, uint64(f.UID))
	body = binary.AppendUvarint(body, uint64(f.GID))
	body = binary.AppendUvarint(body, uint64(f.ModNanos))
	body = binary.AppendUvarint(body, uint64(f.PrevMode))
	if f.Meta != nil {
		b, err := json.Marshal(f.Meta)
		if err != nil {
			return dst, err
		}
		body = appendString(body, string(b))
	}
	if f.Ext != nil {
		b, err := json.Marshal(f.Ext)
		if err != nil {
			return dst, err
		}
		body = appendString(body, string(b))
	}
	dst = binary.AppendUvarint(dst, uint64(len(body)))
	return append(dst, body...), nil
}

func appendString(dst []byte, s string) []byte {
	dst = binary.AppendUvarint(dst, uint64(len(s)))
	return append(dst, s...)
}

var errBadRecord = errors.New("damaged record")

// readExtractedRecord reads the next record from r into f, using body for its
// bytes (returned for the next call).
func readExtractedRecord(r *bufio.Reader, body []byte, f *PXARExtractedFile) ([]byte, error) {
	n, err := binary.ReadUvarint(r)
	if err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return body, err
	}
	if n > 1<<30 {
		return body, errBadRecord
	}
	if uint64(cap(body)) < n {
		body = make([]byte, n)
	}
	body = body[:n]
	if _, err := io.ReadFull(r, body); err != nil {
		return body, err
	}
	d := recordDecoder{b: body}
	bits := d.uvarint()
	f.Path = d.str()
	f.ArchivePath = d.str()
	f.Size = d.uvarint()
	f.ModTime = d.varint()
	f.Mode = os.FileMode(d.uvarint())
	f.RawMode = uint32(d.uvarint())
	f.UID = uint32(d.uvarint())
	f.GID = uint32(d.uvarint())
	f.ModNanos = uint32(d.uvarint())
	f.PrevMode = os.FileMode(d.uvarint())
	has := func(bit uint64) bool { return bits&bit != 0 }
	f.ModTimeSet = has(recModTimeSet)
	f.IsDir = has(recIsDir)
	f.Skipped = has(recSkipped)
	f.Expected = has(recExpected)
	f.KeepOwnTime = has(recKeepOwnTime)
	f.Existed = has(recExisted)
	f.TimesOnly = has(recTimesOnly)
	f.Unlocked = has(recUnlocked)
	f.FixedPerms = has(recFixedPerms)
	f.KeepACLMode = has(recKeepACLMode)
	f.SynoClosed = has(recSynoClosed)
	f.MetaOpts = EntryMetaOptions{Xattrs: has(recOptXattrs), Attributes: has(recOptAttributes),
		NoACLs: has(recOptNoACLs), NoPlainXattrs: has(recOptNoPlainXattrs)}
	if has(recMeta) {
		f.Meta = &EntryMeta{}
		if err := json.Unmarshal(d.bytes(), f.Meta); err != nil {
			return body, err
		}
	}
	if has(recExt) {
		f.Ext = &PXARFileExtras{}
		if err := json.Unmarshal(d.bytes(), f.Ext); err != nil {
			return body, err
		}
	}
	if d.bad {
		return body, errBadRecord
	}
	return body, nil
}

// recordDecoder reads the fields of a record; bad is set when one runs past
// its end.
type recordDecoder struct {
	b   []byte
	bad bool
}

func (d *recordDecoder) uvarint() uint64 {
	v, n := binary.Uvarint(d.b)
	if n <= 0 {
		d.bad = true
		return 0
	}
	d.b = d.b[n:]
	return v
}

func (d *recordDecoder) varint() int64 {
	v, n := binary.Varint(d.b)
	if n <= 0 {
		d.bad = true
		return 0
	}
	d.b = d.b[n:]
	return v
}

func (d *recordDecoder) bytes() []byte {
	n := d.uvarint()
	if d.bad || n > uint64(len(d.b)) {
		d.bad = true
		return []byte("null")
	}
	v := d.b[:n]
	d.b = d.b[n:]
	return v
}

func (d *recordDecoder) str() string { return string(d.bytes()) }
