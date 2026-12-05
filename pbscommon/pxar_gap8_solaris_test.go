//go:build solaris

package pbscommon

import "unsafe"

// gap8AddNFS4User adds an entry letting uid read the file to its NFSv4 ACL,
// in front of the others (chmod A0+user:uid:read_data:allow).
func gap8AddNFS4User(path string, uid uint32) error {
	es, err := solGetAce(path)
	if err != nil {
		return err
	}
	if len(es) == 0 {
		return errGap8NoNFS4
	}
	const readData, allow = 0x0001, 0 // ACE_READ_DATA, ACE_ACCESS_ALLOWED_ACE_TYPE
	es = append([]solAce{{Who: uid, Mask: readData, Type: allow}}, es...)
	_, err = solACLCall(path, solACESetACL, len(es), unsafe.Pointer(&es[0]))
	return err
}
