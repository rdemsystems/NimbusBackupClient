//go:build unix

package pbscommon

import (
	"os"
	"syscall"
)

// DefaultModes gives what a restore that leaves permissions out
// (RestoreChoices.IgnorePermissions) wrote the mode a new file (0666) or
// folder (0777) gets under the umask, instead of the recorded one. Links
// have no mode of their own.
func DefaultModes(files []PXARExtractedFile) {
	mask := syscall.Umask(0)
	syscall.Umask(mask)
	for _, f := range files {
		if f.Skipped || f.TimesOnly || f.ArchivePath == "" || f.Mode&os.ModeSymlink != 0 {
			continue
		}
		mode := os.FileMode(0o666)
		if f.IsDir {
			mode = 0o777
		}
		_ = os.Chmod(f.Path, mode&^os.FileMode(mask))
	}
}
