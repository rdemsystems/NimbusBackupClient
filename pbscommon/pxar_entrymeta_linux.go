//go:build linux

package pbscommon

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Linux side of the entry details (see pxar_entrymeta.go). What is read and
// how follows proxmox-backup pbs-client/src/pxar/create.rs (get_metadata,
// get_xattr_fcaps_acl, get_fcaps, get_acl, process_acl, get_chattr,
// get_fat_attr, get_quota_project_id) and flags.rs (from_magic); what is
// applied and in which order follows pbs-client/src/pxar/metadata.rs.
// POSIX ACLs are read and written as the kernel's own system.posix_acl_*
// attributes, so no ACL library is needed.

func init() {
	collectEntryMetaOS = linuxCollectEntryMeta
	applyXattrsOS = linuxApplyXattrs
	applySecurityOS = linuxApplySecurity
	applyInitialFlagsOS = linuxApplyInitialFlags
	applyFlagsOS = linuxApplyFlags
}

// File system magic numbers (linux/magic.h), for the official client's
// per-file-system feature choice.
const (
	magicMSDOS = 0x4d44
	magicExt4  = 0xEF53
	magicXFS   = 0x58465342
	magicZFS   = 0x2fc12fc1
	magicBtrfs = 0x9123683E
	magicTmpfs = 0x01021994
	magicFUSE  = 0x65735546
)

// fsFeatures is what flags.rs from_magic allows on a file system: extended
// attributes (without them ACLs and file capabilities are not read either,
// since they are found through the attribute list), ACLs, file capabilities
// and the quota project id.
type fsFeatures struct{ xattrs, acl, fcaps, projid, fat bool }

func featuresFor(magic int64) fsFeatures {
	switch magic {
	case magicMSDOS:
		return fsFeatures{fat: true}
	case magicTmpfs:
		return fsFeatures{} // WITH_ACL but no WITH_XATTRS: nothing is read
	case magicFUSE:
		return fsFeatures{xattrs: true, projid: true, fat: true}
	case magicExt4, magicXFS, magicZFS:
		return fsFeatures{xattrs: true, acl: true, fcaps: true, projid: true}
	case magicBtrfs:
		return fsFeatures{xattrs: true, acl: true, fcaps: true}
	default:
		return fsFeatures{xattrs: true, acl: true, fcaps: true}
	}
}

// The walk handles one folder's entries in a row, so the last folder's file
// system is remembered.
var fsCache struct {
	sync.Mutex
	dir   string
	magic int64
	ok    bool
}

func fsMagicOf(dir string) (int64, bool) {
	fsCache.Lock()
	defer fsCache.Unlock()
	if fsCache.dir == dir {
		return fsCache.magic, fsCache.ok
	}
	var st unix.Statfs_t
	err := unix.Statfs(dir, &st)
	fsCache.dir, fsCache.magic, fsCache.ok = dir, int64(st.Type), err == nil
	return fsCache.magic, fsCache.ok
}

// listXattrNames is llistxattr with a growing buffer.
func listXattrNames(path string) ([]string, error) {
	size := 256
	for {
		buf := make([]byte, size)
		n, err := unix.Llistxattr(path, buf)
		if err == unix.ERANGE {
			if size >= 1<<24 {
				return nil, err
			}
			size *= 4
			continue
		}
		if err != nil {
			return nil, err
		}
		return splitXattrNames(buf[:n]), nil
	}
}

// getXattr is lgetxattr with a growing buffer.
func getXattr(path, name string) ([]byte, error) {
	size := 256
	for {
		buf := make([]byte, size)
		n, err := unix.Lgetxattr(path, name, buf)
		if err == unix.ERANGE {
			if size >= 1<<24 {
				return nil, err
			}
			size *= 4
			continue
		}
		if err != nil {
			return nil, err
		}
		return append([]byte{}, buf[:n]...), nil
	}
}

