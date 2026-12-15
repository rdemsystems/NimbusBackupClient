//go:build !windows

package pbscommon

import "path/filepath"

// OSPath returns path unchanged: only Windows takes some names (CON, NUL,
// COM1...) for devices, and strips a trailing dot or space (ospath_windows.go).
func OSPath(path string) string { return path }

// LongPath returns path unchanged off Windows.
func LongPath(path string) string { return path }

// APIPath returns path unchanged off Windows.
func APIPath(path string) string { return path }

// AbsPath is filepath.Abs (only Windows tidies names: ospath_windows.go).
func AbsPath(path string) (string, error) { return filepath.Abs(path) }
