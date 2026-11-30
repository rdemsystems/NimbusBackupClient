//go:build !windows

package snapshot

// RunningUnderWOW64 is false everywhere but Windows.
func RunningUnderWOW64() bool { return false }