func linuxCollectEntryMeta(path string, info os.FileInfo, parentDir string) (*EntryMeta, error) {
	// Only folders and regular files carry details: the official client
	// opens every other kind with O_PATH, where reading attributes and
	// flags fails quietly (EBADF).
	if !info.IsDir() && !info.Mode().IsRegular() {
		return nil, nil
	}
	magic, ok := fsMagicOf(parentDir)
	feat := featuresFor(magic)
	if !ok {
		feat = featuresFor(0)
	}
	m := &EntryMeta{}
	var problems []string

	if feat.xattrs {
		names, err := listXattrNames(path)
		switch {
		case err == nil:
		case errors.Is(err, unix.EOPNOTSUPP), errors.Is(err, unix.ENOTSUP):
			names = nil
		case errors.Is(err, unix.E2BIG):
			problems = append(problems, "the list of extended attributes is too large to read (E2BIG), none recorded")
			names = nil
		default:
			return nil, fmt.Errorf("listing extended attributes: %w", err)
		}
		readACL := false
		for _, name := range names {
			switch {
			case name == xattrNameFCaps:
				if !feat.fcaps {
					continue
				}
				v, err := getXattr(path, name)
				if err == nil {
					m.FCaps = v
				} else if !errors.Is(err, unix.ENODATA) {
					problems = append(problems, fmt.Sprintf("file capabilities not readable: %v", err))
				}
			case name == xattrNameACLAccess || name == xattrNameACLDefault:
				readACL = true
			case !ValidXattrName(name):
				continue // security.selinux and other system names: not in the archive, as official
			default:
				v, err := getXattr(path, name)
				switch {
				case err == nil:
					m.Xattrs = append(m.Xattrs, Xattr{Name: name, Value: v})
				case errors.Is(err, unix.ENODATA):
					// removed while being read
				case errors.Is(err, unix.E2BIG):
					problems = append(problems, fmt.Sprintf("extended attribute %s too large to read (E2BIG), not recorded", name))
				default:
					problems = append(problems, fmt.Sprintf("extended attribute %s not readable: %v", name, err))
				}
			}
		}
		if readACL && feat.acl {
			if err := readPosixACL(path, info.IsDir(), &m.ACL); err != nil {
				problems = append(problems, fmt.Sprintf("ACL not readable: %v", err))
			}
		}
		// Kept in the order the file system lists them, as create.rs keeps
		// them, so both clients write the same bytes for the same file.
	}

	// Flags and the project id are read through the open file, as the
	// official client does (FS_IOC_GETFLAGS, FAT_IOCTL_GET_ATTRIBUTES,
	// FS_IOC_FSGETXATTR). A file that cannot be opened keeps flags 0.
	if f, err := openForIoctl(path, info.IsDir()); err == nil {
		fd := int(f.Fd())
		if v, err := unix.IoctlGetUint32(fd, unix.FS_IOC_GETFLAGS); err == nil {
			m.Flags |= FlagsFromChattr(uint64(v))
		}
		if magic == magicMSDOS || magic == magicFUSE {
			if v, err := unix.IoctlGetUint32(fd, fatIoctlGetAttributes); err == nil {
				m.Flags |= FlagsFromFatAttr(uint64(v))
			}
		}
		if feat.projid && (magic == magicExt4 || magic == magicXFS || magic == magicZFS || magic == magicFUSE) {
			var fx fsxattr
			if ioctlPtr(fd, fsIocFsGetXattr, unsafe.Pointer(&fx)) == nil && fx.ProjID != 0 {
				m.ProjID, m.HasProjID = uint64(fx.ProjID), true
			}
		}
		f.Close()
	}

	var err error
	if len(problems) > 0 {
		err = &EntryMetaProblems{Notes: problems}
	}
	if m.IsZero() {
		return nil, err
	}
	return m, err
}

// openForIoctl opens a file or folder read-only without following a link and
// without blocking, for the attribute ioctls.
func openForIoctl(path string, dir bool) (*os.File, error) {
	flags := unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC | unix.O_NOATIME
	if dir {
		flags |= unix.O_DIRECTORY
	}
	fd, err := unix.Open(path, flags, 0)
	if err == unix.EPERM {
		// O_NOATIME needs the file's owner (or CAP_FOWNER).
		fd, err = unix.Open(path, flags&^unix.O_NOATIME, 0)
	}
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

// FAT_IOCTL_GET_ATTRIBUTES / FAT_IOCTL_SET_ATTRIBUTES (linux/msdos_fs.h):
// _IOR('r', 0x10, __u32) and _IOW('r', 0x11, __u32).
const (
	fatIoctlGetAttributes = 0x80047210
	fatIoctlSetAttributes = 0x40047211
)

// FS_IOC_FSGETXATTR / FS_IOC_FSSETXATTR (linux/fs.h): _IOR('X', 31, struct
// fsxattr) and _IOW('X', 32, struct fsxattr), the 28-byte struct below, in
// the generic ioctl encoding (x86, ARM, RISC-V).
const (
	fsIocFsGetXattr = 0x801c581f
	fsIocFsSetXattr = 0x401c5820
)

// fsxattr is struct fsxattr (linux/fs.h), for FS_IOC_FSGETXATTR/FSSETXATTR.
type fsxattr struct {
	XFlags     uint32
	ExtSize    uint32
	NExtents   uint32
	ProjID     uint32
	CowExtSize uint32
	Pad        [8]byte
}

func ioctlPtr(fd int, req uint, p unsafe.Pointer) error {
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), uintptr(req), uintptr(p))
	if e != 0 {
		return e
	}
	return nil
}

