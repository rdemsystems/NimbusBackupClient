//go:build freebsd

package pbscommon

// FreeBSD system call numbers of __acl_get_link and __acl_set_link
// (sys/sys/syscall.h; golang.org/x/sys/unix SYS___ACL_GET_LINK, SET_LINK).
const (
	sysACLGetLink = 425
	sysACLSetLink = 426
)

// bsdACLCalls: every FreeBSD this client runs on has the calls.
func bsdACLCalls() bool { return true }
