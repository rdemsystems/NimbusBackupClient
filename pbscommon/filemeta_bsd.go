//go:build freebsd || netbsd

package pbscommon

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// FreeBSD and NetBSD details kept in the metadata side-car: the system
// namespace attributes, user ones too large for an XATTR record, and NFSv4
// ACLs (pxar_entrymeta_bsd.go has what goes in the archive).

const nfs4KindHere = NFS4KindBSD

// NFSv4 ACL entry flags that make an ACL say more than the mode
// (sys/acl.h: the inheritance flags, ACL_ENTRY_INHERITED).
const bsdNFS4InheritFlags = 0x0001 | 0x0002 | 0x0004 | 0x0008 | 0x0080

// bsdNFS4Trivial reports whether an NFSv4 ACL holds only owner@, group@ and
// everyone@ entries without inheritance: what the system makes from the mode,
// which the archive's mode already carries.
func bsdNFS4Trivial(es []bsdACLEntry) bool {
	for _, e := range es {
		switch e.Tag {
		case aclUserObj, aclGroupObj, bsdACLEveryone:
		default:
			return false
		}
		if e.Flags&bsdNFS4InheritFlags != 0 {
			return false
		}
	}
	return true
}

// collectOSSidecar returns what of path's details only the side-car can hold:
// the attributes that do not go in the archive and a non-trivial NFSv4 ACL.
// failed is set when something could not be read.
func collectOSSidecar(path string, isDir bool) (xs []Xattr, acl *NFS4ACL, failed bool) {
	all, problems, err := bsdReadXattrs(path)
	failed = err != nil || len(problems) > 0
	for _, x := range all {
		if !bsdXattrInArchive(x) {
			xs = append(xs, Xattr{Name: x.recordName(), Value: x.value})
		}
	}
	es, aerr := bsdACLGet(path, bsdACLTypeNFS4)
	if aerr != nil {
		failed = true
	}
	if len(es) > 0 && !bsdNFS4Trivial(es) {
		acl = &NFS4ACL{Kind: NFS4KindBSD}
		for _, e := range es {
			acl.Entries = append(acl.Entries, NFS4ACE{Tag: e.Tag, ID: e.ID, Perm: e.Perm, Type: e.EntryType, Flags: e.Flags})
		}
	}
	return xs, acl, failed
}

// applyOSSidecarXattrs sets "user.*" and "system.*" attributes (the system
// namespace needs root) and notes the others.
func applyOSSidecarXattrs(path string, names []string, vals map[string][]byte) []string {
	var notes []string
	root := os.Geteuid() == 0
	for _, n := range names {
		ns, name := 0, ""
		if s, ok := strings.CutPrefix(n, "user."); ok {
			ns, name = unix.EXTATTR_NAMESPACE_USER, s
		} else if s, ok := strings.CutPrefix(n, "system."); ok {
			ns, name = unix.EXTATTR_NAMESPACE_SYSTEM, s
		}
		switch {
		case name == "":
			notes = append(notes, fmt.Sprintf("extended attribute %s skipped (not a name restored here)", n))
			continue
		case ns == unix.EXTATTR_NAMESPACE_SYSTEM && !root:
			notes = append(notes, fmt.Sprintf("extended attribute %s not restored: needs root", n))
			continue
		}
		if err := bsdExtattrSet(path, ns, name, vals[n]); err != nil {
			if errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.ENOTSUP) {
				return append(notes, "extended attributes not restored: the file system does not support them")
			}
			notes = append(notes, fmt.Sprintf("extended attribute %s not restored: %v", n, err))
		}
	}
	return notes
}

// applyNFS4ACL sets a recorded NFSv4 ACL.
func applyNFS4ACL(path string, a *NFS4ACL) error {
	es := make([]bsdACLEntry, 0, len(a.Entries))
	for _, e := range a.Entries {
		es = append(es, bsdACLEntry{Tag: e.Tag, ID: e.ID, Perm: e.Perm, EntryType: e.Type, Flags: e.Flags})
	}
	err := bsdACLSet(path, bsdACLTypeNFS4, es)
	if err != nil && bsdACLUnsupported(err) {
		return errors.New("the file system does not support NFSv4 ACLs")
	}
	return err
}
