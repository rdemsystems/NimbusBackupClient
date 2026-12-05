package pbscommon

// POSIX.1e ACL entries as the systems hand them over, and their mapping to
// and from the pxar ACL records (PosixACL). Linux (system.posix_acl_*
// attributes), FreeBSD and NetBSD (struct acl of __acl_get_link) and Solaris
// (aclent_t of acl(2)) all use the same tag and permission numbers, so one
// mapping serves them all; each system's file only reads and writes its own
// layout.

// ACL entry tags (Linux include/uapi/linux/posix_acl.h, FreeBSD and NetBSD
// sys/acl.h, Solaris sys/acl.h: USER_OBJ, USER, GROUP_OBJ, GROUP, CLASS_OBJ
// for the mask, OTHER_OBJ).
const (
	aclUserObj     = 0x01
	aclUser        = 0x02
	aclGroupObj    = 0x04
	aclGroup       = 0x08
	aclMask        = 0x10
	aclOther       = 0x20
	aclUndefinedID = 0xffffffff
)

// kernelACLEntry is one ACL entry: its tag, its read/write/execute bits
// (4, 2, 1) and, for a named user or group, the uid or gid.
type kernelACLEntry struct {
	tag  uint16
	perm uint16
	id   uint32
}

// aclIsExtended reports whether an access ACL says more than the mode does
// (three entries: owner, owning group, other).
func aclIsExtended(es []kernelACLEntry) bool {
	for _, e := range es {
		switch e.tag {
		case aclUserObj, aclGroupObj, aclOther:
		default:
			return true
		}
	}
	return false
}

// posixACLFromEntries fills acl from an access ACL and, for a folder, the
// default ACL, the way the official client maps libacl's entries (create.rs,
// process_acl): named users and groups sorted by id; the access GROUP_OBJ only
// when there is a mask (the mode's group bits then hold the mask); the default
// ACL's base entries with ACLNoMask for an entry that is not set.
func posixACLFromEntries(access, def []kernelACLEntry, dir bool, acl *PosixACL) {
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
	acl.Default, acl.DefaultUsers, acl.DefaultGroups = nil, nil, nil
	if !dir || len(def) == 0 {
		return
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
}

// aclEntryList lists the entries of one ACL in the order the systems require
// (owner, named users, owning group, named groups, mask, other); mask
// ACLNoMask leaves the mask out.
func aclEntryList(userObj uint64, users []ACLEntry, groupObj uint64, groups []ACLEntry, mask uint64, other uint64) []kernelACLEntry {
	out := make([]kernelACLEntry, 0, 4+len(users)+len(groups))
	add := func(tag uint16, perm uint64, id uint32) {
		out = append(out, kernelACLEntry{tag: tag, perm: uint16(perm & 7), id: id})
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
	return out
}

// accessACLEntries builds the access ACL to set from the recorded records and
// the mode the entry has now (so it agrees with the mode a restore not run as
// root gave it), as metadata.rs apply_acls does; nil when the records hold no
// access ACL.
func accessACLEntries(mode uint32, a *PosixACL) []kernelACLEntry {
	if len(a.Users) == 0 && len(a.Groups) == 0 && a.GroupObj == nil {
		return nil
	}
	userObj := uint64(mode>>6) & 7
	groupBits := uint64(mode>>3) & 7
	other := uint64(mode) & 7
	groupObj, mask := groupBits, ACLNoMask
	if a.GroupObj != nil {
		groupObj, mask = *a.GroupObj, groupBits
	} else {
		// metadata.rs: a missing GROUP_OBJ is reset to the mask's value.
		mask = groupBits
	}
	return aclEntryList(userObj, a.Users, groupObj, a.Groups, mask, other)
}

// defaultACLEntries builds a folder's default ACL from the records; nil when
// there is none.
func defaultACLEntries(a *PosixACL) []kernelACLEntry {
	d := a.Default
	if d == nil {
		return nil
	}
	return aclEntryList(d.UserObj, a.DefaultUsers, d.GroupObj, a.DefaultGroups, d.Mask, d.Other)
}
