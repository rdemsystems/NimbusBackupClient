//go:build freebsd || netbsd

package pbscommon

// gap8AddNFS4User adds an entry letting uid read the file to its NFSv4 ACL,
// in front of the others (setfacl -a 0 u:uid:r::allow).
func gap8AddNFS4User(path string, uid uint32) error {
	es, err := bsdACLGet(path, bsdACLTypeNFS4)
	if err != nil {
		return err
	}
	if len(es) == 0 {
		return errGap8NoNFS4
	}
	const readData, allow = 0x0008, 0x0100 // ACL_READ_DATA, ACL_ENTRY_TYPE_ALLOW
	es = append([]bsdACLEntry{{Tag: aclUser, ID: uid, Perm: readData, EntryType: allow}}, es...)
	return bsdACLSet(path, bsdACLTypeNFS4, es)
}
