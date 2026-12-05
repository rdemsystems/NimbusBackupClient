//go:build solaris

// Solaris and illumos side of the entry details (see pxar_entrymeta.go).
//
//   - Extended attributes on Solaris are named attributes (fsattr(5)): small
//     files in a hidden folder of each file, opened with O_XATTR. They have no
//     namespace; each becomes an XATTR record named "user.<name>", the name
//     Linux and the BSDs give an ordinary user attribute, and a restore here
//     puts "user.*" records back as named attributes. The system attributes
//     (SUNWattr_ro, SUNWattr_rw: the read-only, hidden and other flags) are
//     not plain attributes and are left out, as are other names (Linux
//     trusted.* and security.*, macOS names), skipped with a note on restore.
//   - A POSIX-draft ACL (UFS: aclent_t of acl(2) GETACL) becomes the pxar ACL
//     records, mapped as on Linux (pxar_acl_posix.go).
//   - What the archive cannot hold stays in this client's metadata side-car
//     (filemeta_solaris.go): attributes too large for a record, and NFSv4 ACLs
//     (ZFS, ace_t of ACE_GETACL), for which pxar has no record.
//
// acl(2) is reached in libc as golang.org/x/sys/unix reaches its Solaris
// calls (cgo_import_dynamic and sysvicall6), so no cgo is needed.

package pbscommon

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

//go:cgo_import_dynamic libc_acl acl "libc.so"

//go:linkname solProcACL libc_acl
var solProcACL uintptr

// solSysvicall6 is syscall.sysvicall6 (pxar_entrymeta_solaris_amd64.s).
func solSysvicall6(trap, nargs, a1, a2, a3, a4, a5, a6 uintptr) (r1, r2 uintptr, err syscall.Errno)

func init() {
	collectEntryMetaOS = solarisCollectEntryMeta
	applyXattrsOS = solarisApplyXattrs
	applySecurityOS = solarisApplySecurity
}

// acl(2) commands and limits (sys/acl.h).
const (
	solGetACL       = 1
	solSetACL       = 2
	solGetACLCnt    = 3
	solACEGetACL    = 4
	solACESetACL    = 5
	solACEGetACLCnt = 6
	solMaxACL       = 1024
	solACLDefault   = 0x1000 // ACL_DEFAULT, or'ed into a default entry's type
)

// solAclent is aclent_t; solAce is ace_t (sys/acl.h).
type solAclent struct {
	Type int32
	ID   uint32
	Perm uint16
	_    uint16
}

type solAce struct {
	Who   uint32
	Mask  uint32
	Flags uint16
	Type  uint16
}

func solACLCall(path string, cmd, n int, buf unsafe.Pointer) (int, error) {
	p, err := unix.BytePtrFromString(path)
	if err != nil {
		return -1, err
	}
	r, _, e := solSysvicall6(uintptr(unsafe.Pointer(&solProcACL)), 4, uintptr(unsafe.Pointer(p)), uintptr(cmd), uintptr(n), uintptr(buf), 0, 0)
	if e != 0 {
		return -1, e
	}
	return int(int32(r)), nil
}

// solACLUnsupported: the file system has no ACL of that kind.
func solACLUnsupported(e error) bool {
	return errors.Is(e, unix.ENOSYS) || errors.Is(e, unix.ENOTSUP) || errors.Is(e, unix.EOPNOTSUPP) || errors.Is(e, unix.EINVAL)
}

// solGetAclent reads a POSIX-draft ACL (access and default entries
// together); nil on a file system without them (ZFS).
func solGetAclent(path string) ([]solAclent, error) {
	for tries := 0; tries < 4; tries++ {
		n, err := solACLCall(path, solGetACLCnt, 0, nil)
		if err != nil {
			if solACLUnsupported(err) {
				return nil, nil
			}
			return nil, err
		}
		if n <= 0 || n > solMaxACL {
			return nil, nil
		}
		buf := make([]solAclent, n)
		m, err := solACLCall(path, solGetACL, n, unsafe.Pointer(&buf[0]))
		if errors.Is(err, unix.ENOSPC) {
			continue // grew in between
		}
		if err != nil {
			return nil, err
		}
		return buf[:m], nil
	}
	return nil, unix.ENOSPC
}

