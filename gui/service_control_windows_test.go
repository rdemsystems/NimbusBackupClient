//go:build windows && !service

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// Started through an 8.3 short path, the app named the service in its own
// folder "not the copy beside this app" (found on Windows 7, 25/11/2026).
func TestSameProgram(t *testing.T) {
	dir := t.TempDir()
	long := filepath.Join(dir, "Salvanza Program Files", "salvanza-svc.exe")
	other := filepath.Join(dir, "Salvanza Program Files", "other-svc.exe")
	for _, f := range []string{long, other} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if !sameProgram(long, strings.ToUpper(long)) {
		t.Error("the same path in other case is not the same program")
	}
	if sameProgram(long, other) {
		t.Error("two different files are the same program")
	}
	if sameProgram(long, filepath.Join(dir, "missing.exe")) {
		t.Error("a missing file is the same program")
	}

	buf := make([]uint16, windows.MAX_PATH)
	n, err := windows.GetShortPathName(windows.StringToUTF16Ptr(long), &buf[0], uint32(len(buf)))
	short := windows.UTF16ToString(buf[:n])
	if err != nil || short == "" || strings.EqualFold(short, long) {
		t.Skipf("no 8.3 short name on this volume (%v), the short path case is not tried", err)
	}
	if !sameProgram(short, long) {
		t.Errorf("%s and %s are the same file, but not the same program", short, long)
	}
}
