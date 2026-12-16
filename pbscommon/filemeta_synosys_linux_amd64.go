//go:build linux && amd64

package pbscommon

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"sync"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Synology's own system calls on x86_64 (DSM 7.2, as synoacltool makes them):
// SYNOFStat(fd, 2, buf) fills buf with the file's Synology status, the archive
// bits a little-endian uint32 at byte 164; SYNOArchiveOverwrite(fd, bits) sets
// them. Both work on a file or folder opened read-only, also from a container
// that runs as root without privileges. They are only made on a mount with
// the synoacl option, and only once a first SYNOFStat there (probe) answered
// as expected: a container cannot read DSM's version, and another version
// could number its calls otherwise.
const (
	sysSynoFStat            = 820
	sysSynoArchiveOverwrite = 827
	synoFStatArchive        = 2    // SYNOFStat's flag for the archive bits
	synoStatSize            = 4096 // much larger than the kernel's struct
	synoStatArchiveOff      = 164
)

// linuxSynoSys is the real synoACLSys: the mounts, and what the probe found
// on each mount with Synology ACLs.
type linuxSynoSys struct {
	mounts synoMounts
	mu     sync.Mutex
	probed map[string]synoState // mount point -> synoOK or synoUnsupported
}

func newSynoSys() synoACLSys { return &linuxSynoSys{probed: map[string]synoState{}} }

func (s *linuxSynoSys) mountState(path string) (synoState, string) {
	point, acl := s.mounts.find(path)
	if !acl {
		return synoNone, point
	}
	s.mu.Lock()
	st, ok := s.probed[point]
	s.mu.Unlock()
	if ok {
		return st, point
	}
	st, sure := probeSyno(point, path)
	if sure {
		s.mu.Lock()
		s.probed[point] = st
		s.mu.Unlock()
	}
	return st, point
}

// probeSyno makes a first SYNOFStat on the volume: on its mount point, or
// when that cannot be opened (an account that may not read it), on path's
// nearest file or folder that exists. The calls are trusted when it succeeds
// and its answer looks like archive bits (synoProbeSane), and not when it
// fails in a way that means the call itself does not work (synoCallBroken) or
// answers something else; both are remembered (sure). When nothing could be
// opened, or the call was refused (EPERM, EACCES), the answer is synoUnknown
// and the volume is tried again with the next path.
func probeSyno(point, path string) (st synoState, sure bool) {
	try := []string{point}
	for p := resolveExisting(path); pathWithin(p, point) && p != point; p = filepath.Dir(p) {
		try = append(try, p)
	}
	for _, p := range try {
		fi, err := os.Lstat(p)
		if err != nil || !fi.IsDir() && !fi.Mode().IsRegular() {
			continue
		}
		f, err := openForIoctl(p, fi.IsDir())
		if err != nil {
			continue
		}
		bits, e := synoFStat(f)
		_ = f.Close()
		switch {
		case e == 0 && synoProbeSane(bits):
			return synoOK, true
		case e == 0 || synoCallBroken(e):
			return synoUnsupported, true
		default:
			return synoUnknown, false
		}
	}
	return synoUnknown, false
}

func synoFStat(f *os.File) (uint32, unix.Errno) {
	var buf [synoStatSize]byte
	_, _, e := unix.Syscall(sysSynoFStat, f.Fd(), synoFStatArchive, uintptr(unsafe.Pointer(&buf[0])))
	if e != 0 {
		return 0, e
	}
	return binary.LittleEndian.Uint32(buf[synoStatArchiveOff:]), 0
}

func (s *linuxSynoSys) archiveBits(path string, dir bool) (uint32, error) {
	f, err := openForIoctl(path, dir)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	bits, e := synoFStat(f)
	if e != 0 {
		return 0, e
	}
	return bits, nil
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
