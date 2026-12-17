//go:build windows

package api

import "syscall"

// windowsContainer reports a Windows container: only they have the
// ContainerType value under HKLM\SYSTEM\CurrentControlSet\Control.
func windowsContainer() bool {
	path, err := syscall.UTF16PtrFromString(`SYSTEM\CurrentControlSet\Control`)
	if err != nil {
		return false
	}
	var k syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, path, 0, syscall.KEY_QUERY_VALUE|keyWOW6464Key, &k) != nil {
		return false
	}
	defer func() { _ = syscall.RegCloseKey(k) }()
	name, err := syscall.UTF16PtrFromString("ContainerType")
	if err != nil {
		return false
	}
	// Only whether it is there: no data asked for, so any type and size do.
	var typ, size uint32
	return syscall.RegQueryValueEx(k, name, nil, &typ, nil, &size) == nil
}
