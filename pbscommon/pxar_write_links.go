package pbscommon

import (
	"encoding/binary"
	"fmt"
	"os"
)

// hardlinkTarget is the first name of a file with several links that is in
// the archive: its archive path and the position of its FILENAME record in
// the (metadata) stream.
type hardlinkTarget struct {
	path   string
	offset uint64
}

// writeHardlink writes a further name of an already archived file: FILENAME
// and a HARDLINK record holding the distance back to the first name's
// FILENAME record and that name's archive path (pxar src/encoder/mod.rs,
// add_hardlink; the path is relative to the archive root, as create.rs keeps
// it). There is no ENTRY: the first name carries the metadata.
func (a *PXARArchive) writeHardlink(basename string, t hardlinkTarget) (CatalogFile, error) {
	cur := a.pos + uint64(a.buffer.Len())
	if cur <= t.offset {
		return CatalogFile{}, fmt.Errorf("hard link %s: target offset %d not before %d", basename, t.offset, cur)
	}
	binary.Write(&a.buffer, binary.LittleEndian, &PXARFilenameEntry{
		hdr: PXAR_FILENAME,
		len: uint64(16) + uint64(len(basename)) + 1,
	})
	a.buffer.WriteString(basename)
	a.buffer.WriteByte(0)
	putRecordHeader(&a.buffer, PXAR_HARDLINK, 8+len(t.path)+1)
	putU64(&a.buffer, cur-t.offset)
	a.buffer.WriteString(t.path)
	a.buffer.WriteByte(0)
	if err := a.Flush(); err != nil {
		return CatalogFile{}, err
	}
	return CatalogFile{Name: basename, Kind: 'h'}, nil
}

// writeSpecial writes a FIFO, socket or device node: FILENAME, ENTRY and, for
// a device, a DEVICE record with its major and minor numbers (pxar
// src/encoder/mod.rs add_fifo, add_socket and add_device). Catalog kinds as
// pbs-datastore catalog.rs: p, s, b, c.
func (a *PXARArchive) writeSpecial(basename string, info os.FileInfo, kind uint64) (CatalogFile, error) {
	binary.Write(&a.buffer, binary.LittleEndian, &PXARFilenameEntry{
		hdr: PXAR_FILENAME,
		len: uint64(16) + uint64(len(basename)) + 1,
	})
	a.buffer.WriteString(basename)
	a.buffer.WriteByte(0)
	mode, uid, gid, secs, nanos := a.entryMetaFor(info, kind)
	writeEntryRecord(&a.buffer, mode, uid, gid, secs, nanos, nil)
	cat := byte('p')
	switch kind {
	case IFSOCK:
		cat = 's'
	case IFBLK, IFCHR:
		cat = 'b'
		if kind == IFCHR {
			cat = 'c'
		}
		major, minor := deviceNumbers(info)
		putRecordHeader(&a.buffer, PXAR_DEVICE, 16)
		putU64(&a.buffer, major)
		putU64(&a.buffer, minor)
	}
	if err := a.Flush(); err != nil {
		return CatalogFile{}, err
	}
	return CatalogFile{Name: basename, Kind: cat}, nil
}

// specialKind is the pxar file type of a FIFO, socket or device node, 0 for
// anything else.
func specialKind(m os.FileMode) uint64 {
	switch {
	case m&os.ModeNamedPipe != 0:
		return IFIFO
	case m&os.ModeSocket != 0:
		return IFSOCK
	case m&os.ModeDevice != 0 && m&os.ModeCharDevice != 0:
		return IFCHR
	case m&os.ModeDevice != 0:
		return IFBLK
	}
	return 0
}

// specialName names a FIFO, socket or device node's kind for messages.
func specialName(mode uint32) string {
	switch uint64(mode) & IFMT {
	case IFIFO:
		return "FIFO"
	case IFSOCK:
		return "Socket"
	case IFCHR:
		return "Character device"
	case IFBLK:
		return "Block device"
	}
	return "Special file"
}

// DevMajorMinor splits a Linux dev_t (glibc encoding) as pxar's
// Device::from_dev_t does (pxar src/format/mod.rs).
func DevMajorMinor(dev uint64) (major, minor uint64) {
	major = (dev>>8)&0x0000_0fff | (dev>>32)&0xffff_f000
	minor = dev&0x0000_00ff | (dev>>12)&0xffff_ff00
	return
}

// DevFromMajorMinor builds a Linux dev_t from major and minor, as pxar's
// Device::to_dev_t does.
func DevFromMajorMinor(major, minor uint64) uint64 {
	return (major&0x0000_0fff)<<8 | (major&0xffff_f000)<<32 | minor&0x0000_00ff | (minor&0xffff_ff00)<<12
}
