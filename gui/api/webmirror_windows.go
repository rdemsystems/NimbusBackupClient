//go:build windows

package api

import (
	"fmt"
	"syscall"
	"unsafe"
)

// The registry calls, from advapi32 directly: this package has no
// dependencies, and the standard library's syscall has no RegCreateKeyEx or
// RegSetValueEx.
var (
	advapi32         = syscall.NewLazyDLL("advapi32.dll")
	procRegCreateKey = advapi32.NewProc("RegCreateKeyExW")
	procRegSetValue  = advapi32.NewProc("RegSetValueExW")
)

const (
	keyWOW6464Key = 0x0100
	regDWORD      = 4
)

// WebMirrorKey is the registry key (under HKLM, 64-bit view) where the web
// interface's on and network are mirrored for the Windows installer, which
// shows them on its Start at sign-in page: SOFTWARE\<brand folder>\WebUI.
func WebMirrorKey(folder string) string { return `SOFTWARE\` + folder + `\WebUI` }

// MirrorWebSettings writes w's Enabled and Network (DWORD 1 or 0) to the
// mirror. config.json is the setting; the mirror only follows it.
func MirrorWebSettings(folder string, w WebSettings) error {
	path, err := syscall.UTF16PtrFromString(WebMirrorKey(folder))
	if err != nil {
		return err
	}
	var k syscall.Handle
	r, _, _ := procRegCreateKey.Call(uintptr(syscall.HKEY_LOCAL_MACHINE), uintptr(unsafe.Pointer(path)), 0, 0, 0,
		uintptr(syscall.KEY_SET_VALUE|keyWOW6464Key), 0, uintptr(unsafe.Pointer(&k)), 0)
	if r != 0 {
		return fmt.Errorf("web interface mirror: %w", syscall.Errno(r))
	}
	defer func() { _ = syscall.RegCloseKey(k) }()
	for _, v := range []struct {
		name string
		on   bool
	}{{"Enabled", w.Enabled}, {"Network", w.Network}} {
		name, err := syscall.UTF16PtrFromString(v.name)
		if err != nil {
			return err
		}
		var d uint32
		if v.on {
			d = 1
		}
		r, _, _ := procRegSetValue.Call(uintptr(k), uintptr(unsafe.Pointer(name)), 0, regDWORD, uintptr(unsafe.Pointer(&d)), 4)
		if r != 0 {
			return fmt.Errorf("web interface mirror: %s: %w", v.name, syscall.Errno(r))
		}
	}
	return nil
}

// ReadWebMirror reads the mirror; ok is false when it is not all there.
func ReadWebMirror(folder string) (enabled, network, ok bool) {
	path, err := syscall.UTF16PtrFromString(WebMirrorKey(folder))
	if err != nil {
		return false, false, false
	}
	var k syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, path, 0, syscall.KEY_QUERY_VALUE|keyWOW6464Key, &k) != nil {
		return false, false, false
	}
	defer func() { _ = syscall.RegCloseKey(k) }()
	get := func(n string) (bool, bool) {
		name, err := syscall.UTF16PtrFromString(n)
		if err != nil {
			return false, false
		}
		var typ, d uint32
		size := uint32(4)
		if syscall.RegQueryValueEx(k, name, nil, &typ, (*byte)(unsafe.Pointer(&d)), &size) != nil || typ != regDWORD {
			return false, false
		}
		return d != 0, true
	}
	e, ok1 := get("Enabled")
	n, ok2 := get("Network")
	return e, n, ok1 && ok2
}
