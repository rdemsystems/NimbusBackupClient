//go:build !windows

package api

// windowsContainer is only for Windows.
func windowsContainer() bool { return false }
