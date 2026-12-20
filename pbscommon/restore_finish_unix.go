//go:build unix

package pbscommon

import (
	"os"
	"syscall"
)

// DefaultModes gives what a restore that leaves permissions out
// (RestoreChoices.IgnorePermissions) wrote the mode a new file (0666) or
// folder (0777) gets under the umask, instead of the recorded one. Links
// have no mode of their own, an entry kept in Synology ACL mode
// (KeepACLMode) gets none: a chmod would take it out of ACL mode, and one
// closed out of it (SynoClosed) stays closed (000) for the side-car pass.
func DefaultModes(files []PXARExtractedFile) {
	_ = DefaultModesOf(FileSlice(files))
}

// DefaultModesOf is DefaultModes for any list.
func DefaultModesOf(files RestoredFiles) error {
	mask := syscall.Umask(0)
	syscall.Umask(mask)
	guard := placeGuardOf(files)
	return files.Each(func(_ int, f *PXARExtractedFile) bool {
		if f.Skipped || f.TimesOnly || f.ArchivePath == "" || f.Mode&os.ModeSymlink != 0 || f.KeepACLMode || f.SynoClosed {
			return true
		}
		if guardAsk(guard, f.Path) != "" {
			return true
		}
		mode := os.FileMode(0o666)
		if f.IsDir {
			mode = 0o777
		}
		_ = os.Chmod(f.Path, mode&^os.FileMode(mask))
		return true
	})
}
