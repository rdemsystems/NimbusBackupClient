//go:build !darwin

package main

// applyEntryCreationTime puts back the recorded creation time (Windows; a
// no-op where there is none to set). macOS has its own, with nanoseconds.
func applyEntryCreationTime(destPath string, e FileMetaEntry) error {
	return applyCreationTime(destPath, e.Created)
}
