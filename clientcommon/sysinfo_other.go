//go:build !linux && !darwin && !windows

package clientcommon

import "runtime"

func osName() string {
	if n := osReleaseName(); n != "" {
		return n
	}
	return runtime.GOOS
}

func kernelVersion() string { return "unknown" }

func systemLocale() string { return "" }

func systemZone() string { return zoneFromFiles() }

func fileSystemOf(path string) string { return fileSystemOfMounts(path) }
