//go:build unix && !linux

package pbscommon

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"golang.org/x/sys/unix"
)

// extractSpecial creates a FIFO, socket or device node on macOS, the BSDs and
// Solaris, as pxar_special_linux.go does on Linux. These systems create a
// FIFO with mkfifo and a device node with mknod; mknod makes no socket here,
// so a socket is made by binding one to the path and closing it, which leaves
// the socket file as the official client's mknod does. A device node needs
// root.
func (pr *PXARReader) extractSpecial(e PXARTreeEntry, fullPath string, overwrite bool) PXARExtractedFile {
	skip := func(reason string, expected bool) PXARExtractedFile {
		return PXARExtractedFile{Path: fullPath, Skipped: true, Expected: expected, SkipReason: reason}
	}
	kind := uint64(e.Mode) & IFMT
	if (kind == IFCHR || kind == IFBLK) && os.Geteuid() != 0 {
		return skip("device node not restored: only root can create one", true)
	}
	if err := pr.writableDir(filepath.Dir(fullPath)); err != nil {
		return skip(fmt.Sprintf("mkdir parent: %v", err), false)
	}
	if fi, err := os.Lstat(fullPath); err == nil {
		if !overwrite {
			return skip("already exists", true)
		}
		if fi.IsDir() {
			return skip("a directory already exists at this path", false)
		}
		if err := os.Remove(fullPath); err != nil {
			return skip(fmt.Sprintf("remove existing: %v", err), false)
		}
	}
	perm := uint32(e.Mode & 0o7777)
	switch kind {
	case IFIFO:
		if err := unix.Mkfifo(fullPath, perm); err != nil {
			return skip(fmt.Sprintf("mkfifo: %v", err), false)
		}
	case IFSOCK:
		l, err := net.ListenUnix("unix", &net.UnixAddr{Name: fullPath, Net: "unix"})
		if err != nil {
			return skip(fmt.Sprintf("socket not restored on %s: %v", runtime.GOOS, err), false)
		}
		l.SetUnlinkOnClose(false)
		_ = l.Close()
	default:
		major, minor := DevMajorMinor(e.Rdev)
		if err := mknodDevice(fullPath, uint32(kind)|perm, unix.Mkdev(uint32(major), uint32(minor))); err != nil {
			return skip(fmt.Sprintf("mknod: %v", err), false)
		}
	}
	applyModeOwner(fullPath, e.Mode, e.UID, e.GID, pr.restoreOwner && pr.fixedFileMode == 0)
	if !pr.keepNewTimes && (e.ModTimeSet || e.ModTime != 0) {
		t := time.Unix(e.ModTime, int64(e.ModNanos))
		_ = os.Chtimes(fullPath, t, t)
	}
	return PXARExtractedFile{
		Path: fullPath, ArchivePath: e.Path,
		Mode: os.FileMode(e.Mode & 0o777), ModTime: e.ModTime, ModNanos: e.ModNanos, ModTimeSet: e.ModTimeSet,
		RawMode: e.Mode, UID: e.UID, GID: e.GID,
	}
}
