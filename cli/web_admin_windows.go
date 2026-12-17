//go:build windows

package main

import "golang.org/x/sys/windows"

// isAdministrator: an elevated process (an administrator's prompt opened
// with Run as administrator).
func isAdministrator() bool { return windows.GetCurrentProcessToken().IsElevated() }
