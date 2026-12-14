package pbscommon

import (
	"bytes"
	"fmt"
	"io"
)

// Reading a snapshot's catalog without keeping it in memory.
//
// A folder or pattern restored from a snapshot of 5 million files needed
// 2.6 GB before its first file was written (issue #180): the catalog (260 MB)
// was read into one buffer and decoded into a list of every file, for a
// selection that is often a handful of paths. It is now read once, in order,
// into a temporary file (spill_file.go) and walked there.

// CatalogIndexName is the archive a snapshot's catalog is stored as.
const CatalogIndexName = "catalog.pcat1.didx"

// CatalogSpillAt is the size in bytes up to which a catalog is kept in memory
// while it is walked.
var CatalogSpillAt int64 = 16 << 20

// catalogCopyChunks is how many of its chunks are held while the catalog is
// read in order.
const catalogCopyChunks = 16

// WalkSnapshotCatalog is WalkCatalog on the catalog of the snapshot the reader
// session is open on.
func (pbs *PBSClient) WalkSnapshotCatalog(archive string, fn func(CatalogEntry) error) error {
	ra, size, err := pbs.NewDIDXReaderAt(CatalogIndexName, catalogCopyChunks, nil)
	if err != nil {
		return fmt.Errorf("reading the catalog: %w", err)
	}
	local, done, err := localCatalog(ra, size)
	ra.DropCache()
	if err != nil {
		return fmt.Errorf("reading the catalog: %w", err)
	}
	defer done()
	return WalkCatalog(local, size, archive, fn)
}

// localCatalog copies a catalog to where it can be read in any order: memory
// when it is small, else a temporary file, which done frees. Without room for
// a temporary file it goes to memory whatever its size.
func localCatalog(src io.ReaderAt, size int64) (local io.ReaderAt, done func(), err error) {
	if size > CatalogSpillAt {
		if f, ferr := newSpillFile(); ferr == nil {
			werr, rerr := copyToSpill(f, src, size)
			if werr == nil && rerr == nil {
				return f.section(), func() { _ = f.close() }, nil
			}
			_ = f.close()
			if rerr != nil {
				return nil, nil, rerr
			}
		}
	}
	buf := make([]byte, size)
	if err := readCatalogAt(src, buf, 0); err != nil {
		return nil, nil, err
	}
	return bytes.NewReader(buf), func() {}, nil
}

// copyToSpill copies size bytes of src to f: werr is the temporary file's
// error, rerr the source's.
func copyToSpill(f *spillFile, src io.ReaderAt, size int64) (werr, rerr error) {
	buf := make([]byte, 1<<20)
	for off := int64(0); off < size; {
		p := buf[:min(int64(len(buf)), size-off)]
		if rerr = readCatalogAt(src, p, off); rerr != nil {
			return nil, rerr
		}
		if _, werr = f.write(p); werr != nil {
			return werr, nil
		}
		off += int64(len(p))
	}
	return f.flush(), nil
}

// readCatalogAt fills p from off.
func readCatalogAt(src io.ReaderAt, p []byte, off int64) error {
	n, err := src.ReadAt(p, off)
	if n == len(p) {
		return nil
	}
	if err == nil || err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}
