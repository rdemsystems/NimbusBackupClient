//go:build windows

package main

import (
	"syscall"

	"pbscommon"
)

// clearReadOnly lets an existing read-only file be replaced.
func clearReadOnly(path string) {
	p, err := syscall.UTF16PtrFromString(pbscommon.OSPath(path))
	if err != nil {
		return
	}
	if a, err := syscall.GetFileAttributes(p); err == nil && a&1 != 0 {
		_ = syscall.SetFileAttributes(p, a&^1)
	}
}
