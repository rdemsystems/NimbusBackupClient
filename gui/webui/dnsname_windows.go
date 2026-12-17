//go:build windows

package webui

import "golang.org/x/sys/windows"

// fullDNSName is the computer's fully qualified DNS name (name and primary
// DNS suffix), "" when it has none.
func fullDNSName() string {
	n := uint32(256)
	buf := make([]uint16, n)
	if err := windows.GetComputerNameEx(windows.ComputerNameDnsFullyQualified, &buf[0], &n); err != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}
