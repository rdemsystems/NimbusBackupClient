package pbscommon

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// ErrNotCatalog is returned by ParseCatalog when the buffer does not start with
// the pcat1 magic, i.e. it is not a Proxmox catalog stream.
var ErrNotCatalog = errors.New("not a pcat1 catalog (magic mismatch)")

// CatalogEntry is a single file or directory listed in a pcat1 catalog. Paths
// are archive-relative with forward slashes, matching PXARReader.ListEntries so
// the two listing paths are interchangeable.
type CatalogEntry struct {
	Path    string
	IsDir   bool
	Size    uint64
	ModTime int64

	// IsSymlink marks a symbolic link. The catalog records a link by name
	// only, so Size and ModTime are 0 and its target is not known here.
	IsSymlink bool
}

// Guards against malformed or hostile catalogs: bound recursion and total work.
const (
	catalogMaxDepth   = 4096
	catalogMaxEntries = 50_000_000
)

// catalogDirRef points at a child directory's table within the catalog.
type catalogDirRef struct {
	name  string
	start uint64
}

// catalogFileRef is a file entry read from a directory table, before its parent
// path is known.
type catalogFileRef struct {
	name  string
	size  uint64
	mtime uint64
	link  bool
}

// ParseCatalog decodes a fully-buffered pcat1 catalog stream into the flat list
// of every file and directory it contains (WalkCatalog, which keeps no list).
//
// Listing a snapshot this way fetches only the few MB of the catalog instead of
// re-reading the whole (potentially multi-hundred-GB) data archive.
func ParseCatalog(data []byte) ([]CatalogEntry, error) {
	entries := make([]CatalogEntry, 0, 256)
	err := WalkCatalog(bytes.NewReader(data), int64(len(data)), "", func(e CatalogEntry) error {
		entries = append(entries, e)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return entries, nil
}

// WalkCatalog hands every file and directory of a pcat1 catalog to fn, each
// directory followed by what is in it: its files, then its subdirectories one
// after the other. archive limits it to the archive of that name ("" = all of
// them). Only the names of the subdirectories still to visit are kept, so the
// memory it needs does not grow with the number of files. An error, also one of
// fn's, stops the walk: what fn was given before a damaged table is then not
// the whole catalog.
//
// ra holds the reconstructed contents of catalog.pcat1.didx (size bytes): an
// 8-byte magic, then per-directory tables written leaves-first, then a trailing
// table whose entries reference the archives' top directories, then an 8-byte
// little-endian pointer to that trailing table.
func WalkCatalog(ra io.ReaderAt, size int64, archive string, fn func(CatalogEntry) error) error {
	if size < 16 {
		return fmt.Errorf("catalog too short: %d bytes", size)
	}
	w := &catalogWalker{ra: ra, size: uint64(size), fn: fn}
	var fixed [8]byte
	if err := w.readFull(fixed[:], 0); err != nil {
		return err
	}
	if !bytes.Equal(fixed[:], catalog_magic) {
		return ErrNotCatalog
	}
	if err := w.readFull(fixed[:], w.size-8); err != nil {
		return err
	}
	rootPtr := binary.LittleEndian.Uint64(fixed[:])
	if rootPtr < 8 || rootPtr > w.size-8 {
		return fmt.Errorf("catalog root pointer %d out of range (len %d)", rootPtr, size)
	}

	// The trailing table holds one 'd' entry per archive in the snapshot: one
	// entry for a standalone (single-archive) catalog, matching the block
	// PXARArchive.WriteDir itself writes on a toplevel call, or several for a
	// shared multi-archive catalog written by WriteSharedCatalogRoot (see that
	// function's doc comment: "same encoding, N entries instead of 1"). A
	// hard `len(dirs) != 1` check here used to reject every real multi-archive
	// snapshot outright (falling back to a walk of a hardcoded archive name
	// that doesn't exist for a multi-folder job); any count >= 1 is accepted.
	files := 0
	dirs, err := w.table(rootPtr, func(catalogFileRef) error { files++; return nil })
	if err != nil {
		return fmt.Errorf("trailer table: %w", err)
	}
	if files != 0 || len(dirs) < 1 {
		return fmt.Errorf("catalog trailer malformed: %d dirs, %d files (expected at least 1 dir)", len(dirs), files)
	}

	// Each trailer dir's own name IS its archive's name (see WriteDir's
	// toplevel doc comment: it returns a.ArchiveName for exactly this
	// purpose). It is handed over as its own top-level directory entry, so
	// every archive in the snapshot gets a real, selectable wrapper node
	// instead of its contents unlabelled at the tree root. Callers that want a
	// human-readable name instead of the raw archive filename remap these
	// paths afterward (see resolveArchiveDisplayNames in gui/restore_inline.go).
	for _, d := range dirs {
		if archive != "" && d.name != archive {
			continue
		}
		w.n++
		if err := fn(CatalogEntry{Path: d.name, IsDir: true}); err != nil {
			return err
		}
		if err := w.dir(d.start, d.name, 0); err != nil {
			return err
		}
	}
	return nil
}

// catalogWalker reads a catalog's tables through a small window, whatever
// their size: the table of a folder holding a million files is tens of MB.
type catalogWalker struct {
	ra   io.ReaderAt
	size uint64
	fn   func(CatalogEntry) error
	n    int // entries handed over

	buf [8 << 10]byte
	at  uint64 // where buf starts in the catalog
	has uint64 // how much of buf is filled
}

// readFull reads len(p) bytes at pos, which must lie inside the catalog.
func (w *catalogWalker) readFull(p []byte, pos uint64) error {
	n, err := w.ra.ReadAt(p, int64(pos))
	if n == len(p) {
		return nil
	}
	if err == nil || err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return fmt.Errorf("reading the catalog at %d: %w", pos, err)
}

// fill moves the window to pos.
func (w *catalogWalker) fill(pos uint64) error {
	n := min(uint64(len(w.buf)), w.size-pos)
	w.at, w.has = pos, 0
	if err := w.readFull(w.buf[:n], pos); err != nil {
		return err
	}
	w.has = n
	return nil
}

// byteAt is the byte at pos, which must lie inside the catalog.
func (w *catalogWalker) byteAt(pos uint64) (byte, error) {
	if pos < w.at || pos >= w.at+w.has {
		if err := w.fill(pos); err != nil {
			return 0, err
		}
	}
	return w.buf[pos-w.at], nil
}

// text is the n bytes at pos, which must lie inside the catalog.
func (w *catalogWalker) text(pos, n uint64) (string, error) {
	if n == 0 {
		return "", nil
	}
	if pos < w.at || pos+n > w.at+w.has {
		if n > uint64(len(w.buf)) {
			p := make([]byte, n)
			err := w.readFull(p, pos)
			return string(p), err
		}
		if err := w.fill(pos); err != nil {
			return "", err
		}
	}
	return string(w.buf[pos-w.at : pos-w.at+n]), nil
}

// varint decodes one unsigned LEB128 value (the append_u64_7bit encoding the
// catalog writer uses) from [pos, end), returning the value and the offset just
// past it. Bounding reads to end keeps a truncated table from consuming bytes
// that belong to the next table or the trailing pointer.
func (w *catalogWalker) varint(pos, end uint64) (uint64, uint64, error) {
	end = min(end, w.size)
	var v uint64
	var shift uint
	for {
		if pos >= end {
			return 0, 0, fmt.Errorf("varint truncated at offset %d", pos)
		}
		b, err := w.byteAt(pos)
		if err != nil {
			return 0, 0, err
		}
		pos++
		// The 10th byte (shift 63) may only contribute bit 0; anything more
		// would silently truncate when shifted into the uint64.
		if shift == 63 && b&0x7f > 1 {
			return 0, 0, fmt.Errorf("varint overflows uint64 at offset %d", pos-1)
		}
		v |= uint64(b&0x7f) << shift
		if b&0x80 == 0 {
			break
		}
		shift += 7
		if shift >= 64 {
			return 0, 0, fmt.Errorf("varint overflows uint64 at offset %d", pos)
		}
	}
	return v, pos, nil
}

// table reads the directory table whose length prefix begins at start, hands
// its files to onFile and returns its subdirectory references. Child directory
// offsets are stored relative to start and point backwards (children are
// written before their parent), which the caller relies on to guarantee
// termination.
func (w *catalogWalker) table(start uint64, onFile func(catalogFileRef) error) ([]catalogDirRef, error) {
	// The length prefix itself is not table-bounded yet, so read it against the
	// whole catalog; everything after is bounded to this table's [pos, end).
	tableLen, pos, err := w.varint(start, w.size)
	if err != nil {
		return nil, err
	}
	end := pos + tableLen
	// Bound to the region before the trailing 8-byte root pointer so a table can
	// never overlap (and thus alias) the root pointer. size >= 16 is checked by
	// WalkCatalog, so size-8 cannot underflow here.
	if end < pos || end > w.size-8 {
		return nil, fmt.Errorf("table at %d overruns buffer (len %d)", start, tableLen)
	}

	count, pos, err := w.varint(pos, end)
	if err != nil {
		return nil, err
	}

	// Do NOT preallocate by count: count is read from the (possibly hostile)
	// stream, so a huge value would panic make before the per-entry bounds
	// checks below ever run. append grows the slice safely instead.
	var dirs []catalogDirRef
	for i := uint64(0); i < count; i++ {
		if pos >= end {
			return nil, fmt.Errorf("table at %d: ran out of bytes after %d/%d entries", start, i, count)
		}
		typ, err := w.byteAt(pos)
		if err != nil {
			return nil, err
		}
		pos++

		nameLen, np, err := w.varint(pos, end)
		if err != nil {
			return nil, err
		}
		pos = np
		if pos+nameLen > end || pos+nameLen < pos {
			return nil, fmt.Errorf("table at %d: name length %d overruns table", start, nameLen)
		}
		name, err := w.text(pos, nameLen)
		if err != nil {
			return nil, err
		}
		pos += nameLen

		switch typ {
		case 'd':
			delta, np, err := w.varint(pos, end)
			if err != nil {
				return nil, err
			}
			pos = np
			if delta > start {
				return nil, fmt.Errorf("dir %q backward offset %d underflows table start %d", name, delta, start)
			}
			dirs = append(dirs, catalogDirRef{name: name, start: start - delta})
		case 'f':
			size, np, err := w.varint(pos, end)
			if err != nil {
				return nil, err
			}
			mtime, np, err := w.varint(np, end)
			if err != nil {
				return nil, err
			}
			pos = np
			if err := onFile(catalogFileRef{name: name, size: size, mtime: mtime}); err != nil {
				return nil, err
			}
		case 'l', 'h', 'b', 'c', 'p', 's':
			// Symlink, hardlink, block/char device, fifo, socket: recorded by
			// name only. Listed as zero-size entries, a symlink marked as one.
			if err := onFile(catalogFileRef{name: name, link: typ == 'l'}); err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("table at %d: unknown entry type %q", start, typ)
		}
	}
	if pos != end {
		return nil, fmt.Errorf("table at %d: %d trailing bytes after %d entries", start, end-pos, count)
	}
	return dirs, nil
}

// emit hands one entry over, up to the limit.
func (w *catalogWalker) emit(e CatalogEntry) error {
	if w.n >= catalogMaxEntries {
		return fmt.Errorf("catalog exceeds %d entries", catalogMaxEntries)
	}
	w.n++
	return w.fn(e)
}

// dir recursively hands over the entries of the directory whose table starts
// at start, prefixing each with the directory's archive-relative path.
func (w *catalogWalker) dir(start uint64, prefix string, depth int) error {
	if depth > catalogMaxDepth {
		return fmt.Errorf("catalog nesting exceeds %d levels", catalogMaxDepth)
	}
	dirs, err := w.table(start, func(f catalogFileRef) error {
		return w.emit(CatalogEntry{
			Path:      joinArchivePath(prefix, f.name),
			Size:      f.size,
			ModTime:   int64(f.mtime),
			IsSymlink: f.link,
		})
	})
	if err != nil {
		return err
	}
	for _, d := range dirs {
		// Children are written before their parents, so a child table must start
		// strictly before this one. Anything else is a malformed back-reference
		// that could otherwise loop forever.
		if d.start >= start {
			return fmt.Errorf("catalog dir %q at %d does not precede parent at %d", d.name, d.start, start)
		}
		p := joinArchivePath(prefix, d.name)
		if err := w.emit(CatalogEntry{Path: p, IsDir: true}); err != nil {
			return err
		}
		if err := w.dir(d.start, p, depth+1); err != nil {
			return err
		}
	}
	return nil
}
