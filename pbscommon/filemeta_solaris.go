//go:build solaris

package pbscommon

import (
	"errors"
	"fmt"
	"strings"
	"unsafe"
)

// Solaris and illumos details kept in the metadata side-car: named
// attributes too large for an XATTR record, and NFSv4 ACLs (ZFS)
// (pxar_entrymeta_solaris.go has what goes in the archive).

const nfs4KindHere = NFS4KindSolaris

// ace_t flags (sys/acl.h): who an entry is for, and the inheritance flags
// (file, directory, no propagate, inherit only, inherited).
const (
	solAceOwner        = 0x1000
	solAceGroup        = 0x2000
	solAceEveryone     = 0x4000
	solAceInheritFlags = 0x0001 | 0x0002 | 0x0004 | 0x0008 | 0x0080
)

// solAceTrivial reports whether an NFSv4 ACL holds only owner@, group@ and
// everyone@ entries without inheritance: what ZFS makes from the mode.
func solAceTrivial(es []solAce) bool {
	for _, e := range es {
		if e.Flags&(solAceOwner|solAceGroup|solAceEveryone) == 0 || e.Flags&solAceInheritFlags != 0 {
			return false
		}
	}
	return true
}

func collectOSSidecar(path string, isDir bool) (xs []Xattr, acl *NFS4ACL, failed bool) {
	all, problems, err := solReadXattrs(path)
	failed = err != nil || len(problems) > 0
	for _, x := range all {
		if !x.big && !solXattrFitsRecord(x) {
			xs = append(xs, Xattr{Name: "user." + x.name, Value: x.value})
		}
	}
	es, aerr := solGetAce(path)
	if aerr != nil {
		failed = true
	}
	if len(es) > 0 && !solAceTrivial(es) {
		acl = &NFS4ACL{Kind: NFS4KindSolaris}
		for _, e := range es {
			acl.Entries = append(acl.Entries, NFS4ACE{ID: e.Who, Perm: e.Mask, Type: e.Type, Flags: e.Flags})
		}
	}
	return xs, acl, failed
}

func applyOSSidecarXattrs(path string, names []string, vals map[string][]byte) []string {
	var notes, plain []string
	for _, n := range names {
		s, ok := strings.CutPrefix(n, "user.")
		if !ok || s == "" || strings.Contains(s, "/") || solSystemAttr(s) {
			notes = append(notes, fmt.Sprintf("extended attribute %s skipped (not a name restored here)", n))
			continue
		}
		plain = append(plain, s)
	}
	return append(notes, solWriteXattrs(path, plain, func(s string) []byte { return vals["user."+s] })...)
}

func applyNFS4ACL(path string, a *NFS4ACL) error {
	if len(a.Entries) == 0 {
		return nil
	}
	es := make([]solAce, 0, len(a.Entries))
	for _, e := range a.Entries {
		es = append(es, solAce{Who: e.ID, Mask: e.Perm, Flags: e.Flags, Type: e.Type})
	}
	_, err := solACLCall(path, solACESetACL, len(es), unsafe.Pointer(&es[0]))
	if err != nil && solACLUnsupported(err) {
		return errors.New("the file system does not support NFSv4 ACLs")
	}
	return err
}
