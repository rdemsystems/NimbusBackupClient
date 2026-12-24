//go:build windows

package pbscommon

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modntdll          = windows.NewLazySystemDLL("ntdll.dll")
	procNtQueryEaFile = modntdll.NewProc("NtQueryEaFile")
	procNtSetEaFile   = modntdll.NewProc("NtSetEaFile")
)

// eaBufferSize holds the largest EA set NTFS allows on a file (64 KiB) with
// room for the entry headers.
const eaBufferSize = 72 * 1024

// readStreamsAndEAs lists the alternate data streams and NTFS extended
// attributes of path (a file or a folder), with the streams' content as far as
// budget allows (budget is decreased by what is recorded). One handle is
// opened, without access to the file's data, so files open in other programs
// are read too. Errors opening the file are returned; a stream that cannot be
// read is recorded as skipped.
func readStreamsAndEAs(path string, budget *int64) ([]StreamEntry, []EAEntry, error) {
	return readStreamsAndEAsP(path, budget, nil)
}

// readStreamsAndEAsP is readStreamsAndEAs with the streams too large for the
// details file noted in pend (see streamsAndEAsOf).
func readStreamsAndEAsP(path string, budget *int64, pend *[]PendingStream) ([]StreamEntry, []EAEntry, error) {
	p, err := windows.UTF16PtrFromString(APIPath(path))
	if err != nil {
		return nil, nil, err
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_EA|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, nil, err
	}
	defer windows.CloseHandle(h)
	streams, eas := streamsAndEAsOf(h, false, path, budget, pend)
	return streams, eas, nil
}

// openMetaHandle opens path for its security descriptor, attributes, stream
// list and extended attributes, without access to its data (so files open in
// other programs open too). With sacl the handle can also read the audit list
// (needs SeSecurityPrivilege switched on). The caller closes the handle.
func openMetaHandle(path string, sacl bool) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(APIPath(path))
	if err != nil {
		return 0, err
	}
	access := uint32(windows.READ_CONTROL | windows.FILE_READ_EA | windows.FILE_READ_ATTRIBUTES | windows.SYNCHRONIZE)
	if sacl {
		access |= windows.ACCESS_SYSTEM_SECURITY
	}
	return windows.CreateFile(p, access,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
}

// streamsAndEAsOf lists the streams (reading their content from path as far
// as budget allows) and extended attributes of an open file.
//
// A stream that is too large for the details file (over MaxStreamBytes, or past
// budget) is noted in pend, for the backup to store (StoreStreams); with pend
// nil it is recorded by name only, as before the stream store existed.
//
// A stream past the budget but no larger than MaxStreamBytes is read here
// already, while the file's records are in the cache, and noted in pend with
// its content (PendingStream.data) for the collector to keep in its temporary
// file: StoreStreams then needs no second open of the file. Opening each of
// them again after the walk was the slow part of a large backup (issue #180:
// 437,351 streams took 19 minutes, one disk seek each, as the walk of 16 TB had
// long pushed those records out of the cache). One that cannot be read now is
// read again then, as before.
//
// With file set (h is a file, not a folder) each stream is opened relative to
// h (readStreamOf), without Windows going through the whole path again.
func streamsAndEAsOf(h windows.Handle, file bool, path string, budget *int64, pend *[]PendingStream) ([]StreamEntry, []EAEntry) {
	var streams []StreamEntry
	var early []earlyStream // one for each stream, when one was read early
	for _, s := range streamNames(h) {
		e := StreamEntry{Name: s.name, Size: s.size}
		switch {
		case s.size > MaxStreamBytes || s.size > *budget:
			if pend != nil {
				e.pending = true
				if s.size <= MaxStreamBytes {
					if data, rerr := readStreamOf(h, file, path, s.name); rerr == nil && len(data) <= MaxStreamBytes {
						if early == nil {
							early = make([]earlyStream, len(streams), len(streams)+4)
						}
						early = append(early, earlyStream{data, true})
					}
				}
			} else if s.size > MaxStreamBytes {
				e.Skipped = fmt.Sprintf("larger than %d MiB", MaxStreamBytes>>20)
			} else {
				e.Skipped = "too much stream data in this backup"
			}
		default:
			data, rerr := readStreamOf(h, file, path, s.name)
			if rerr != nil {
				e.Skipped = rerr.Error()
			} else {
				e.Data = data
				*budget -= int64(len(data))
			}
		}
		streams = append(streams, e)
		if early != nil && len(early) < len(streams) {
			early = append(early, earlyStream{})
		}
	}
	if pend != nil {
		// The slice is final now, so the pointers stay valid.
		for i := range streams {
			if streams[i].pending {
				p := PendingStream{Entry: &streams[i], Path: path + ":" + streams[i].Name}
				if i < len(early) && early[i].ok {
					p.data, p.early = early[i].data, true
				}
				*pend = append(*pend, p)
			}
		}
	}
	return streams, queryEAs(h)
}

