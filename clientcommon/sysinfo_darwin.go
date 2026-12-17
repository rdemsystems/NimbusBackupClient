//go:build darwin

package clientcommon

import (
	"os"
	"regexp"

	"golang.org/x/sys/unix"
)

var plistVersion = regexp.MustCompile(`<key>ProductVersion</key>\s*<string>([^<]+)</string>`)

func osName() string {
	data, err := os.ReadFile("/System/Library/CoreServices/SystemVersion.plist")
	if err == nil {
		if m := plistVersion.FindSubmatch(data); m != nil {
			return "macOS " + string(m[1])
		}
	}
	return "macOS"
}

func kernelVersion() string {
	if v, err := unix.Sysctl("kern.osrelease"); err == nil {
		return "Darwin " + v
	}
	return "unknown"
}

func systemLocale() string { return "" }

func systemZone() string { return zoneFromFiles() }

func fileSystemOf(path string) string {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return "unknown (" + err.Error() + ")"
	}
	return unix.ByteSliceToString(st.Fstypename[:]) + " (mounted at " + unix.ByteSliceToString(st.Mntonname[:]) + ")"
}
