//go:build windows

package main

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// runFolderPlaces are the system's folders on Windows: %SystemRoot%, the
// Program Files folders and ProgramData, the profiles folder (where only
// who's own profile is not a system folder), and the volume roots.
func runFolderPlaces(who actor) systemPlaces {
	drive := os.Getenv("SystemDrive")
	if drive == "" {
		drive = "C:"
	}
	sys := []string{
		filepath.Join(drive+`\`, "Windows"),
		filepath.Join(drive+`\`, "Program Files"),
		filepath.Join(drive+`\`, "Program Files (x86)"),
		filepath.Join(drive+`\`, "ProgramData"),
	}
	for _, k := range []string{"SystemRoot", "ProgramFiles", "ProgramFiles(x86)", "ProgramW6432", "ProgramData"} {
		if v := os.Getenv(k); v != "" {
			sys = append(sys, v)
		}
	}
	return systemPlaces{
		system:     sys,
		homes:      []string{profilesDirectory()},
		own:        ownHomeOf(who),
		volumeRoot: runFolderVolumeRoot,
	}
}

// runFolderVolumeRoot is the top folder of the volume holding dir: a drive's
// root (C:\), or the folder a volume is mounted in (C:\Mount\Disk2), as
// Windows says for the nearest folder of dir that exists.
func runFolderVolumeRoot(dir string) string {
	d := filepath.Clean(dir)
	for p := d; ; p = filepath.Dir(p) {
		if _, err := os.Lstat(p); err == nil {
			d = p
			break
		}
		if filepath.Dir(p) == p {
			break
		}
	}
	p16, err := windows.UTF16PtrFromString(d)
	if err != nil {
		return rollbackVolumeRoot(dir)
	}
	buf := make([]uint16, windows.MAX_PATH+1)
	if err := windows.GetVolumePathName(p16, &buf[0], uint32(len(buf))); err != nil {
		return rollbackVolumeRoot(dir)
	}
	return filepath.Clean(windows.UTF16ToString(buf))
}

// accountHome is the profile folder of the web page's account: the one
// Windows keeps for its SID, else the profile of its name in the profiles
// folder.
func accountHome(account, sid string) string {
	if sid != "" {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList\`+sid, registry.QUERY_VALUE)
		if err == nil {
			defer k.Close()
			if v, _, err := k.GetStringValue("ProfileImagePath"); err == nil {
				if exp, err := registry.ExpandString(v); err == nil && exp != "" {
					return exp
				}
			}
		}
	}
	name := accountUserPart(account)
	if name == "" {
		return ""
	}
	return filepath.Join(profilesDirectory(), name)
}