// earlyStream is the content of a pending stream read during the walk.
type earlyStream struct {
	data []byte
	ok   bool
}

// openStreamSource opens a stream ("file:name") to be stored, with backup
// rights when they are on.
func openStreamSource(path string) (io.ReadCloser, error) { return openPlain(OSPath(path)) }

// ReadStreamsAndEAs lists a file's alternate data streams (with content, up
// to MaxStreamBytes each) and extended attributes, as a backup records them.
func ReadStreamsAndEAs(path string) ([]StreamEntry, []EAEntry, error) {
	budget := int64(MaxStreamBytesTotal)
	return readStreamsAndEAs(OSPath(path), &budget)
}

type streamName struct {
	name string
	size int64
}

// streamNames returns the named $DATA streams of an open file (not the
// unnamed main stream), from FILE_STREAM_INFO.
func streamNames(h windows.Handle) []streamName {
	buf := alignedBuffer(4096)
	for {
		err := windows.GetFileInformationByHandleEx(h, windows.FileStreamInfo, &buf[0], uint32(len(buf)))
		if err == nil {
			break
		}
		if errors.Is(err, windows.ERROR_MORE_DATA) && len(buf) < 1<<20 {
			buf = alignedBuffer(len(buf) * 4)
			continue
		}
		return nil // ERROR_HANDLE_EOF: no streams at all (a folder), or a file system without them
	}
	var out []streamName
	for off := 0; off+24 <= len(buf); {
		next := binary.LittleEndian.Uint32(buf[off:])
		nameLen := int(binary.LittleEndian.Uint32(buf[off+4:]))
		size := int64(binary.LittleEndian.Uint64(buf[off+8:]))
		if off+24+nameLen > len(buf) {
			break
		}
		u := make([]uint16, nameLen/2)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(buf[off+24+2*i:])
		}
		full := string(utf16.Decode(u)) // ":Zone.Identifier:$DATA"; "::$DATA" is the main stream
		if name, ok := strings.CutSuffix(strings.TrimPrefix(full, ":"), ":$DATA"); ok && name != "" {
			out = append(out, streamName{name, size})
		}
		if next == 0 {
			break
		}
		off += int(next)
	}
	return out
}

// alignedBuffer returns a zeroed n-byte buffer aligned to 8 bytes. The
// stream and EA information structures hold 64-bit fields, and Windows fails
// the call with ERROR_NOACCESS ("Invalid access to memory location") when a
// buffer is not aligned; a []byte from make has no such guarantee.
func alignedBuffer(n int) []byte {
	words := make([]uint64, (n+7)/8)
	return unsafe.Slice((*byte)(unsafe.Pointer(&words[0])), n)
}

// readStreamOf reads the stream name of the file at path, open as h. With file
// set the stream is opened relative to h, the way a backup program reads
// streams (NtCreateFile with the file's handle as the root and ":name" as the
// name), which spares Windows looking up every folder of the path again; when
// that does not work it is opened by its path, as before.
func readStreamOf(h windows.Handle, file bool, path, name string) ([]byte, error) {
	if file {
		if data, err := readStreamRelative(h, name); err == nil {
			return data, nil
		}
	}
	return readStream(path + ":" + name)
}

// readStreamRelative reads the stream name of the file open as h, opened
// relative to h, with backup rights when they are on (as openPlain).
func readStreamRelative(h windows.Handle, name string) ([]byte, error) {
	us, err := windows.NewNTUnicodeString(":" + name)
	if err != nil {
		return nil, err
	}
	oa := windows.OBJECT_ATTRIBUTES{RootDirectory: h, ObjectName: us}
	oa.Length = uint32(unsafe.Sizeof(oa))
	opts := uint32(windows.FILE_SYNCHRONOUS_IO_NONALERT | windows.FILE_NON_DIRECTORY_FILE)
	if BackupPrivilegeActive() {
		opts |= windows.FILE_OPEN_FOR_BACKUP_INTENT
	}
	var sh windows.Handle
	var iosb windows.IO_STATUS_BLOCK
	if err := windows.NtCreateFile(&sh, windows.GENERIC_READ|windows.SYNCHRONIZE, &oa, &iosb, nil, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_OPEN, opts, 0, 0); err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(sh), name)
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, MaxStreamBytes+1))
}

// readStream reads one alternate data stream ("path:name").
func readStream(streamPath string) ([]byte, error) {
	f, err := openPlain(streamPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, MaxStreamBytes+1))
}

