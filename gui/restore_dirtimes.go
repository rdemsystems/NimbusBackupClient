package main

import (
	"os"
	"runtime"
	"time"

	"pbscommon"
)

// applyDirectoryTimes sets each restored folder's modification time from the
// snapshot. It runs after every file is written because writing into a folder
// changes that folder's own mtime. Deepest folders go first so the order never
// matters, and a failure on one folder is counted, never fatal: the content is
// already safely on disk. onProgress is called at most every 250 ms. A folder
// marked KeepOwnTime (an ancestor of the selection, or one that was already
// there without overwrite) is left as it is.
func applyDirectoryTimes(extracted []pbscommon.PXARExtractedFile, cancelled func() bool, onProgress func(done, total int)) (applied, failed int) {
	applied, failed, _ = applyDirectoryTimesOf(pbscommon.FileSlice(extracted), cancelled, onProgress)
	return applied, failed
}

// applyDirectoryTimesOf is applyDirectoryTimes for any list (one kept on disk
// too): only the folders are read into memory. The error is a failure to read
// the list back.
func applyDirectoryTimesOf(extracted pbscommon.RestoredFiles, cancelled func() bool, onProgress func(done, total int)) (applied, failed int, err error) {
	// A folder recorded at 0 has 1970-01-01, a real time (ModTimeSet).
	dirs, err := pbscommon.DirsForTimes(extracted)
	if err != nil {
		return 0, 0, err
	}

	var last time.Time
	guard := pbscommon.PlaceGuardOf(extracted)
	for n, d := range dirs {
		if cancelled != nil && cancelled() {
			break
		}
		// Asked right before: the folder may have been swapped for a link
		// since it was made (pbscommon.WithPlaceGuard).
		if guard != nil {
			if why := guard(d.Path); why != "" {
				failed++
				writeBackupLog("Folder timestamp not set on " + d.Path + ": " + why)
				continue
			}
		}
		t := time.Unix(d.ModTime, int64(d.ModNanos))
		if err := os.Chtimes(pbscommon.OSPath(d.Path), t, t); err != nil {
			failed++
			writeBackupLog("Folder timestamp apply failed for " + d.Path + ": " + err.Error())
		} else {
			applied++
		}
		if onProgress != nil && time.Since(last) >= 250*time.Millisecond {
			last = time.Now()
			onProgress(n+1, len(dirs))
		}
	}
	return applied, failed, nil
}

// restoreOwnershipEnabled: owners and setuid/setgid/sticky bits are restored
// only for a root restore on Unix (Linux, the BSDs, macOS, Solaris). Archives
// written on Windows record a fixed 1000:1000 and 0777, so applying them for
// an ordinary user would only loosen permissions.
func restoreOwnershipEnabled() bool {
	return runtime.GOOS != "windows" && os.Geteuid() == 0
}
