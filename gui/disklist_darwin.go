//go:build darwin

package main

import "errors"

// listPhysicalDisks: disk backups are Windows and Linux only. This lets the
// package build for macOS, so its tests (and the restore code they cover)
// can run there.
func listPhysicalDisks() ([]PhysicalDiskInfo, error) {
	return nil, errors.New("disk backups are not available on macOS")
}