// queryEAs returns the extended attributes of an open file, leaving out the
// $KERNEL.* ones that only Windows itself may set.
func queryEAs(h windows.Handle) []EAEntry {
	if procNtQueryEaFile.Find() != nil {
		return nil
	}
	buf := alignedBuffer(eaBufferSize)
	var iosb windows.IO_STATUS_BLOCK
	r, _, _ := procNtQueryEaFile.Call(uintptr(h), uintptr(unsafe.Pointer(&iosb)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)),
		0, 0, 0, 0, 1)
	if r != 0 { // STATUS_NO_EAS_ON_FILE, or a file system without EAs
		return nil
	}
	var out []EAEntry
	for off := 0; off+8 <= len(buf); {
		next := binary.LittleEndian.Uint32(buf[off:])
		flags := buf[off+4]
		nameLen := int(buf[off+5])
		valLen := int(binary.LittleEndian.Uint16(buf[off+6:]))
		if off+8+nameLen+1+valLen > len(buf) {
			break
		}
		name := string(buf[off+8 : off+8+nameLen])
		val := append([]byte(nil), buf[off+8+nameLen+1:off+8+nameLen+1+valLen]...)
		if !strings.HasPrefix(strings.ToUpper(name), "$KERNEL.") {
			out = append(out, EAEntry{Name: name, Flags: flags, Value: val})
		}
		if next == 0 {
			break
		}
		off += int(next)
	}
	return out
}

// WriteStreamsAndEAs puts recorded alternate data streams and extended
// attributes back on path (a restored file or folder). Streams recorded
// without content (Skipped set) are not written and are counted in skipped. Writing a
// stream changes the file's modification time; the caller sets it again.
func WriteStreamsAndEAs(path string, streams []StreamEntry, eas []EAEntry) (written, skipped int, err error) {
	return WriteStreamsAndEAsFrom(path, streams, eas, nil)
}

// WriteStreamsAndEAsFrom is WriteStreamsAndEAs for streams that may be held in
// a stream store: open gives the store by name.
func WriteStreamsAndEAsFrom(path string, streams []StreamEntry, eas []EAEntry, open func(string) (io.ReaderAt, error)) (written, skipped int, err error) {
	path = OSPath(path) // a name Windows takes for a device (com1, nul.txt)
	for _, s := range streams {
		if s.Skipped != "" {
			skipped++
			continue
		}
		var src io.Reader = bytes.NewReader(s.Data)
		if s.Ref != "" {
			if open == nil {
				err = errors.Join(err, fmt.Errorf("stream %s: its content is in the stream store %s, which is not available", s.Name, s.Ref))
				continue
			}
			ra, oerr := open(s.Ref)
			if oerr != nil {
				err = errors.Join(err, fmt.Errorf("stream %s: %w", s.Name, oerr))
				continue
			}
			src = io.NewSectionReader(ra, s.Off, s.Size)
		}
		f, oerr := os.OpenFile(path+":"+s.Name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if oerr != nil {
			err = errors.Join(err, fmt.Errorf("stream %s: %w", s.Name, oerr))
			continue
		}
		n, werr := io.Copy(f, src)
		if werr == nil && s.Ref != "" && n != s.Size {
			werr = fmt.Errorf("the stream store gave %d of %d bytes", n, s.Size)
		}
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			err = errors.Join(err, fmt.Errorf("stream %s: %w", s.Name, werr))
			continue
		}
		written++
	}
	if len(eas) > 0 {
		if eerr := setEAs(path, eas); eerr != nil {
			err = errors.Join(err, fmt.Errorf("extended attributes: %w", eerr))
		}
	}
	return written, skipped, err
}

// setEAs writes extended attributes with NtSetEaFile.
func setEAs(path string, eas []EAEntry) error {
	if err := procNtSetEaFile.Find(); err != nil {
		return err
	}
	built := buildEABuffer(eas)
	if len(built) == 0 {
		return nil
	}
	buf := alignedBuffer(len(built))
	copy(buf, built)
	p, err := windows.UTF16PtrFromString(APIPath(path))
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.FILE_WRITE_EA|windows.SYNCHRONIZE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	var iosb windows.IO_STATUS_BLOCK
	r, _, _ := procNtSetEaFile.Call(uintptr(h), uintptr(unsafe.Pointer(&iosb)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if r != 0 {
		return windows.NTStatus(r)
	}
	return nil
}

// buildEABuffer lays out FILE_FULL_EA_INFORMATION entries, each aligned to
// 4 bytes, the last with NextEntryOffset 0. Names over 255 bytes and values
// over 65535 bytes cannot be expressed and are left out.
func buildEABuffer(eas []EAEntry) []byte {
	var out []byte
	last := -1
	for _, e := range eas {
		if len(e.Name) == 0 || len(e.Name) > 255 || len(e.Value) > 0xFFFF {
			continue
		}
		if last >= 0 {
			for len(out)%4 != 0 {
				out = append(out, 0)
			}
			binary.LittleEndian.PutUint32(out[last:], uint32(len(out)-last))
		}
		last = len(out)
		hdr := make([]byte, 8)
		hdr[4] = e.Flags
		hdr[5] = byte(len(e.Name))
		binary.LittleEndian.PutUint16(hdr[6:], uint16(len(e.Value)))
		out = append(out, hdr...)
		out = append(out, e.Name...)
		out = append(out, 0)
		out = append(out, e.Value...)
	}
	return out
}
