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
		return PXARExtractedFile{Path: fullPath, Skipped: true, Expected: expected, Ext: &PXARFileExtras{SkipReason: reason}}
	}
	kind := uint64(e.Mode) & IFMT
	if (kind == IFCHR || kind == IFBLK) && os.Geteuid() != 0 {
		return skip("device node not restored: only root can create one", true)
	}
	if err := pr.writableDir(filepath.Dir(fullPath)); err != nil {
		return skip(fmt.Sprintf("mkdir parent: %v", err), false)
	}
	// Asked whether or not something is there: a worker may still be writing it.
	if why := pr.caseClash(fullPath); why != "" {
		return skip(why, false)
	}
	if !pr.claimEFSName(fullPath) {
		return skip(efsNameClash(fullPath), false)
	}
	replace := false
	if fi, err := os.Lstat(fullPath); err == nil {
		if why, expected := pr.inTheWay(e.Path, fullPath, overwrite); why != "" {
			return skip(why, expected)
		}
		if fi.IsDir() {
			return skip("a directory already exists at this path", false)
		}
		replace = true
	}
	perm := uint32(e.Mode & 0o7777)
	mk := func() error {
		switch kind {
		case IFIFO:
			if err := unix.Mkfifo(fullPath, perm); err != nil {
				return fmt.Errorf("mkfifo: %w", err)
			}
		case IFSOCK:
			l, err := net.ListenUnix("unix", &net.UnixAddr{Name: fullPath, Net: "unix"})
			if err != nil {
				return fmt.Errorf("socket not restored on %s: %w", runtime.GOOS, err)
			}
			l.SetUnlinkOnClose(false)
			_ = l.Close()
		default:
			major, minor := DevMajorMinor(e.Rdev)
			if err := mknodDevice(fullPath, uint32(kind)|perm, unix.Mkdev(uint32(major), uint32(minor))); err != nil {
				return fmt.Errorf("mknod: %w", err)
			}
		}
		return nil
	}
	if replace {
		node := mk
		mk = func() error { return ReplaceWith(fullPath, node) }
	}
	if err := mk(); err != nil {
		return skip(err.Error(), false)
	}
	pr.noteCaseName(fullPath)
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
