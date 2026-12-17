//go:build !windows

package clientcommon

import (
	"os"
	"strings"
)

// zoneFromFiles is the zone /etc/localtime links to, or /etc/timezone
// names (Linux, macOS, BSD).
func zoneFromFiles() string {
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if i := strings.Index(target, "zoneinfo/"); i >= 0 {
			return target[i+len("zoneinfo/"):]
		}
	}
	if data, err := os.ReadFile("/etc/timezone"); err == nil {
		return strings.TrimSpace(string(data))
	}
	return ""
}
