//go:build windows

package snapshot

import (
	"runtime"
	"testing"
)

// A 64-bit test binary is never under WOW64; a 32-bit one is exactly when
// Windows itself is 64-bit (PROCESSOR_ARCHITEW6432 is set only then).
func TestRunningUnderWOW64(t *testing.T) {
	got := RunningUnderWOW64()
	switch runtime.GOARCH {
	case "amd64", "arm64":
		if got {
			t.Fatal("a 64-bit process reported as running under WOW64")
		}
	case "386":
		t.Logf("386 process, RunningUnderWOW64 = %v", got)
	}
}
