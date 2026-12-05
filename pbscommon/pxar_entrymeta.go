package pbscommon

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
)

// Per-entry metadata carried in pxar records, as the official client writes
// them: the ENTRY's flags field (Linux file attributes such as immutable and
// append-only, FAT attributes) and, between the ENTRY and the payload (or a
// directory's first child), one record per extended attribute, the POSIX ACL
// records, the file capabilities and the quota project id.
//
// Layout and order follow the pxar format definition (pxar src/format/mod.rs
// and src/format/acl.rs) and its encoder (pxar src/encoder/mod.rs,
// encode_metadata and write_acls): ENTRY, XATTR..., ACL_USER..., ACL_GROUP...,
// ACL_GROUP_OBJ, ACL_DEFAULT, ACL_DEFAULT_USER..., ACL_DEFAULT_GROUP...,
// FCAPS, QUOTA_PROJID. Every value is little endian. What the official client
// puts in them comes from proxmox-backup pbs-client/src/pxar/create.rs
// (get_metadata and the functions it calls); how it applies them on restore
// from pbs-client/src/pxar/metadata.rs.

// Xattr is one extended attribute: the XATTR record holds the name, a NUL
// byte and the value.
type Xattr struct {
	Name  string
	Value []byte
}

// ACL permission bits as pxar stores them (pxar src/format/acl.rs), and the
// placeholder for a default ACL entry that is not set.
const (
	ACLRead    uint64 = 4
	ACLWrite   uint64 = 2
	ACLExecute uint64 = 1
	ACLNoMask  uint64 = ^uint64(0)
)

// ACLEntry is a named user or group entry of a POSIX ACL: ID is the uid or
// gid, Perm its ACLRead/ACLWrite/ACLExecute bits.
type ACLEntry struct {
	ID   uint64
	Perm uint64
}

// ACLDefault holds the base entries of a directory's default ACL; a field is
// ACLNoMask when that entry is not set (the mask usually).
type ACLDefault struct {
	UserObj  uint64
	GroupObj uint64
	Other    uint64
	Mask     uint64
}

// PosixACL is an entry's POSIX ACL as pxar records it. The access ACL's owner,
// owning group and other entries are the mode bits; when the ACL has a mask,
// the mode's group bits are the mask and the owning group's own permissions
// are in GroupObj. Users and groups are sorted by id, as the official client
// sorts them (create.rs, process_acl).
type PosixACL struct {
	Users         []ACLEntry
	Groups        []ACLEntry
	GroupObj      *uint64
	Default       *ACLDefault
	DefaultUsers  []ACLEntry
	DefaultGroups []ACLEntry
}

// IsEmpty reports whether the ACL has no record at all.
func (a *PosixACL) IsEmpty() bool {
	return len(a.Users) == 0 && len(a.Groups) == 0 && a.GroupObj == nil &&
		a.Default == nil && len(a.DefaultUsers) == 0 && len(a.DefaultGroups) == 0
}

// EntryMeta is everything about an entry beyond the ENTRY's mode, owner and
// time: its flags and its metadata records.
type EntryMeta struct {
	// Flags is the ENTRY's flags field, pxar's numbering (see the Flag*
	// constants): the Linux file attributes (chattr) and FAT attributes.
	Flags uint64
	// Xattrs are in the order the file system lists them, as the official
	// client writes them (create.rs keeps flistxattr's order).
	Xattrs []Xattr
	ACL    PosixACL
	// FCaps is the raw security.capability value, nil when there is none.
	FCaps []byte
	// ProjID is the ext4/XFS/ZFS quota project id when HasProjID is set (the
	// official client writes the record only for a project id other than 0).
	ProjID    uint64
	HasProjID bool
}

// HasRecords reports whether the entry carries any metadata record (not
// counting its flags).
func (m *EntryMeta) HasRecords() bool {
	return m != nil && (len(m.Xattrs) > 0 || !m.ACL.IsEmpty() || m.FCaps != nil || m.HasProjID)
}

// IsZero reports whether there is nothing to record: no flags and no records.
func (m *EntryMeta) IsZero() bool {
	return m == nil || (m.Flags == 0 && !m.HasRecords())
}

// Entry flags, pxar's numbering of the Linux file attributes and FAT
// attributes it records (proxmox-backup pbs-client/src/pxar/flags.rs).
const (
	FlagHidden      uint64 = 0x2000
	FlagSystem      uint64 = 0x4000
	FlagArchive     uint64 = 0x8000
	FlagAppend      uint64 = 0x10000
	FlagNoAtime     uint64 = 0x20000
	FlagCompr       uint64 = 0x40000
	FlagNoCow       uint64 = 0x80000
	FlagNoDump      uint64 = 0x0010_0000
	FlagDirSync     uint64 = 0x0020_0000
	FlagImmutable   uint64 = 0x0040_0000
	FlagSync        uint64 = 0x0080_0000
	FlagNoComp      uint64 = 0x0100_0000
	FlagProjInherit uint64 = 0x0200_0000
)

