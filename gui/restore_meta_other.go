//go:build !windows && !linux && !darwin
// +build !windows,!linux,!darwin

package main

// applyNTFSMetadata is a no-op on platforms with no real implementation
// (Windows, Linux and macOS have one: see restore_meta_windows.go,
// restore_meta_linux.go and restore_meta_darwin.go).
func applyNTFSMetadata(destPath string, entry FileMetaEntry, sddls []string) error {
	return nil
}

// applyCreationTime: only Windows has a settable creation time.
func applyCreationTime(destPath string, created int64) error { return nil }
