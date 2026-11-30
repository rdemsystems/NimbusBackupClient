//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// Opt-in (PBS_LIVE_SHELLEXEC=1; run as an administrator, where "runas" asks
// nothing): ShellExecuteExW really takes shellExecInfo on this build (32-bit
// or 64-bit) and hands the started process back in HProcess, the last field,
// so every offset before it is right too. cmd /c exit 7 must end with 7.
func TestLiveShellExecuteRunas(t *testing.T) {
	if os.Getenv("PBS_LIVE_SHELLEXEC") != "1" {
		t.Skip("set PBS_LIVE_SHELLEXEC=1 to run")
	}
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	h, err := shellExecuteRunas(filepath.Join(sys, "cmd.exe"), "/c exit 7")
	if err != nil {
		t.Fatalf("shellExecuteRunas: %v", err)
	}
	if h == 0 {
		t.Fatal("no process handle came back in HProcess")
	}
	defer windows.CloseHandle(h)
	if ev, err := windows.WaitForSingleObject(h, 30000); err != nil || ev != windows.WAIT_OBJECT_0 {
		t.Fatalf("waiting for the process: %v (event %d)", err, ev)
	}
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		t.Fatal(err)
	}
	if code != 7 {
		t.Fatalf("exit code %d from the process in HProcess, want 7", code)
	}
}