// chattrMap pairs each pxar flag with its Linux FS_*_FL bit
// (/usr/include/linux/fs.h), as flags.rs CHATTR_MAP does.
var chattrMap = []struct{ pxar, fs uint64 }{
	{FlagAppend, 0x0000_0020},      // FS_APPEND_FL
	{FlagNoAtime, 0x0000_0080},     // FS_NOATIME_FL
	{FlagCompr, 0x0000_0004},       // FS_COMPR_FL
	{FlagNoCow, 0x0080_0000},       // FS_NOCOW_FL
	{FlagNoDump, 0x0000_0040},      // FS_NODUMP_FL
	{FlagDirSync, 0x0001_0000},     // FS_DIRSYNC_FL
	{FlagImmutable, 0x0000_0010},   // FS_IMMUTABLE_FL
	{FlagSync, 0x0000_0008},        // FS_SYNC_FL
	{FlagNoComp, 0x0000_0400},      // FS_NOCOMP_FL
	{FlagProjInherit, 0x2000_0000}, // FS_PROJINHERIT_FL
}

// fatAttrMap pairs each pxar flag with its FAT attribute bit
// (/usr/include/linux/msdos_fs.h), as flags.rs FAT_ATTR_MAP does.
var fatAttrMap = []struct{ pxar, fat uint64 }{
	{FlagHidden, 2},   // ATTR_HIDDEN
	{FlagSystem, 4},   // ATTR_SYS
	{FlagArchive, 32}, // ATTR_ARCH
}

// FlagsFromChattr maps Linux file attribute bits to pxar flags.
func FlagsFromChattr(attr uint64) uint64 {
	var f uint64
	for _, m := range chattrMap {
		if attr&m.fs != 0 {
			f |= m.pxar
		}
	}
	return f
}

// ChattrFromFlags maps pxar flags back to Linux file attribute bits.
func ChattrFromFlags(flags uint64) uint64 {
	var a uint64
	for _, m := range chattrMap {
		if flags&m.pxar != 0 {
			a |= m.fs
		}
	}
	return a
}

// FlagsFromFatAttr maps FAT attribute bits to pxar flags.
func FlagsFromFatAttr(attr uint64) uint64 {
	var f uint64
	for _, m := range fatAttrMap {
		if attr&m.fat != 0 {
			f |= m.pxar
		}
	}
	return f
}

// FatAttrFromFlags maps pxar flags back to FAT attribute bits.
func FatAttrFromFlags(flags uint64) uint64 {
	var a uint64
	for _, m := range fatAttrMap {
		if flags&m.pxar != 0 {
			a |= m.fat
		}
	}
	return a
}

// chattrAll is every Linux file attribute pxar records; chattrInitial the
// ones the official client sets on a new file before writing its content
// (flags.rs INITIAL_FS_FLAGS: noatime, compr, nocow, nocomp, projinherit).
var (
	chattrAll     = ChattrFromFlags(FlagAppend | FlagNoAtime | FlagCompr | FlagNoCow | FlagNoDump | FlagDirSync | FlagImmutable | FlagSync | FlagNoComp | FlagProjInherit)
	chattrInitial = ChattrFromFlags(FlagNoAtime | FlagCompr | FlagNoCow | FlagNoComp | FlagProjInherit)
)

// FlagNames lists the flags set, by their chattr letter names, for messages.
func FlagNames(flags uint64) string {
	names := []struct {
		f uint64
		n string
	}{
		{FlagImmutable, "immutable"}, {FlagAppend, "append-only"}, {FlagNoDump, "no-dump"},
		{FlagNoAtime, "no-atime"}, {FlagNoCow, "no-copy-on-write"}, {FlagCompr, "compress"},
		{FlagNoComp, "no-compress"}, {FlagSync, "sync"}, {FlagDirSync, "dir-sync"},
		{FlagProjInherit, "project-inherit"}, {FlagHidden, "hidden"}, {FlagSystem, "system"},
		{FlagArchive, "archive"},
	}
	var out []string
	for _, n := range names {
		if flags&n.f != 0 {
			out = append(out, n.n)
		}
	}
	return strings.Join(out, ", ")
}

