//go:build unix && !linux && !freebsd

package pbscommon

import "golang.org/x/sys/unix"

// mknodDevice makes a device node.
func mknodDevice(path string, mode uint32, dev uint64) error {
	return unix.Mknod(path, mode, int(dev))
}
