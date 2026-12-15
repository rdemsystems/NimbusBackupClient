package imagefs

// What a restore puts back besides a file's content, from an NTFS volume in a
// disk image: permissions, owners, alternate data streams, extended
// attributes, attributes (compression, sparseness), creation times and
// links. The app's Restore page and the text window both use this code; the
// parts that write to Windows are in ntfs_apply_windows.go, the other systems
// get stubs that do nothing (ntfs_apply_other.go).

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf16"
)

const (
	attrReparse = 0xC0 // $REPARSE_POINT

	// FILE_ATTRIBUTE_* values of Entry.Attrs.
	attrReadOnly      = 0x1
	attrHidden        = 0x2
	attrSystem        = 0x4
	attrSparse        = 0x200
	attrReparsePoint  = 0x400
	attrCompressed    = 0x800
	attrEncrypted     = 0x4000
	attrArchive       = 0x20
	attrTemporary     = 0x100
	attrOffline       = 0x1000
	attrNotIndexed    = 0x2000
	reparseTagUnknown = 0xFFFFFFFF

	ReparseTagMountPoint = 0xA0000003 // IO_REPARSE_TAG_MOUNT_POINT (junction)
	ReparseTagSymlink    = 0xA000000C // IO_REPARSE_TAG_SYMLINK
)

// settableAttrs are the attributes Windows lets a program set: read-only,
// hidden, system, archive, temporary, offline and not content indexed. The
// others (compressed, sparse, encrypted, reparse point) describe how NTFS
// stores the file and are set by their own calls.
const settableAttrs = attrReadOnly | attrHidden | attrSystem | attrArchive | attrTemporary | attrOffline | attrNotIndexed

// MetaChoices say which of an entry's details a restore puts back; each is
// the same choice a folder restore has (pbscommon.RestoreChoices).
type MetaChoices struct {
	ACLs    bool // NTFS permissions (the DACL)
	Owners  bool // NTFS owner and group
	Streams bool // alternate data streams
	EAs     bool // NTFS extended attributes
	Attrs   bool // attributes: read-only, hidden..., compression, sparse
	Times   bool // creation time (the modification time is the caller's)
}

// AllMeta puts everything back.
func AllMeta() MetaChoices {
	return MetaChoices{ACLs: true, Owners: true, Streams: true, EAs: true, Attrs: true, Times: true}
}

// EFSReason is why a file encrypted with EFS is not restored from a disk
// image: its content in the image is the encrypted data, and the key that
// opens it belongs to the user's account on the original computer. Writing it
// out as the file would give a file full of scrambled bytes.
const EFSReason = "encrypted (EFS) file: restore the whole disk image, or restore it from a folder backup"

// NTFSSkipReason returns why a file of an NTFS volume cannot be restored from
// a disk image ("" when it can): an EFS-encrypted file, or a file whose
// content is kept outside the file by a reparse point (OneDrive placeholder,
// deduplicated or system-compressed file) which a copy would lose. A symbolic
// link or junction is not such a file (see Entry.Symlink); a folder is never
// skipped.
func NTFSSkipReason(e Entry) string {
	if e.IsDir || e.Symlink {
		return ""
	}
	if e.Attrs&attrEncrypted != 0 {
		return EFSReason
	}
	if e.ReparseTag != 0 {
		return fmt.Sprintf("special NTFS file (reparse point 0x%08X, such as a OneDrive placeholder or a deduplicated file): its content is not stored in the file itself, so it is not restored from a disk image", e.ReparseTag)
	}
	return ""
}

func isLinkTag(tag uint32) bool { return tag == ReparseTagMountPoint || tag == ReparseTagSymlink }

// NTFSLink is the reparse data of a symbolic link or junction.
type NTFSLink struct {
	Junction bool
	Relative bool // a symbolic link whose target is relative to its folder
	Sub      string
	Print    string
}