// sortXattrs orders the attributes by name (bytes), so an entry's records
// come out the same way every time.
func sortXattrs(xs []Xattr) {
	sort.SliceStable(xs, func(i, j int) bool { return xs[i].Name < xs[j].Name })
}

// sortACLEntries orders named ACL entries by id, then permissions, as pxar's
// acl::User and acl::Group order them.
func sortACLEntries(es []ACLEntry) {
	sort.SliceStable(es, func(i, j int) bool {
		if es[i].ID != es[j].ID {
			return es[i].ID < es[j].ID
		}
		return es[i].Perm < es[j].Perm
	})
}

// ValidXattrName is the official client's rule for which extended attributes
// it stores and restores (proxmox-sys src/fs/xattr.rs, is_valid_xattr_name):
// user.* and trusted.*, Samba's security.NTACL and security.capability, at
// most 255 bytes. POSIX ACLs and file capabilities travel in their own
// records, so the walker leaves system.posix_acl_* and security.capability
// out of the XATTR records.
func ValidXattrName(name string) bool {
	if name == "" || len(name) > 255 {
		return false
	}
	if strings.HasPrefix(name, "user.") || strings.HasPrefix(name, "trusted.") {
		return true
	}
	return name == "security.NTACL" || name == xattrNameFCaps
}

// XattrInArchive reports whether an attribute of this name travels in the
// archive's own records (as an XATTR, the ACL records or FCAPS), so a
// restore that has them needs it from nowhere else.
func XattrInArchive(name string) bool {
	return ValidXattrName(name) || name == xattrNameACLAccess || name == xattrNameACLDefault
}

const (
	xattrNameFCaps      = "security.capability"
	xattrNameACLAccess  = "system.posix_acl_access"
	xattrNameACLDefault = "system.posix_acl_default"
)

// maxXattrLen bounds an XATTR or FCAPS record (pxar util::MAX_XATTR_LEN: the
// Linux XATTR_NAME_MAX + 1 + XATTR_SIZE_MAX).
const maxXattrLen = 255 + 1 + 65536

func putRecordHeader(b *bytes.Buffer, htype uint64, contentLen int) {
	var h [16]byte
	binary.LittleEndian.PutUint64(h[0:8], htype)
	binary.LittleEndian.PutUint64(h[8:16], uint64(16+contentLen))
	b.Write(h[:])
}

func putU64(b *bytes.Buffer, v uint64) {
	var x [8]byte
	binary.LittleEndian.PutUint64(x[:], v)
	b.Write(x[:])
}

func appendACLRecords(b *bytes.Buffer, htype uint64, es []ACLEntry) {
	for _, e := range es {
		putRecordHeader(b, htype, 16)
		putU64(b, e.ID)
		putU64(b, e.Perm)
	}
}

// appendRecords writes the entry's metadata records, in the official order,
// to b (they follow its ENTRY record).
func (m *EntryMeta) appendRecords(b *bytes.Buffer) {
	if m == nil {
		return
	}
	for _, x := range m.Xattrs {
		putRecordHeader(b, PXAR_XATTR, len(x.Name)+1+len(x.Value))
		b.WriteString(x.Name)
		b.WriteByte(0)
		b.Write(x.Value)
	}
	appendACLRecords(b, PXAR_ACL_USER, m.ACL.Users)
	appendACLRecords(b, PXAR_ACL_GROUP, m.ACL.Groups)
	if m.ACL.GroupObj != nil {
		putRecordHeader(b, PXAR_ACL_GROUP_OBJ, 8)
		putU64(b, *m.ACL.GroupObj)
	}
	if d := m.ACL.Default; d != nil {
		putRecordHeader(b, PXAR_ACL_DEFAULT, 32)
		putU64(b, d.UserObj)
		putU64(b, d.GroupObj)
		putU64(b, d.Other)
		putU64(b, d.Mask)
	}
	appendACLRecords(b, PXAR_ACL_DEFAULT_USER, m.ACL.DefaultUsers)
	appendACLRecords(b, PXAR_ACL_DEFAULT_GROUP, m.ACL.DefaultGroups)
	if m.FCaps != nil {
		putRecordHeader(b, PXAR_FCAPS, len(m.FCaps))
		b.Write(m.FCaps)
	}
	if m.HasProjID {
		putRecordHeader(b, PXAR_QUOTA_PROJID, 8)
		putU64(b, m.ProjID)
	}
}

// Key is the entry's flags and metadata records as bytes, for metadata
// change detection: two entries with the same key have the same details.
func (m *EntryMeta) Key() []byte {
	if m.IsZero() {
		return nil
	}
	// The official client writes attributes in the order the file system
	// lists them; compare them sorted, so that order alone is no change.
	c := *m
	c.Xattrs = append([]Xattr(nil), m.Xattrs...)
	sortXattrs(c.Xattrs)
	var b bytes.Buffer
	putU64(&b, m.Flags)
	c.appendRecords(&b)
	return b.Bytes()
}

