//go:build linux

package clientcommon

import (
	"os"
	"strings"
)

func osName() string {
	if n := osReleaseName(); n != "" {
		return n
	}
	return "Linux"
}

func kernelVersion() string {
	data, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return "unknown"
	}
	return "Linux " + strings.TrimSpace(string(data))
}

func systemLocale() string { return "" }

func systemZone() string { return zoneFromFiles() }

func fileSystemOf(path string) string { return fileSystemOfMounts(path) }
