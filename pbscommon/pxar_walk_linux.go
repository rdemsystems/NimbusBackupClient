//go:build linux

package pbscommon

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// walkRulesOS: on Linux a folder backup walks as the official client does
// (pxar_walk.go): virtual file systems are never entered, .pxarexclude files
// are read, and the exclusion patterns are recorded in the archive.
const walkRulesOS = true

// virtualFSMagics are the file systems the official client never archives
// (pbs-client/src/pxar/create.rs is_virtual_file_system, with the numbers of
// proxmox-sys src/linux/magic.rs).
var virtualFSMagics = map[uint32]string{
	0x42494e4d: "binfmt_misc",
	0x63677270: "cgroup2",
	0x0027e0eb: "cgroup",
	0x62656570: "configfs",
	0x64626720: "debugfs",
	0x00001cd1: "devpts",
	0xde5e81e4: "efivarfs",
	0x65735543: "fusectl",
	0x958458f6: "hugetlbfs",
	0x19800202: "mqueue",
	0x6e667364: "nfsd",
	0x00009fa0: "proc",
	0x6165676c: "pstore",
	0x67596969: "rpc_pipefs",
	0x73636673: "securityfs",
	0xf97cff8c: "selinuxfs",
	0x43415d53: "smackfs",
	0x62656572: "sysfs",
}

// virtualFileSystemAt names the virtual file system path is on, or returns
// "" for a real one. The type is compared as 32 bits: Statfs_t.Type is an
// int32 on 32-bit systems, where the larger numbers come out negative.
func virtualFileSystemAt(path string) (string, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return "", err
	}
	return virtualFSMagics[uint32(st.Type)], nil
}

// entryDevice is the device number of the file system an entry is on, from
// its lstat details.
func entryDevice(info os.FileInfo) (uint64, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(st.Dev), true // Dev is not 64 bits everywhere
}

// pathDevice is the device number of the file system path is on, following
// links, as the official client's --include-dev does (stat).
func pathDevice(path string) (uint64, error) {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return 0, err
	}
	return uint64(st.Dev), nil // Dev is not 64 bits everywhere
}

// fsNoDumpFL is FS_NODUMP_FL (linux/fs.h), chattr +d.
const fsNoDumpFL = 0x00000040

// hasNoDumpFlag reports whether a file or folder carries chattr +d. Only
// files and folders can be opened for the flags; other kinds have none.
func hasNoDumpFlag(path string, info os.FileInfo) bool {
	if !info.IsDir() && !info.Mode().IsRegular() {
		return false
	}
	f, err := openForIoctl(path, info.IsDir())
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	v, err := unix.IoctlGetUint32(int(f.Fd()), unix.FS_IOC_GETFLAGS)
	return err == nil && v&fsNoDumpFL != 0
}

// processOwner is the user and group this program runs as, the owner the
// official client gives .pxarexclude-cli so the same user can restore it.
func processOwner() (uint32, uint32) {
	return uint32(os.Getuid()), uint32(os.Getgid())
}