// isMetaRecord reports whether htype is one of the records that follow an
// ENTRY and describe it.
func isMetaRecord(htype uint64) bool {
	switch htype {
	case PXAR_XATTR, PXAR_ACL_USER, PXAR_ACL_GROUP, PXAR_ACL_GROUP_OBJ, PXAR_ACL_DEFAULT,
		PXAR_ACL_DEFAULT_USER, PXAR_ACL_DEFAULT_GROUP, PXAR_FCAPS, PXAR_QUOTA_PROJID:
		return true
	}
	return false
}

// parseRecord adds one metadata record (its content, without the 16-byte
// header) to m. Sizes and repeats are checked as the official decoder checks
// them (pxar src/decoder/mod.rs, read_current_item, and Header::max_content_size).
func (m *EntryMeta) parseRecord(htype uint64, c []byte) error {
	u64 := func(i int) uint64 { return binary.LittleEndian.Uint64(c[i : i+8]) }
	pair := func(what string) (ACLEntry, error) {
		if len(c) != 16 {
			return ACLEntry{}, fmt.Errorf("pxar %s record of %d bytes, not 16", what, len(c))
		}
		return ACLEntry{ID: u64(0), Perm: u64(8)}, nil
	}
	switch htype {
	case PXAR_XATTR:
		if len(c) > maxXattrLen {
			return fmt.Errorf("pxar extended attribute record of %d bytes is too large", len(c))
		}
		i := bytes.IndexByte(c, 0)
		if i <= 0 {
			return fmt.Errorf("pxar extended attribute record without a name")
		}
		m.Xattrs = append(m.Xattrs, Xattr{Name: string(c[:i]), Value: append([]byte{}, c[i+1:]...)})
	case PXAR_ACL_USER, PXAR_ACL_GROUP, PXAR_ACL_DEFAULT_USER, PXAR_ACL_DEFAULT_GROUP:
		e, err := pair("ACL")
		if err != nil {
			return err
		}
		switch htype {
		case PXAR_ACL_USER:
			m.ACL.Users = append(m.ACL.Users, e)
		case PXAR_ACL_GROUP:
			m.ACL.Groups = append(m.ACL.Groups, e)
		case PXAR_ACL_DEFAULT_USER:
			m.ACL.DefaultUsers = append(m.ACL.DefaultUsers, e)
		default:
			m.ACL.DefaultGroups = append(m.ACL.DefaultGroups, e)
		}
	case PXAR_ACL_GROUP_OBJ:
		if len(c) != 8 {
			return fmt.Errorf("pxar ACL group object record of %d bytes, not 8", len(c))
		}
		if m.ACL.GroupObj != nil {
			return fmt.Errorf("pxar entry with more than one ACL group object record")
		}
		v := u64(0)
		m.ACL.GroupObj = &v
	case PXAR_ACL_DEFAULT:
		if len(c) != 32 {
			return fmt.Errorf("pxar default ACL record of %d bytes, not 32", len(c))
		}
		if m.ACL.Default != nil {
			return fmt.Errorf("pxar entry with more than one default ACL record")
		}
		m.ACL.Default = &ACLDefault{UserObj: u64(0), GroupObj: u64(8), Other: u64(16), Mask: u64(24)}
	case PXAR_FCAPS:
		if len(c) > maxXattrLen {
			return fmt.Errorf("pxar file capability record of %d bytes is too large", len(c))
		}
		if m.FCaps != nil {
			return fmt.Errorf("pxar entry with more than one file capability record")
		}
		m.FCaps = append([]byte{}, c...)
	case PXAR_QUOTA_PROJID:
		if len(c) != 8 {
			return fmt.Errorf("pxar quota project id record of %d bytes, not 8", len(c))
		}
		if m.HasProjID {
			return fmt.Errorf("pxar entry with more than one quota project id record")
		}
		m.ProjID, m.HasProjID = u64(0), true
	default:
		return fmt.Errorf("not a pxar metadata record: %x", htype)
	}
	return nil
}

// EntryMetaOptions says which recorded details a restore applies: Xattrs the
// extended attributes, POSIX ACLs and file capabilities, Attributes the file
// attributes (immutable, append-only and the others) and the quota project id.
// NoACLs and NoPlainXattrs leave out, of what Xattrs applies, the POSIX ACLs
// or the plain extended attributes, as the official client's restore does
// with --ignore-acls and --ignore-xattrs (pbs-client restore: the WITH_ACL
// and WITH_XATTRS feature flags; file capabilities are a flag of their own
// and stay).
type EntryMetaOptions struct {
	Xattrs        bool
	Attributes    bool
	NoACLs        bool
	NoPlainXattrs bool
}

