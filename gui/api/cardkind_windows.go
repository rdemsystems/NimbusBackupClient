//go:build windows

package api

import (
	"syscall"
	"unsafe"
)

// cardDescriptions are the network adapters' descriptions by interface
// index ("TAP-Windows Adapter V9", "WireGuard Tunnel"), as Windows names
// some adapters only after their location ("Local Area Connection 2").
// IPv4 adapters only (GetAdaptersInfo), which every VPN adapter is.
func cardDescriptions() map[int]string {
	size := uint32(16 * 1024)
	for try := 0; try < 3; try++ {
		buf := make([]byte, size)
		info := (*syscall.IpAdapterInfo)(unsafe.Pointer(&buf[0]))
		err := syscall.GetAdaptersInfo(info, &size)
		if err == syscall.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err != nil {
			return nil
		}
		out := map[int]string{}
		for a := info; a != nil; a = a.Next {
			out[int(a.Index)] = cString(a.Description[:])
		}
		return out
	}
	return nil
}

// cString is a NUL ended byte string.
func cString(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}