// Target is the target as Windows prints it (dir, mklink): the print name, or
// the substitute name in the usual form.
func (l NTFSLink) Target() string {
	if l.Print != "" {
		return l.Print
	}
	switch {
	case strings.HasPrefix(l.Sub, `\??\UNC\`):
		return `\\` + l.Sub[len(`\??\UNC\`):]
	case strings.HasPrefix(l.Sub, `\??\`):
		return l.Sub[len(`\??\`):]
	}
	return l.Sub
}

// ParseNTFSLink decodes the reparse data (tag, length, reserved, then the
// tag's data) of a symbolic link or a junction.
func ParseNTFSLink(b []byte) (NTFSLink, bool) {
	var l NTFSLink
	if len(b) < 8 {
		return l, false
	}
	tag := binary.LittleEndian.Uint32(b)
	n := int(binary.LittleEndian.Uint16(b[4:]))
	if 8+n > len(b) {
		return l, false
	}
	d := b[8 : 8+n]
	hdr := 0
	switch tag {
	case ReparseTagMountPoint:
		hdr, l.Junction = 8, true
	case ReparseTagSymlink:
		hdr = 12
		if len(d) >= 12 {
			l.Relative = binary.LittleEndian.Uint32(d[8:])&1 != 0
		}
	default:
		return l, false
	}
	if len(d) < hdr {
		return l, false
	}
	subOff, subLen := int(binary.LittleEndian.Uint16(d[0:])), int(binary.LittleEndian.Uint16(d[2:]))
	prOff, prLen := int(binary.LittleEndian.Uint16(d[4:])), int(binary.LittleEndian.Uint16(d[6:]))
	names := d[hdr:]
	str := func(off, n int) (string, bool) {
		if off < 0 || n < 0 || off+n > len(names) || n%2 != 0 {
			return "", false
		}
		u := make([]uint16, n/2)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(names[off+2*i:])
		}
		return string(utf16.Decode(u)), true
	}
	var ok1, ok2 bool
	l.Sub, ok1 = str(subOff, subLen)
	l.Print, ok2 = str(prOff, prLen)
	return l, ok1 && ok2
}

// ValidStreamName reports whether name (read from an image) can be used as a
// stream name: it goes into a path (dest:name), and one with a separator
// could point elsewhere once Windows tidies the path. NTFS itself does not
// allow these characters in a stream name, so only a damaged image has one.
func ValidStreamName(name string) bool {
	return name != "" && !strings.ContainsAny(name, `\/:`+"\x00")
}

// ntfsOf is the NTFS volume behind vol, or nil.
func ntfsOf(vol Volume) *NTFS {
	nv, _ := vol.(*NTFS)
	return nv
}

// Restorer puts the details of NTFS entries back on what was restored from a
// disk image, and counts what it did. Its methods do nothing for entries of
// other file systems and, apart from Link, on systems other than Windows. A
// Restorer is used by one restore at a time.
type Restorer struct {
	C   MetaChoices
	Log func(string) // optional: what could not be put back, one line each

	Streams, StreamFiles, StreamErrs int // streams written, files and folders that have some, those that failed
	EAFiles, EAErrs                  int
	ACLApplied, ACLOwnerKept         int
	ACLFailed                        int
	AttrErrs, TimeErrs               int

	buf []byte
}

// NewRestorer returns a Restorer for a restore with these choices.
func NewRestorer(c MetaChoices, log func(string)) *Restorer {
	return &Restorer{C: c, Log: log, buf: make([]byte, 1<<20)}
}

// Notes says, one line each, which details could not be put back.
func (r *Restorer) Notes() []string {
	var out []string
	add := func(n int, what string) {
		if n > 0 {
			out = append(out, fmt.Sprintf("%s not put back on %d files or folders", what, n))
		}
	}
	add(r.ACLFailed, "permissions")
	add(r.StreamErrs, "alternate data streams")
	add(r.EAErrs, "extended attributes")
	add(r.AttrErrs, "attributes")
	add(r.TimeErrs, "creation times")
	if r.ACLOwnerKept > 0 {
		out = append(out, fmt.Sprintf("the recorded owner could not be set on %d files or folders (they belong to the restoring account)", r.ACLOwnerKept))
	}
	return out
}

func (r *Restorer) logf(limit *int, format string, args ...any) {
	*limit++
	if r.Log != nil && *limit <= 20 {
		r.Log(fmt.Sprintf(format, args...))
	}
}

// OpenOutput prepares the temporary file a file's content is written to, and
// returns the writer to use and a finish function to call before closing it.
// An NTFS-compressed file is compressed again here (so its content is stored
// compressed as it is written) and a sparse file is marked sparse, with holes
// where its content is zeros. Both belong to the attributes choice.
func (r *Restorer) OpenOutput(f *os.File, e Entry) (io.Writer, func() error) {
	if !r.C.Attrs {
		return f, func() error { return nil }
	}
	compressed := false
	if e.Attrs&attrCompressed != 0 {
		if err := osSetCompression(f); err != nil {
			if r.Log != nil {
				r.Log(fmt.Sprintf("Compression not put back on %s: %v", f.Name(), err))
			}
		} else {
			compressed = true
		}
	}
	// NTFS compresses what it writes out of its cache, so a compressed file
	// is flushed before it is closed: it then takes the space it should.
	flush := func() error {
		if compressed {
			return f.Sync()
		}
		return nil
	}
	if e.Attrs&attrSparse != 0 {
		if err := osSetSparse(f); err == nil {
			s := &sparseFile{f: f}
			return s, func() error {
				if err := s.finish(); err != nil {
					return err
				}
				return flush()
			}
		} else if r.Log != nil {
			r.Log(fmt.Sprintf("Sparse flag not put back on %s: %v", f.Name(), err))
		}
	}
	return f, flush
}

// Data puts back the alternate data streams and extended attributes of a
// restored file or folder (the streams and attributes choices).
func (r *Restorer) Data(vol Volume, dest string, e Entry) {
	nv := ntfsOf(vol)
	if nv == nil {
		return
	}
	if r.C.Streams && len(e.Streams) > 0 {
		n, err := r.writeStreams(nv, dest, e)
		r.Streams += n
		if n > 0 {
			r.StreamFiles++
		}
		if err != nil {
			r.logf(&r.StreamErrs, "Alternate data streams of %s not all restored: %v", dest, err)
		}
	}
	if r.C.EAs && e.HasEAs {
		eas, err := nv.ExtendedAttributes(e)
		if err == nil && len(eas) > 0 {
			err = osSetEAs(dest, eas)
			if err == nil {
				r.EAFiles++
			}
		}
		if err != nil {
			r.logf(&r.EAErrs, "Extended attributes of %s not restored: %v", dest, err)
		}
	}
}

func (r *Restorer) writeStreams(nv *NTFS, dest string, e Entry) (int, error) {
	n := 0
	for _, s := range e.Streams {
		if !ValidStreamName(s.Name) {
			return n, fmt.Errorf("stream %q: not a valid stream name", s.Name)
		}
		f, err := nv.OpenStream(e, s.Name)
		if err != nil {
			return n, fmt.Errorf("stream %s: %w", s.Name, err)
		}
		if err := osWriteStream(dest, s.Name, io.NewSectionReader(f, 0, f.Size()), r.buf); err != nil {
			return n, fmt.Errorf("stream %s: %w", s.Name, err)
		}
		n++
	}
	return n, nil
}

// Created puts back the entry's creation time (the times choice). isLink: the
// link's own time, not its target's.
func (r *Restorer) Created(dest string, e Entry) {
	if !r.C.Times || e.Created <= 0 {
		return
	}
	if err := osSetTimes(dest, e.Created, 0); err != nil {
		r.logf(&r.TimeErrs, "Creation time of %s not restored: %v", dest, err)
	}
}

// Attributes puts back the entry's file attributes (the attributes choice):
// read-only, hidden, system, archive, temporary, offline and not content
// indexed. A folder's compression is put back too, so call it for folders
// after their contents are written (files made in a compressed folder start
// compressed). Call it last of all, after Permissions: changing a file's
// permissions sets its archive attribute again.
func (r *Restorer) Attributes(dest string, e Entry) {
	if !r.C.Attrs {
		return
	}
	if err := osSetAttrs(dest, e.Attrs&settableAttrs); err != nil {
		r.logf(&r.AttrErrs, "Attributes of %s not restored: %v", dest, err)
	}
	if e.IsDir && !e.Symlink && e.Attrs&attrCompressed != 0 {
		if err := osSetDirCompression(dest); err != nil {
			r.logf(&r.AttrErrs, "Compression of folder %s not restored: %v", dest, err)
		}
	}
}

// Permissions puts back the entry's NTFS permissions from $Secure: the DACL
// with the ACLs choice, the owner and group with the owners choice. When the
// recorded owner cannot be set here (not elevated, or an account this
// computer does not know) the permissions are still put back and ownerKept is
// set. applied is false when there was nothing to put back.
func (r *Restorer) Permissions(vol Volume, dest string, e Entry) (applied, ownerKept bool, err error) {
	nv := ntfsOf(vol)
	if nv == nil || e.SecurityID == 0 || (!r.C.ACLs && !r.C.Owners) {
		return false, false, nil
	}
	sd, ok := nv.SecurityDescriptor(e.SecurityID)
	if !ok || len(sd) < 20 {
		return false, false, nil
	}
	applied, ownerKept, err = setSecurity(dest, sd, r.C, e.Symlink)
	switch {
	case err != nil:
		r.logf(&r.ACLFailed, "Permissions not restored on %s: %v", dest, err)
	case applied:
		r.ACLApplied++
		if ownerKept {
			r.ACLOwnerKept++
		}
	}
	return applied, ownerKept, err
}

// setSecurity is osSetSecurity, but for a test that looks at the order.
var setSecurity = osSetSecurity

// Link makes the symbolic link or junction of entry e at dest (which may
// not exist unless overwrite). On Windows it is made as a folder restore
// makes one. reason is set when it was not made; expected says it is the kind
// of reason a restore reports as a skip rather than a failure (already there,
// no privilege to make links, a target of another system).
func (r *Restorer) Link(dest string, e Entry, overwrite bool) (reason string, expected bool) {
	lk, ok := ParseNTFSLink(e.Reparse)
	if !ok {
		return "link whose target could not be read from the disk image", false
	}
	if _, err := os.Lstat(OSPath(dest)); err == nil {
		if !overwrite {
			return "already exists", true
		}
	}
	if err := os.MkdirAll(OSPath(parentDir(dest)), 0o755); err != nil {
		return err.Error(), false
	}
	if err := MakeLink(dest, func() error {
		if reason, expected = osMakeLink(dest, e, lk); reason != "" {
			return errors.New(reason)
		}
		return nil
	}); err != nil {
		// A reason of its own (what was there could not be put back) is a failure.
		return err.Error(), expected && err.Error() == reason
	}
	// The link's own times, never its target's. Its attributes follow with
	// everyone's (Attributes), after the permissions.
	if r.C.Times {
		if err := osSetTimes(dest, e.Created, e.MTime); err != nil {
			r.logf(&r.TimeErrs, "Times of link %s not restored: %v", dest, err)
		}
	}
	return "", false
}

func parentDir(p string) string {
	if i := strings.LastIndexAny(p, `\/`); i > 0 {
		return p[:i]
	}
	return "."
}

// sparseFile writes a file's content, leaving holes where it is zeros. It is
// used on a fresh file marked sparse that starts empty at offset 0.
type sparseFile struct {
	f   *os.File
	pos int64 // where the next byte goes
	end int64 // how far real writes reached
}

const sparseBlock = 4096

var zeroBlock [sparseBlock]byte

func (s *sparseFile) Write(p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		k := len(p)
		if k > sparseBlock {
			k = sparseBlock
		}
		piece := p[:k]
		if string(piece) == string(zeroBlock[:k]) {
			if _, err := s.f.Seek(int64(k), io.SeekCurrent); err != nil {
				return n, err
			}
		} else {
			if _, err := s.f.Write(piece); err != nil {
				return n, err
			}
			s.end = s.pos + int64(k)
		}
		s.pos += int64(k)
		n += k
		p = p[k:]
	}
	return n, nil
}

// finish sets the file's length when it ends in a hole.
func (s *sparseFile) finish() error {
	if s.pos > s.end {
		return s.f.Truncate(s.pos)
	}
	return nil
}