// acls reports whether the POSIX ACLs are applied.
func (o EntryMetaOptions) acls() bool { return o.Xattrs && !o.NoACLs }

// Platform hooks. Each system's file sets the ones it supports from an init
// function; a nil hook means the system has no such detail, and a restore then
// notes what it could not apply instead of failing.
var (
	// collectEntryMetaOS reads an entry's details for the archive. path is the
	// entry, info its Lstat result, parentDir the folder being walked (the
	// entry itself for the archive's top folder): the official client decides
	// which details a file system supports from that folder's file system.
	collectEntryMetaOS func(path string, info os.FileInfo, parentDir string) (*EntryMeta, error)

	// applyXattrsOS sets plain extended attributes on path (not the ACLs or
	// file capabilities). It runs while the restored file is still the
	// restoring account's and writable, before its mode and owner are set.
	// It returns notes on what was not applied.
	applyXattrsOS func(path string, xs []Xattr) []string

	// applySecurityOS applies the details that must come after the owner and
	// mode: file capabilities (a change of owner clears them), the POSIX ACL
	// (built from the mode now on disk) and the quota project id. mode is
	// what the entry recorded. It returns notes on what was not applied.
	applySecurityOS func(path string, m *EntryMeta, o EntryMetaOptions) []string

	// applyInitialFlagsOS sets, on a new empty file, the attributes that must
	// be set before its content is written (no-copy-on-write and the like).
	applyInitialFlagsOS func(f *os.File, flags uint64)

	// applyFlagsOS sets an entry's file attributes. It runs last, after
	// everything else in the restore, because immutable and append-only stop
	// any later change.
	applyFlagsOS func(path string, flags uint64) error

	// applyFlagsSupported is the flags applyFlagsOS can put back; the rest are
	// reported once for the whole restore instead of once per entry. Linux
	// puts back every flag, Windows only hidden, system and archive.
	applyFlagsSupported = ^uint64(0)
)

// entryMetaUnsupported is the note for a restore on a system without the hook
// for a detail.
func entryMetaUnsupported(what string) string {
	return fmt.Sprintf("%s cannot be restored on %s", what, runtime.GOOS)
}

// EntryMetaProblems is returned with an entry's details when some of them
// could not be read: the entry is still archived with what was read.
type EntryMetaProblems struct{ Notes []string }

func (e *EntryMetaProblems) Error() string {
	if len(e.Notes) == 1 {
		return e.Notes[0]
	}
	return fmt.Sprintf("%s (and %d more)", e.Notes[0], len(e.Notes)-1)
}

// collectEntryMeta reads an entry's details for the archive through the
// system's hook; nil without one.
func collectEntryMeta(path string, info os.FileInfo, parentDir string) (*EntryMeta, error) {
	if collectEntryMetaOS == nil {
		return nil, nil
	}
	return collectEntryMetaOS(path, info, parentDir)
}

// applyEntryXattrs is the first restore step for an entry's details: its plain
// extended attributes, while the file is still writable by the restore.
func applyEntryXattrs(path string, m *EntryMeta, o EntryMetaOptions) []string {
	if !o.Xattrs || o.NoPlainXattrs || m == nil || len(m.Xattrs) == 0 {
		return nil
	}
	if applyXattrsOS == nil {
		return []string{entryMetaUnsupported("Extended attributes")}
	}
	return applyXattrsOS(path, m.Xattrs)
}

// applyEntrySecurity is the second step, after owner and mode: file
// capabilities, ACL and quota project id.
func applyEntrySecurity(path string, m *EntryMeta, o EntryMetaOptions) []string {
	if m == nil {
		return nil
	}
	want := (o.Xattrs && m.FCaps != nil) || (o.acls() && !m.ACL.IsEmpty()) || (o.Attributes && m.HasProjID)
	if !want {
		return nil
	}
	if applySecurityOS == nil {
		return []string{entryMetaUnsupported("POSIX ACLs, file capabilities and quota project ids")}
	}
	return applySecurityOS(path, m, o)
}

// applyEntryInitialFlags sets the attributes a new file needs before its
// content (no-copy-on-write and the like).
func applyEntryInitialFlags(f *os.File, m *EntryMeta, o EntryMetaOptions) {
	if o.Attributes && m != nil && m.Flags != 0 && applyInitialFlagsOS != nil {
		applyInitialFlagsOS(f, m.Flags)
	}
}
