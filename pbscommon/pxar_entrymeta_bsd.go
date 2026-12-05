//go:build freebsd || netbsd

// FreeBSD and NetBSD side of the entry details (see pxar_entrymeta.go):
// extended attributes and POSIX.1e ACLs go into the archive in the records the
// official client writes, so the official client and every other build of
// this one read them.
//
//   - The user namespace attributes become XATTR records named "user.<name>",
//     the name Linux gives the same namespace; a restore here puts "user.*"
//     records back in the user namespace. Other names (Linux trusted.* and
//     security.*, macOS names) mean nothing here and are skipped with a note.
//   - A POSIX.1e ACL (UFS mounted with the acls option, NetBSD FFS with
//     posix1eacls) becomes the pxar ACL records, mapped as on Linux
//     (pxar_acl_posix.go).
//   - What the archive cannot hold stays in this client's metadata side-car
//     (filemeta_bsd.go): the system namespace attributes, attributes too large
//     for a record, and NFSv4 ACLs (ZFS, UFS with nfsv4acls), which have no pxar
//     record.
//
// Both systems have the same extattr_*_link(2) calls and, since NetBSD 10,
// the same __acl_*_link calls and struct acl; only the system call numbers
// differ (pxar_acl_freebsd.go, pxar_acl_netbsd.go).

package pbscommon

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

func init() {
	collectEntryMetaOS = bsdCollectEntryMeta
	applyXattrsOS = bsdApplyXattrs
	applySecurityOS = bsdApplySecurity
	// No flags hooks: the BSD file flags (chflags) are not pxar's Linux
	// attributes.
}

// ACL types and limits of sys/acl.h.
const (
	bsdACLTypeAccess  = 2 // ACL_TYPE_ACCESS
	bsdACLTypeDefault = 3 // ACL_TYPE_DEFAULT
	bsdACLTypeNFS4    = 4 // ACL_TYPE_NFS4
	bsdACLMaxEntries  = 254
	bsdACLEveryone    = 0x40 // ACL_EVERYONE, NFSv4 only
)

// bsdACLEntry and bsdACL are struct acl_entry and struct acl of sys/acl.h.
type bsdACLEntry struct {
	Tag       uint32
	ID        uint32
	Perm      uint32
	EntryType uint16
	Flags     uint16
}

type bsdACL struct {
	MaxCnt  uint32
	Cnt     uint32
	Spare   [4]int32
	Entries [bsdACLMaxEntries]bsdACLEntry
}

// bsdACLGet reads one ACL of path, not following a link. A file system
// without that kind of ACL gives nil and no error.
func bsdACLGet(path string, typ int) ([]bsdACLEntry, error) {
	if !bsdACLCalls() {
		return nil, nil
	}
	p, err := unix.BytePtrFromString(path)
	if err != nil {
		return nil, err
	}
	a := &bsdACL{MaxCnt: bsdACLMaxEntries}
	_, _, e := unix.Syscall(sysACLGetLink, uintptr(unsafe.Pointer(p)), uintptr(typ), uintptr(unsafe.Pointer(a)))
	if e != 0 {
		if bsdACLUnsupported(e) {
			return nil, nil
		}
		return nil, e
	}
	if a.Cnt > bsdACLMaxEntries {
		return nil, fmt.Errorf("ACL of %d entries", a.Cnt)
	}
	return append([]bsdACLEntry(nil), a.Entries[:a.Cnt]...), nil
}

// bsdACLSet sets one ACL of path, not following a link.
func bsdACLSet(path string, typ int, es []bsdACLEntry) error {
	if len(es) > bsdACLMaxEntries {
		return fmt.Errorf("ACL of %d entries is too long", len(es))
	}
	if !bsdACLCalls() {
		return unix.ENOSYS
	}
	p, err := unix.BytePtrFromString(path)
	if err != nil {
		return err
	}
	a := &bsdACL{MaxCnt: bsdACLMaxEntries, Cnt: uint32(len(es))}
	copy(a.Entries[:], es)
	_, _, e := unix.Syscall(sysACLSetLink, uintptr(unsafe.Pointer(p)), uintptr(typ), uintptr(unsafe.Pointer(a)))
	if e != 0 {
		return e
	}
	return nil
}

// bsdACLUnsupported: the file system has no ACL of that kind (EINVAL for a
// POSIX.1e ACL on ZFS, EOPNOTSUPP without the mount option, ENOSYS on a NetBSD
// kernel without ACLs).
func bsdACLUnsupported(e error) bool {
	return errors.Is(e, unix.EOPNOTSUPP) || errors.Is(e, unix.EINVAL) || errors.Is(e, unix.ENOSYS) || errors.Is(e, unix.ENOTSUP)
}

