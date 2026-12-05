//go:build unix && !linux

package pbscommon

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// recordsLinuxKinds: macOS, the BSDs and Solaris record hard links, FIFOs,
// sockets and device nodes as Linux does (pxar_links_linux.go), in the
// official client's records.
const recordsLinuxKinds = true

// devIno identifies a file across its names.
type devIno struct{ dev, ino uint64 }

// hardlinkKey returns the file's device and inode when it has more than one
// name.
func hardlinkKey(path string, info os.FileInfo) (devIno, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Nlink <= 1 {
		return devIno{}, false
	}
	return devIno{dev: uint64(st.Dev), ino: uint64(st.Ino)}, true
}

// deviceNumbers is a device node's major and minor number, in this system's
// own split of its device number. The archive's DEVICE record holds them as
// two numbers, so a restore on the same kind of system makes the same node.
func deviceNumbers(info os.FileInfo) (major, minor uint64) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0
	}
	d := uint64(st.Rdev)
	return uint64(unix.Major(d)), uint64(unix.Minor(d))
}
