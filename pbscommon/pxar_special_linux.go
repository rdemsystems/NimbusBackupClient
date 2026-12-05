//go:build linux

package pbscommon

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// extractSpecial creates a FIFO, socket or device node with mknod, as the
// official client does (extract.rs extract_special and extract_device), then
// gives it its owner (as root), mode and time. A device node needs root: a
// restore without it skips the node with that reason (the official client
// fails there unless told to ignore device errors).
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
	var dev int
	if kind == IFCHR || kind == IFBLK {
		dev = int(e.Rdev)
	}
	if err := unix.Mknod(fullPath, uint32(kind)|e.Mode&0o7777, dev); err != nil {
		return skip(fmt.Sprintf("mknod: %v", err), false)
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
