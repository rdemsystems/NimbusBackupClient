//go:build linux

package pbscommon

import (
	"os"
	"syscall"
)

// recordsLinuxKinds: on Linux the archive records hard links (each further
// name of a file as a HARDLINK record), FIFOs, sockets and device nodes, as the
// official client does. Elsewhere they are skipped as before.
const recordsLinuxKinds = true

// devIno identifies a file across its names.
type devIno struct{ dev, ino uint64 }

// hardlinkKey returns the file's device and inode when it has more than one
// name (st_nlink > 1), as create.rs keys its HardLinkInfo.
func hardlinkKey(path string, info os.FileInfo) (devIno, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Nlink <= 1 {
		return devIno{}, false
	}
	return devIno{dev: uint64(st.Dev), ino: uint64(st.Ino)}, true
}

// deviceNumbers is a device node's major and minor number.
func deviceNumbers(info os.FileInfo) (major, minor uint64) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0
	}
	return DevMajorMinor(uint64(st.Rdev))
}
