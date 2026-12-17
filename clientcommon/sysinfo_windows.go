//go:build windows

package clientcommon

import (
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func osName() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE)
	if err != nil {
		return "Windows"
	}
	defer func() { _ = k.Close() }()
	name, _, _ := k.GetStringValue("ProductName")
	display, _, _ := k.GetStringValue("DisplayVersion")
	edition, _, _ := k.GetStringValue("EditionID")
	v := windows.RtlGetVersion()
	// ProductName still says Windows 10 on Windows 11: the build tells.
	if v.BuildNumber >= 22000 && strings.HasPrefix(name, "Windows 10") {
		name = "Windows 11" + strings.TrimPrefix(name, "Windows 10")
	}
	s := strings.TrimSpace(name)
	if display != "" {
		s += " " + display
	}
	if edition != "" && !strings.Contains(s, edition) {
		s += " (" + edition + ")"
	}
	return s
}

func kernelVersion() string {
	v := windows.RtlGetVersion()
	return fmt.Sprintf("Windows NT %d.%d build %d", v.MajorVersion, v.MinorVersion, v.BuildNumber)
}

func systemLocale() string {
	langs, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	if err != nil || len(langs) == 0 {
		return ""
	}
	return "display language " + strings.Join(langs, ", ")
}

func systemZone() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\TimeZoneInformation`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer func() { _ = k.Close() }()
	name, _, _ := k.GetStringValue("TimeZoneKeyName")
	return name
}

func fileSystemOf(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "unknown (" + err.Error() + ")"
	}
	p, err := windows.UTF16PtrFromString(abs)
	if err != nil {
		return "unknown"
	}
	vol := make([]uint16, windows.MAX_PATH+1)
	if err := windows.GetVolumePathName(p, &vol[0], uint32(len(vol))); err != nil {
		return "unknown (" + err.Error() + ")"
	}
	fs := make([]uint16, windows.MAX_PATH+1)
	if err := windows.GetVolumeInformation(&vol[0], nil, 0, nil, nil, nil, &fs[0], uint32(len(fs))); err != nil {
		return "unknown (" + err.Error() + ")"
	}
	kind := ""
	if t := windows.GetDriveType(&vol[0]); t == windows.DRIVE_REMOTE {
		kind = ", network"
	}
	return windows.UTF16ToString(fs) + " (volume " + windows.UTF16ToString(vol) + kind + ")"
}