// solGetAce reads an NFSv4 ACL (ZFS); nil on a file system without them.
func solGetAce(path string) ([]solAce, error) {
	for tries := 0; tries < 4; tries++ {
		n, err := solACLCall(path, solACEGetACLCnt, 0, nil)
		if err != nil {
			if solACLUnsupported(err) {
				return nil, nil
			}
			return nil, err
		}
		if n <= 0 || n > solMaxACL {
			return nil, nil
		}
		buf := make([]solAce, n)
		m, err := solACLCall(path, solACEGetACL, n, unsafe.Pointer(&buf[0]))
		if errors.Is(err, unix.ENOSPC) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return buf[:m], nil
	}
	return nil, unix.ENOSPC
}

// solSplitAclent splits a POSIX-draft ACL into its access and default
// entries, in the common tag numbering.
func solSplitAclent(es []solAclent) (access, def []kernelACLEntry) {
	for _, e := range es {
		k := kernelACLEntry{tag: uint16(e.Type &^ solACLDefault), perm: e.Perm & 7, id: e.ID}
		if e.Type&solACLDefault != 0 {
			def = append(def, k)
		} else {
			access = append(access, k)
		}
	}
	return access, def
}

// solAccessExtended: Solaris lists a mask (CLASS_OBJ) on every ACL, even a
// file's plain one (whose mask tmpfs and UFS do not keep alike), so an access
// ACL says more than the mode only with named users or groups.
func solAccessExtended(es []kernelACLEntry) bool {
	for _, e := range es {
		if e.tag == aclUser || e.tag == aclGroup {
			return true
		}
	}
	return false
}

// Named attributes.

// solSystemAttr reports the system attribute views, which are not plain
// attributes.
func solSystemAttr(name string) bool {
	return name == "SUNWattr_ro" || name == "SUNWattr_rw"
}

// solOpenAttrDir opens path (not following a link) and its attribute folder.
// A file system without named attributes gives -1, -1 and no error.
func solOpenAttrDir(path string) (base, dir int, err error) {
	base, err = unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, -1, err
	}
	dir, err = unix.Openat(base, ".", unix.O_RDONLY|unix.O_XATTR|unix.O_CLOEXEC, 0)
	if err != nil {
		unix.Close(base)
		if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EOPNOTSUPP) {
			return -1, -1, nil
		}
		return -1, -1, err
	}
	return base, dir, nil
}

// solXattr is one named attribute; big is set when its value is larger than
// the side-car takes (MaxStreamBytes) and was not read.
type solXattr struct {
	name  string
	value []byte
	big   bool
}