func toKernelACL(es []bsdACLEntry) []kernelACLEntry {
	out := make([]kernelACLEntry, 0, len(es))
	for _, e := range es {
		out = append(out, kernelACLEntry{tag: uint16(e.Tag), perm: uint16(e.Perm & 7), id: e.ID})
	}
	return out
}

func fromKernelACL(es []kernelACLEntry) []bsdACLEntry {
	out := make([]bsdACLEntry, 0, len(es))
	for _, e := range es {
		out = append(out, bsdACLEntry{Tag: uint32(e.tag), ID: e.id, Perm: uint32(e.perm)})
	}
	return out
}

// bsdExtattrList lists the names of one namespace of path's extended
// attributes, not following a link. extattr_list_link gives each name after a
// one-byte length.
func bsdExtattrList(path string, ns int) ([]string, error) {
	for tries := 0; tries < 4; tries++ {
		n, err := unix.ExtattrListLink(path, ns, 0, 0)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, nil
		}
		buf := make([]byte, n+64)
		m, err := unix.ExtattrListLink(path, ns, uintptr(unsafe.Pointer(&buf[0])), len(buf))
		if err != nil {
			return nil, err
		}
		if m >= len(buf) {
			continue // grew in between (the list may be cut short)
		}
		return parseExtattrList(buf[:m]), nil
	}
	return nil, unix.ERANGE
}

// parseExtattrList splits a length-prefixed name list.
func parseExtattrList(b []byte) []string {
	var names []string
	for i := 0; i < len(b); {
		l := int(b[i])
		i++
		if l == 0 || i+l > len(b) {
			break
		}
		names = append(names, string(b[i:i+l]))
		i += l
	}
	return names
}

func bsdExtattrGet(path string, ns int, name string) ([]byte, error) {
	for tries := 0; tries < 4; tries++ {
		n, err := unix.ExtattrGetLink(path, ns, name, 0, 0)
		if err != nil {
			return nil, err
		}
		buf := make([]byte, n+1)
		m, err := unix.ExtattrGetLink(path, ns, name, uintptr(unsafe.Pointer(&buf[0])), len(buf))
		if err != nil {
			return nil, err
		}
		if m > n {
			continue // grew in between
		}
		return buf[:m], nil
	}
	return nil, unix.ERANGE
}

func bsdExtattrSet(path string, ns int, name string, v []byte) error {
	var p uintptr
	if len(v) > 0 {
		p = uintptr(unsafe.Pointer(&v[0]))
	}
	_, err := unix.ExtattrSetLink(path, ns, name, p, len(v))
	return err
}

// bsdXattr is one attribute read from a namespace.
type bsdXattr struct {
	ns    int
	name  string // without the namespace
	value []byte
}

// recordName is the attribute's name in the archive and the side-car:
// "user.<name>" or "system.<name>".
func (x bsdXattr) recordName() string {
	if x.ns == unix.EXTATTR_NAMESPACE_SYSTEM {
		return "system." + x.name
	}
	return "user." + x.name
}

// bsdReadXattrs reads path's attributes of both namespaces in the order the
// system lists them. The system namespace needs root; without it, it is left
// out quietly, as the system hides it.
func bsdReadXattrs(path string) (xs []bsdXattr, problems []string, err error) {
	for _, ns := range []int{unix.EXTATTR_NAMESPACE_USER, unix.EXTATTR_NAMESPACE_SYSTEM} {
		names, lerr := bsdExtattrList(path, ns)
		if lerr != nil {
			if errors.Is(lerr, unix.EOPNOTSUPP) || errors.Is(lerr, unix.ENOTSUP) ||
				(ns == unix.EXTATTR_NAMESPACE_SYSTEM && (errors.Is(lerr, unix.EPERM) || errors.Is(lerr, unix.EACCES))) {
				continue
			}
			if ns == unix.EXTATTR_NAMESPACE_USER {
				return nil, nil, fmt.Errorf("listing extended attributes: %w", lerr)
			}
			problems = append(problems, fmt.Sprintf("system extended attributes not listable: %v", lerr))
			continue
		}
		for _, n := range names {
			v, gerr := bsdExtattrGet(path, ns, n)
			switch {
			case gerr == nil:
				xs = append(xs, bsdXattr{ns: ns, name: n, value: v})
			case errors.Is(gerr, unix.ENOATTR):
				// removed while being read
			default:
				x := bsdXattr{ns: ns, name: n}
				problems = append(problems, fmt.Sprintf("extended attribute %s not readable: %v", x.recordName(), gerr))
			}
		}
	}
	return xs, problems, nil
}

