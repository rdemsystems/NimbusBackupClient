//go:build windows

package main

import "golang.org/x/sys/windows"

// debugIsAdmin: an elevated process (an administrator's prompt opened with
// Run as administrator).
func debugIsAdmin() bool { return windows.GetCurrentProcessToken().IsElevated() }
