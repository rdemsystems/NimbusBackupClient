//go:build windows

package snapshot

import "golang.org/x/sys/windows"

// RunningUnderWOW64 reports whether this process is a 32-bit program running
// on 64-bit Windows (WOW64). A 64-bit program, and a 32-bit one on 32-bit
// Windows, get false.
func RunningUnderWOW64() bool {
	var wow bool
	if err := windows.IsWow64Process(windows.CurrentProcess(), &wow); err != nil {
		return false
	}
	return wow
}