// bsdXattrInArchive reports whether the attribute goes in an XATTR record:
// the user namespace, when it fits one.
func bsdXattrInArchive(x bsdXattr) bool {
	n := x.recordName()
	return x.ns == unix.EXTATTR_NAMESPACE_USER && len(n) <= 255 && len(n)+1+len(x.value) <= maxXattrLen
}

func bsdCollectEntryMeta(path string, info os.FileInfo, parentDir string) (*EntryMeta, error) {
	if !info.IsDir() && !info.Mode().IsRegular() {
		return nil, nil
	}
	m := &EntryMeta{}
	xs, problems, err := bsdReadXattrs(path)
	if err != nil {
		return nil, err
	}
	for _, x := range xs {
		if bsdXattrInArchive(x) {
			m.Xattrs = append(m.Xattrs, Xattr{Name: x.recordName(), Value: x.value})
		}
	}
	access, aerr := bsdACLGet(path, bsdACLTypeAccess)
	if aerr != nil {
		problems = append(problems, fmt.Sprintf("ACL not readable: %v", aerr))
	}
	var def []bsdACLEntry
	if info.IsDir() && aerr == nil {
		if def, aerr = bsdACLGet(path, bsdACLTypeDefault); aerr != nil {
			problems = append(problems, fmt.Sprintf("default ACL not readable: %v", aerr))
		}
	}
	ka := toKernelACL(access)
	if !aclIsExtended(ka) {
		ka = nil
	}
	if len(ka) > 0 || len(def) > 0 {
		posixACLFromEntries(ka, toKernelACL(def), info.IsDir(), &m.ACL)
	}
	var perr error
	if len(problems) > 0 {
		perr = &EntryMetaProblems{Notes: problems}
	}
	if m.IsZero() {
		return nil, perr
	}
	return m, perr
}

// bsdApplyXattrs puts "user.*" records back in the user namespace.
func bsdApplyXattrs(path string, xs []Xattr) []string {
	var notes []string
	for _, x := range xs {
		name, ok := strings.CutPrefix(x.Name, "user.")
		if !ok || name == "" {
			notes = append(notes, fmt.Sprintf("extended attribute %s skipped (only user.* names are restored here)", x.Name))
			continue
		}
		if err := bsdExtattrSet(path, unix.EXTATTR_NAMESPACE_USER, name, x.Value); err != nil {
			if errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.ENOTSUP) {
				return append(notes, "extended attributes not restored: the file system does not support them")
			}
			notes = append(notes, fmt.Sprintf("extended attribute %s not restored: %v", x.Name, err))
		}
	}
	return notes
}

// bsdApplySecurity sets the POSIX.1e ACL; file capabilities and quota project
// ids are Linux details with nothing to apply them to here.
func bsdApplySecurity(path string, m *EntryMeta, o EntryMetaOptions) []string {
	var notes []string
	fi, err := os.Lstat(path)
	if err != nil {
		return []string{fmt.Sprintf("details not restored: %v", err)}
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	if o.Xattrs && m.FCaps != nil {
		notes = append(notes, entryMetaUnsupported("File capabilities"))
	}
	if o.Attributes && m.HasProjID {
		notes = append(notes, entryMetaUnsupported("Quota project ids"))
	}
	if !o.acls() || m.ACL.IsEmpty() {
		return notes
	}
	mode := uint32(fi.Mode().Perm())
	if es := accessACLEntries(mode, &m.ACL); es != nil {
		if err := bsdACLSet(path, bsdACLTypeAccess, fromKernelACL(es)); err != nil {
			if bsdACLUnsupported(err) {
				return append(notes, "ACL not restored: the file system does not support POSIX ACLs")
			}
			notes = append(notes, fmt.Sprintf("ACL not restored: %v", err))
		}
	}
	if es := defaultACLEntries(&m.ACL); es != nil && fi.IsDir() {
		if err := bsdACLSet(path, bsdACLTypeDefault, fromKernelACL(es)); err != nil {
			if bsdACLUnsupported(err) {
				return append(notes, "default ACL not restored: the file system does not support POSIX ACLs")
			}
			notes = append(notes, fmt.Sprintf("default ACL not restored: %v", err))
		}
	}
	return notes
}