// solReadXattrs reads path's named attributes, in the order the system lists
// them.
func solReadXattrs(path string) (xs []solXattr, problems []string, err error) {
	base, dir, err := solOpenAttrDir(path)
	if err != nil {
		return nil, nil, fmt.Errorf("opening the extended attributes: %w", err)
	}
	if dir < 0 {
		return nil, nil, nil
	}
	defer unix.Close(base)
	d := os.NewFile(uintptr(dir), path+"/@")
	defer d.Close()
	names, err := d.Readdirnames(-1)
	if err != nil {
		return nil, nil, fmt.Errorf("listing extended attributes: %w", err)
	}
	for _, n := range names {
		if n == "." || n == ".." || solSystemAttr(n) {
			continue
		}
		fd, oerr := unix.Openat(dir, n, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if oerr != nil {
			problems = append(problems, fmt.Sprintf("extended attribute %s not readable: %v", n, oerr))
			continue
		}
		f := os.NewFile(uintptr(fd), n)
		var st unix.Stat_t
		if unix.Fstat(fd, &st) == nil && st.Mode&unix.S_IFMT != unix.S_IFREG {
			f.Close()
			continue
		}
		v, rerr := io.ReadAll(io.LimitReader(f, MaxStreamBytes+1))
		f.Close()
		switch {
		case rerr != nil:
			problems = append(problems, fmt.Sprintf("extended attribute %s not readable: %v", n, rerr))
		case len(v) > MaxStreamBytes:
			xs = append(xs, solXattr{name: n, big: true})
			problems = append(problems, fmt.Sprintf("extended attribute %s larger than %d bytes, not recorded", n, MaxStreamBytes))
		default:
			xs = append(xs, solXattr{name: n, value: v})
		}
	}
	return xs, problems, nil
}

// solXattrFitsRecord reports whether an attribute goes in an XATTR record.
func solXattrFitsRecord(x solXattr) bool {
	n := "user." + x.name
	return !x.big && len(n) <= 255 && len(n)+1+len(x.value) <= maxXattrLen
}

// solWriteXattrs creates the named attributes on path; value gives each
// one's content. It returns notes on those not written.
func solWriteXattrs(path string, names []string, value func(string) []byte) []string {
	if len(names) == 0 {
		return nil
	}
	base, dir, err := solOpenAttrDir(path)
	if err != nil {
		return []string{fmt.Sprintf("extended attributes not restored: %v", err)}
	}
	if dir < 0 {
		return []string{"extended attributes not restored: the file system does not support them"}
	}
	defer unix.Close(base)
	defer unix.Close(dir)
	var notes []string
	for _, n := range names {
		// Readable and writable by the file's owner only: a named attribute
		// has its own permissions, which the archive does not record.
		fd, err := unix.Openat(dir, n, unix.O_WRONLY|unix.O_CREAT|unix.O_TRUNC|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
		if err != nil {
			notes = append(notes, fmt.Sprintf("extended attribute user.%s not restored: %v", n, err))
			continue
		}
		f := os.NewFile(uintptr(fd), n)
		if _, err := f.Write(value(n)); err != nil {
			notes = append(notes, fmt.Sprintf("extended attribute user.%s not restored: %v", n, err))
		}
		f.Close()
	}
	return notes
}

func solarisCollectEntryMeta(path string, info os.FileInfo, parentDir string) (*EntryMeta, error) {
	if !info.IsDir() && !info.Mode().IsRegular() {
		return nil, nil
	}
	m := &EntryMeta{}
	xs, problems, err := solReadXattrs(path)
	if err != nil {
		// A file this account cannot open (no read permission) still goes
		// in the archive, without its attributes.
		problems = append(problems, err.Error())
	}
	for _, x := range xs {
		if solXattrFitsRecord(x) {
			m.Xattrs = append(m.Xattrs, Xattr{Name: "user." + x.name, Value: x.value})
		}
	}
	es, aerr := solGetAclent(path)
	if aerr != nil {
		problems = append(problems, fmt.Sprintf("ACL not readable: %v", aerr))
	}
	access, def := solSplitAclent(es)
	if !solAccessExtended(access) {
		access = nil
	}
	if !info.IsDir() {
		def = nil
	}
	if len(access) > 0 || len(def) > 0 {
		posixACLFromEntries(access, def, info.IsDir(), &m.ACL)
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

// solarisApplyXattrs puts "user.*" records back as named attributes.
func solarisApplyXattrs(path string, xs []Xattr) []string {
	var notes, names []string
	vals := make(map[string][]byte, len(xs))
	for _, x := range xs {
		n, ok := strings.CutPrefix(x.Name, "user.")
		if !ok || n == "" || strings.Contains(n, "/") || solSystemAttr(n) {
			notes = append(notes, fmt.Sprintf("extended attribute %s skipped (only user.* names are restored here)", x.Name))
			continue
		}
		names = append(names, n)
		vals[n] = x.Value
	}
	return append(notes, solWriteXattrs(path, names, func(n string) []byte { return vals[n] })...)
}

// solarisApplySecurity sets the POSIX-draft ACL. acl(2) SETACL replaces the
// access and default ACL together, so both are built in one list, the access
// part from the mode the entry has now.
func solarisApplySecurity(path string, m *EntryMeta, o EntryMetaOptions) []string {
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
	access := accessACLEntries(mode, &m.ACL)
	if access == nil {
		// Only a default ACL was recorded: the access part is the mode.
		g := uint64(mode>>3) & 7
		access = aclEntryList(uint64(mode>>6)&7, nil, g, nil, g, uint64(mode)&7)
	}
	var es []solAclent
	for _, e := range access {
		es = append(es, solAclent{Type: int32(e.tag), ID: e.id, Perm: e.perm})
	}
	if fi.IsDir() {
		for _, e := range defaultACLEntries(&m.ACL) {
			es = append(es, solAclent{Type: int32(e.tag) | solACLDefault, ID: e.id, Perm: e.perm})
		}
	}
	for i := range es {
		if es[i].ID == aclUndefinedID {
			es[i].ID = 0 // Solaris leaves the id of the base entries 0
		}
	}
	if _, err := solACLCall(path, solSetACL, len(es), unsafe.Pointer(&es[0])); err != nil {
		if solACLUnsupported(err) {
			return append(notes, "ACL not restored: the file system does not support POSIX ACLs")
		}
		notes = append(notes, fmt.Sprintf("ACL not restored: %v", err))
	}
	return notes
}