// Kernel POSIX ACL extended attribute format (linux/posix_acl_xattr.h): a
// 4-byte version (2), then 8-byte entries: tag u16, perm u16, id u32.
const (
	aclXattrVersion = 2
	aclUserObj      = 0x01
	aclUser         = 0x02
	aclGroupObj     = 0x04
	aclGroup        = 0x08
	aclMask         = 0x10
	aclOther        = 0x20
	aclUndefinedID  = 0xffffffff
)

type kernelACLEntry struct {
	tag  uint16
	perm uint16
	id   uint32
}

func parseKernelACL(b []byte) ([]kernelACLEntry, error) {
	if len(b) < 4 || binary.LittleEndian.Uint32(b[:4]) != aclXattrVersion || (len(b)-4)%8 != 0 {
		return nil, fmt.Errorf("unexpected ACL attribute format")
	}
	var out []kernelACLEntry
	for i := 4; i < len(b); i += 8 {
		out = append(out, kernelACLEntry{
			tag:  binary.LittleEndian.Uint16(b[i:]),
			perm: binary.LittleEndian.Uint16(b[i+2:]),
			id:   binary.LittleEndian.Uint32(b[i+4:]),
		})
	}
	return out, nil
}

// readPosixACL fills acl from the access ACL and, for a folder, the default
// ACL, the way process_acl maps libacl's entries: named users and groups
// sorted by id; the access GROUP_OBJ only when there is a mask (the mode's
// group bits then hold the mask); the default ACL's base entries with
// ACLNoMask for an entry that is not set.
func readPosixACL(path string, dir bool, acl *PosixACL) error {
	read := func(name string) ([]kernelACLEntry, error) {
		v, err := getXattr(path, name)
		if err != nil {
			if errors.Is(err, unix.ENODATA) || errors.Is(err, unix.EOPNOTSUPP) {
				return nil, nil
			}
			return nil, err
		}
		return parseKernelACL(v)
	}
	access, err := read(xattrNameACLAccess)
	if err != nil {
		return err
	}
	var groupObj *uint64
	hasMask := false
	acl.Users, acl.Groups, acl.GroupObj = nil, nil, nil
	for _, e := range access {
		p := uint64(e.perm)
		switch e.tag {
		case aclUser:
			acl.Users = append(acl.Users, ACLEntry{ID: uint64(e.id), Perm: p})
		case aclGroup:
			acl.Groups = append(acl.Groups, ACLEntry{ID: uint64(e.id), Perm: p})
		case aclGroupObj:
			v := p
			groupObj = &v
		case aclMask:
			hasMask = true
		}
	}
	if hasMask && groupObj != nil {
		acl.GroupObj = groupObj
	}
	sortACLEntries(acl.Users)
	sortACLEntries(acl.Groups)
	if !dir {
		return nil
	}
	def, err := read(xattrNameACLDefault)
	if err != nil {
		return err
	}
	acl.Default, acl.DefaultUsers, acl.DefaultGroups = nil, nil, nil
	if len(def) == 0 {
		return nil
	}
	d := ACLDefault{UserObj: ACLNoMask, GroupObj: ACLNoMask, Other: ACLNoMask, Mask: ACLNoMask}
	seen := false
	for _, e := range def {
		p := uint64(e.perm)
		switch e.tag {
		case aclUserObj:
			d.UserObj, seen = p, true
		case aclGroupObj:
			d.GroupObj, seen = p, true
		case aclOther:
			d.Other, seen = p, true
		case aclMask:
			d.Mask, seen = p, true
		case aclUser:
			acl.DefaultUsers = append(acl.DefaultUsers, ACLEntry{ID: uint64(e.id), Perm: p})
		case aclGroup:
			acl.DefaultGroups = append(acl.DefaultGroups, ACLEntry{ID: uint64(e.id), Perm: p})
		}
	}
	if seen {
		acl.Default = &d
	}
	sortACLEntries(acl.DefaultUsers)
	sortACLEntries(acl.DefaultGroups)
	return nil
}

