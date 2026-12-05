//go:build netbsd

package pbscommon

import (
	"sync"

	"golang.org/x/sys/unix"
)

// NetBSD system call numbers of __acl_get_link and __acl_set_link (NetBSD 10
// and later, sys/sys/syscall.h; golang.org/x/sys/unix does not list them).
const (
	sysACLGetLink = 487
	sysACLSetLink = 488
)

// bsdACLCalls reports whether the kernel has the ACL calls: NetBSD 10.0
// (kern.osrevision 1000000000) added them, and an older kernel answers an
// unknown system call with SIGSYS, which would end the program.
var bsdACLCalls = sync.OnceValue(func() bool {
	rev, err := unix.SysctlUint32("kern.osrevision")
	return err == nil && rev >= 1000000000
})
