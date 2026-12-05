//go:build freebsd

package pbscommon

import "golang.org/x/sys/unix"

// mknodDevice makes a device node (FreeBSD's mknod takes a 64-bit dev_t).
func mknodDevice(path string, mode uint32, dev uint64) error { return unix.Mknod(path, mode, dev) }