// buildKernelACL encodes entries for setxattr, in the order the kernel
// requires (owner, named users, owning group, named groups, mask, other).
func buildKernelACL(userObj uint64, users []ACLEntry, groupObj uint64, groups []ACLEntry, mask uint64, other uint64) []byte {
	b := make([]byte, 4, 4+8*(4+len(users)+len(groups)))
	binary.LittleEndian.PutUint32(b, aclXattrVersion)
	add := func(tag uint16, perm uint64, id uint32) {
		var e [8]byte
		binary.LittleEndian.PutUint16(e[0:], tag)
		binary.LittleEndian.PutUint16(e[2:], uint16(perm&7))
		binary.LittleEndian.PutUint32(e[4:], id)
		b = append(b, e[:]...)
	}
	add(aclUserObj, userObj, aclUndefinedID)
	for _, u := range users {
		add(aclUser, u.Perm, uint32(u.ID))
	}
	add(aclGroupObj, groupObj, aclUndefinedID)
	for _, g := range groups {
		add(aclGroup, g.Perm, uint32(g.ID))
	}
	if mask != ACLNoMask {
		add(aclMask, mask, aclUndefinedID)
	}
	add(aclOther, other, aclUndefinedID)
	return b
}

func isNotSupported(err error) bool {
	return errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.ENOTSUP)
}

// linuxApplyXattrs sets the recorded plain attributes (metadata.rs
// apply_xattrs): names the official client would not store are skipped, and
// on a file system without attributes the rest are left out with one note.
// trusted.* needs root; without it they are skipped with a note.
func linuxApplyXattrs(path string, xs []Xattr) []string {
	var notes []string
	root := os.Geteuid() == 0
	for _, x := range xs {
		if !ValidXattrName(x.Name) || x.Name == xattrNameFCaps {
			notes = append(notes, fmt.Sprintf("extended attribute %s skipped (not a name restored on Linux)", x.Name))
			continue
		}
		if !root && len(x.Name) > 8 && x.Name[:8] == "trusted." {
			notes = append(notes, fmt.Sprintf("extended attribute %s not restored: needs root", x.Name))
			continue
		}
		if err := unix.Lsetxattr(path, x.Name, x.Value, 0); err != nil {
			if isNotSupported(err) {
				return append(notes, "extended attributes not restored: the file system does not support them")
			}
			notes = append(notes, fmt.Sprintf("extended attribute %s not restored: %v", x.Name, err))
		}
	}
	return notes
}

// linuxApplySecurity applies file capabilities, the ACL and the project id
// (metadata.rs add_fcaps, apply_acls, apply_quota_project_id). The access ACL
// is built from the mode the entry has now, so it agrees with the mode a
// restore that does not run as root gave it.
func linuxApplySecurity(path string, m *EntryMeta, o EntryMetaOptions) []string {
	var notes []string
	fi, err := os.Lstat(path)
	if err != nil {
		return []string{fmt.Sprintf("details not restored: %v", err)}
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil // the official client gives links no ACL or capabilities
	}
	root := os.Geteuid() == 0
	if o.Xattrs && m.FCaps != nil {
		switch {
		case !root:
			notes = append(notes, "file capabilities not restored: needs root")
		default:
			if err := unix.Lsetxattr(path, xattrNameFCaps, m.FCaps, 0); err != nil && !isNotSupported(err) {
				notes = append(notes, fmt.Sprintf("file capabilities not restored: %v", err))
			}
		}
	}
	if o.acls() && !m.ACL.IsEmpty() {
		notes = append(notes, applyPosixACL(path, uint32(fi.Mode().Perm()), fi.IsDir(), &m.ACL)...)
	}
	if o.Attributes && m.HasProjID {
		if err := setProjID(path, fi.IsDir(), m.ProjID); err != nil {
			notes = append(notes, fmt.Sprintf("quota project id %d not restored: %v", m.ProjID, err))
		}
	}
	return notes
}

