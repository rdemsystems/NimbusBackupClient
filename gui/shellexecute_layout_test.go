package main

import (
	"testing"
	"unsafe"
)

// The struct is passed straight to ShellExecuteExW, so its layout must match
// SHELLEXECUTEINFOW exactly: cbSize is validated first, so a wrong size makes
// the call fail with ERROR_INVALID_PARAMETER and no UAC prompt: the failure
// reported as "elevation asks nothing at all". Checked for the 64-bit build
// (112 bytes) and the 32-bit one (60 bytes).
func TestShellExecInfoLayout(t *testing.T) {
	type field struct {
		name  string
		off64 uintptr
		off32 uintptr
	}
	want := []field{
		{"CbSize", 0, 0},
		{"FMask", 4, 4},
		{"Hwnd", 8, 8},
		{"LpVerb", 16, 12},
		{"LpFile", 24, 16},
		{"LpParameters", 32, 20},
		{"LpDirectory", 40, 24},
		{"NShow", 48, 28},
		{"HInstApp", 56, 32},
		{"LpIDList", 64, 36},
		{"LpClass", 72, 40},
		{"HkeyClass", 80, 44},
		{"DwHotKey", 88, 48},
		{"HMonitor", 96, 52},
		{"HProcess", 104, 56},
	}
	got := map[string]uintptr{
		"CbSize":       unsafe.Offsetof(shellExecInfo{}.CbSize),
		"FMask":        unsafe.Offsetof(shellExecInfo{}.FMask),
		"Hwnd":         unsafe.Offsetof(shellExecInfo{}.Hwnd),
		"LpVerb":       unsafe.Offsetof(shellExecInfo{}.LpVerb),
		"LpFile":       unsafe.Offsetof(shellExecInfo{}.LpFile),
		"LpParameters": unsafe.Offsetof(shellExecInfo{}.LpParameters),
		"LpDirectory":  unsafe.Offsetof(shellExecInfo{}.LpDirectory),
		"NShow":        unsafe.Offsetof(shellExecInfo{}.NShow),
		"HInstApp":     unsafe.Offsetof(shellExecInfo{}.HInstApp),
		"LpIDList":     unsafe.Offsetof(shellExecInfo{}.LpIDList),
		"LpClass":      unsafe.Offsetof(shellExecInfo{}.LpClass),
		"HkeyClass":    unsafe.Offsetof(shellExecInfo{}.HkeyClass),
		"DwHotKey":     unsafe.Offsetof(shellExecInfo{}.DwHotKey),
		"HMonitor":     unsafe.Offsetof(shellExecInfo{}.HMonitor),
		"HProcess":     unsafe.Offsetof(shellExecInfo{}.HProcess),
	}
	is64 := unsafe.Sizeof(uintptr(0)) == 8
	for _, f := range want {
		w := f.off32
		if is64 {
			w = f.off64
		}
		if got[f.name] != w {
			t.Errorf("shellExecInfo.%s at offset %d, SHELLEXECUTEINFOW has it at %d",
				f.name, got[f.name], w)
		}
	}

	// ShellExecuteExW rejects any other size before looking at a single field.
	wantSize := uintptr(60)
	if is64 {
		wantSize = 112
	}
	if size := unsafe.Sizeof(shellExecInfo{}); size != wantSize {
		t.Errorf("sizeof(shellExecInfo) = %d, want %d (SHELLEXECUTEINFOW)", size, wantSize)
	}
}
