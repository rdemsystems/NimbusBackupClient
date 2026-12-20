//go:build !windows

package main

import "path/filepath"

// finalPath is the existing file or folder p with its links followed.
func finalPath(p string) (string, error) {
	return filepath.EvalSymlinks(p)
}

// driveNotReady: no drive letters here (driveNotReady on Windows).
func driveNotReady(error) bool { return false }
