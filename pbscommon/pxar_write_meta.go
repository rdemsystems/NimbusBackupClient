package pbscommon

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
)

// writeEntryRecord writes an ENTRY record (mode, flags, uid, gid, mtime) and
// the entry's metadata records after it (pxar src/encoder/mod.rs,
// encode_metadata).
func writeEntryRecord(b *bytes.Buffer, mode uint64, uid, gid uint32, secs uint64, nanos uint32, meta *EntryMeta) {
	var flags uint64
	if meta != nil {
		flags = meta.Flags
	}
	binary.Write(b, binary.LittleEndian, &PXARFileEntry{
		hdr: PXAR_ENTRY, len: 56, mode: mode, flags: flags, uid: uid, gid: gid,
		mtime: MTime{secs: secs, nanos: nanos},
	})
	meta.appendRecords(b)
}

// entryDetails reads the details the archive records for path (see
// pxar_entrymeta.go). parentDir is the folder being walked. A detail that
// cannot be read is noted in the skipped list; the entry is archived with
// what could be read. Values too large for a pxar record are left out.
func (a *PXARArchive) entryDetails(path string, info os.FileInfo, parentDir string) *EntryMeta {
	m, err := collectEntryMeta(path, info, parentDir)
	if err != nil {
		var p *EntryMetaProblems
		if errors.As(err, &p) {
			for _, n := range p.Notes {
				a.SkippedFiles = append(a.SkippedFiles, fmt.Sprintf("Details partly recorded for %s: %s", path, n))
			}
		} else {
			a.SkippedFiles = append(a.SkippedFiles, fmt.Sprintf("Details not recorded for %s: %v", path, err))
		}
	}
	if m == nil {
		return nil
	}
	kept := m.Xattrs[:0]
	for _, x := range m.Xattrs {
		if len(x.Name)+1+len(x.Value) > maxXattrLen {
			a.SkippedFiles = append(a.SkippedFiles, fmt.Sprintf("Extended attribute %s of %s is too large for the archive, not recorded", x.Name, path))
			continue
		}
		kept = append(kept, x)
	}
	m.Xattrs = kept
	if len(m.FCaps) > maxXattrLen {
		m.FCaps = nil
	}
	if m.IsZero() {
		return nil
	}
	return m
}