func applyPosixACL(path string, mode uint32, dir bool, a *PosixACL) []string {
	var notes []string
	userObj := uint64(mode>>6) & 7
	groupBits := uint64(mode>>3) & 7
	other := uint64(mode) & 7
	if len(a.Users) > 0 || len(a.Groups) > 0 || a.GroupObj != nil {
		groupObj, mask := groupBits, ACLNoMask
		if a.GroupObj != nil {
			groupObj, mask = *a.GroupObj, groupBits
		} else if len(a.Users) > 0 || len(a.Groups) > 0 {
			// metadata.rs: a missing GROUP_OBJ is reset to the mask's value.
			mask = groupBits
		}
		v := buildKernelACL(userObj, a.Users, groupObj, a.Groups, mask, other)
		if err := unix.Lsetxattr(path, xattrNameACLAccess, v, 0); err != nil {
			if isNotSupported(err) {
				return []string{"ACL not restored: the file system does not support ACLs"}
			}
			notes = append(notes, fmt.Sprintf("ACL not restored: %v", err))
		}
	}
	if d := a.Default; d != nil && dir {
		v := buildKernelACL(d.UserObj, a.DefaultUsers, d.GroupObj, a.DefaultGroups, d.Mask, d.Other)
		if err := unix.Lsetxattr(path, xattrNameACLDefault, v, 0); err != nil {
			if isNotSupported(err) {
				return append(notes, "default ACL not restored: the file system does not support ACLs")
			}
			notes = append(notes, fmt.Sprintf("default ACL not restored: %v", err))
		}
	}
	return notes
}

func setProjID(path string, dir bool, id uint64) error {
	f, err := openForIoctl(path, dir)
	if err != nil {
		return err
	}
	defer f.Close()
	var fx fsxattr
	fd := int(f.Fd())
	if err := ioctlPtr(fd, fsIocFsGetXattr, unsafe.Pointer(&fx)); err != nil {
		return err
	}
	fx.ProjID = uint32(id)
	return ioctlPtr(fd, fsIocFsSetXattr, unsafe.Pointer(&fx))
}

// ioctlUnsupported is metadata.rs errno_is_unsupported: a file system or
// file without attribute support is not an error.
func ioctlUnsupported(err error) bool {
	return errors.Is(err, unix.ENOTTY) || errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EBADF) ||
		errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.EINVAL)
}

// setChattr changes the attribute bits in mask to those of want, keeping the
// others as they are (metadata.rs apply_chattr).
func setChattr(fd int, want, mask uint64) error {
	if want&mask == 0 {
		return nil
	}
	cur, err := unix.IoctlGetUint32(fd, unix.FS_IOC_GETFLAGS)
	if err != nil {
		if ioctlUnsupported(err) {
			return nil
		}
		return err
	}
	attr := (want & mask) | (uint64(cur) &^ mask)
	if uint32(attr) == cur {
		return nil
	}
	v := int(uint32(attr))
	if err := unix.IoctlSetPointerInt(fd, unix.FS_IOC_SETFLAGS, v); err != nil && !ioctlUnsupported(err) {
		return err
	}
	return nil
}

func linuxApplyInitialFlags(f *os.File, flags uint64) {
	_ = setChattr(int(f.Fd()), ChattrFromFlags(flags), chattrInitial)
}

// linuxApplyFlags sets the recorded file attributes and FAT attributes
// (metadata.rs apply_flags). Immutable and append-only need root
// (CAP_LINUX_IMMUTABLE).
func linuxApplyFlags(path string, flags uint64) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !fi.IsDir() && !fi.Mode().IsRegular() {
		return nil
	}
	f, err := openForIoctl(path, fi.IsDir())
	if err != nil {
		return err
	}
	defer f.Close()
	fd := int(f.Fd())
	if err := setChattr(fd, ChattrFromFlags(flags), chattrAll); err != nil {
		if errors.Is(err, unix.EPERM) && flags&(FlagImmutable|FlagAppend) != 0 && os.Geteuid() != 0 {
			return fmt.Errorf("%s needs root", FlagNames(flags&(FlagImmutable|FlagAppend)))
		}
		return err
	}
	if fat := FatAttrFromFlags(flags); fat != 0 {
		v := uint32(fat)
		if err := ioctlPtr(fd, fatIoctlSetAttributes, unsafe.Pointer(&v)); err != nil && !ioctlUnsupported(err) {
			return err
		}
	}
	return nil
}
