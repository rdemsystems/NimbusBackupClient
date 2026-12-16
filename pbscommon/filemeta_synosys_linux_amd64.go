//go:build linux && amd64

package pbscommon

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Synology's own system calls on x86_64 (DSM 7.2, as synoacltool makes them):
// SYNOFStat(fd, 2, buf) fills buf with the file's Synology status, the archive
// bits a little-endian uint32 at byte 164; SYNOArchiveOverwrite(fd, bits) sets
// them. Both work on a file or folder opened read-only, also from a container
// that runs as root without privileges. They are only made on a mount with
// the synoacl option (aclMount), never on another kernel.
const (
	sysSynoFStat            = 820
	sysSynoArchiveOverwrite = 827
	synoFStatArchive        = 2   // SYNOFStat's flag for the archive bits
	synoStatSize            = 512 // larger than the kernel's struct
	synoStatArchiveOff      = 164
)

// linuxSynoSys is the real synoACLSys. The mounts are read again when older
// than mountsFresh, so a service that runs for weeks sees new ones.
type linuxSynoSys struct {
	mu     sync.Mutex
	read   time.Time
	mounts []synoMount
	any    bool
}

const mountsFresh = 30 * time.Second

func newSynoSys() synoACLSys { return &linuxSynoSys{} }

func (s *linuxSynoSys) aclMount(path string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mounts == nil || time.Since(s.read) > mountsFresh {
		s.mounts, s.any = []synoMount{}, false
		if b, err := os.ReadFile("/proc/self/mountinfo"); err == nil {
			s.mounts = parseMountInfo(string(b))
			s.any = anySynoACL(s.mounts)
		}
		s.read = time.Now()
	}
	if !s.any {
		return false
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	return onSynoACLMount(s.mounts, path)
}

func (s *linuxSynoSys) archiveBits(path string, dir bool) (uint32, error) {
	f, err := openForIoctl(path, dir)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	var buf [synoStatSize]byte
	_, _, e := unix.Syscall(sysSynoFStat, f.Fd(), synoFStatArchive, uintptr(unsafe.Pointer(&buf[0])))
	if e != 0 {
		return 0, e
	}
	return binary.LittleEndian.Uint32(buf[synoStatArchiveOff:]), nil
}

func (s *linuxSynoSys) setArchiveBits(path string, dir bool, bits uint32) error {
	f, err := openForIoctl(path, dir)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, _, e := unix.Syscall(sysSynoArchiveOverwrite, f.Fd(), uintptr(bits), 0); e != 0 {
		return e
	}
	return nil
}

func (s *linuxSynoSys) setACL(path string, acl []byte) error {
	return unix.Lsetxattr(path, SynoACLXattr, acl, 0)
}
