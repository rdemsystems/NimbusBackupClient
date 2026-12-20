//go:build !windows

package pbscommon

import (
	"fmt"
	"os"
	"path/filepath"
)

// storesWindowsLinks is false off Windows: a Unix backup keeps symbolic
// links through posixFidelity (writeSymlink).
const storesWindowsLinks = false

// isLinkEntry reports whether fi (from os.Lstat) is a symbolic link. On
// Windows junctions count too (link_windows.go).
func isLinkEntry(_ string, fi os.FileInfo) bool {
	return fi.Mode()&os.ModeSymlink != 0
}

// linkTargetRemote: a link's target is never looked at off Windows to decide
// its kind (link_windows.go).
func linkTargetRemote(string) bool { return false }

// linkTargetPath is where a symbolic link at link leading to target points:
// target itself when absolute, else beside the link.
func linkTargetPath(link, target string) string {
	if filepath.IsAbs(target) {
		return filepath.Clean(target)
	}
	return filepath.Join(filepath.Dir(link), target)
}

// writeWindowsLink is only reached on Windows (storesWindowsLinks).
func (a *PXARArchive) writeWindowsLink(path, _ string, _ os.FileInfo) (CatalogFile, error) {
	return CatalogFile{}, fmt.Errorf("windows link %s outside Windows", path)
}

// createWindowsLink is only reached on Windows (deferWindowsLinks).
func (pr *PXARReader) createWindowsLink(_ PXARTreeEntry, fullPath string, _ bool) PXARExtractedFile {
	return PXARExtractedFile{Path: fullPath, Skipped: true, Ext: &PXARFileExtras{SkipReason: "windows link outside Windows"}}
}
