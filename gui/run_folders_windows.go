//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"pbscommon"
)

// runFolderPlaces are the system's folders on Windows: %SystemRoot%, the
// Program Files folders and ProgramData, and the profiles folder (where only
// who's own profile is not a system folder). A drive's root is found by its
// path alone: a volume mounted in a folder is not taken as a run's folder
// (checkRunFolder), so it is never a root to find.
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
		system: sys,
		homes:  []string{profilesDirectory()},
		own:    ownHomeOf(who),
	}
}

// runFolderMountedVolume reports whether dir, a reparse point, is a folder
// a volume is mounted in (Windows has a volume for it), rather than a
// junction or link to another folder.
func runFolderMountedVolume(dir string) bool {
	p := dir
	if !strings.HasSuffix(p, `\`) {
		p += `\`
	}
	p16, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return false
	}
	buf := make([]uint16, windows.MAX_PATH+1)
	return windows.GetVolumeNameForVolumeMountPoint(p16, &buf[0], uint32(len(buf))) == nil
}

// runFolderLongPath is clean, a cleaned path on a drive, as Windows names
// it: each short (8.3) name of the folders that exist in its long form
// (GetLongPathName), the part that does not exist (a folder deleted
// altogether) as it is.
func runFolderLongPath(clean string) (string, error) {
	exist, rest := clean, ""
	for {
		if _, err := os.Lstat(pbscommon.OSPath(exist)); err == nil {
			break
		}
		parent := filepath.Dir(exist)
		if parent == exist {
			return clean, nil // not even the drive is there: mapImageFolder says so
		}
		rest = filepath.Join(filepath.Base(exist), rest)
		exist = parent
	}
	call := pbscommon.APIPath(exist)
	p16, err := windows.UTF16PtrFromString(call)
	if err != nil {
		return "", err
	}
	n := uint32(windows.MAX_PATH + 1)
	var long string
	for {
		buf := make([]uint16, n)
		got, err := windows.GetLongPathName(p16, &buf[0], n)
		if err != nil {
			return "", err
		}
		if got < n {
			long = windows.UTF16ToString(buf[:got])
			break
		}
		n = got + 1
	}
	if call != exist {
		// The \\?\ form went in (a long path): the plain one comes back.
		long = strings.TrimPrefix(long, `\\?\`)
	}
	if rest != "" {
		long = filepath.Join(long, rest)
	}
	return long, nil
}

// ownAccountHome is the profile folder Windows has for the account this
// process runs as, found by the SID of its token ("" when none).
func ownAccountHome() string {
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || tu.User.Sid == nil {
		return ""
	}
	return profileOfSID(tu.User.Sid.String())
}

// accountHome is the profile folder of the web page's account: the one
// Windows keeps for its SID. Without a SID (or a profile for it) it is not
// known, and every profile counts as someone else's: a name alone may be
// another account's (a domain account and a local one alike).
func accountHome(_, sid string) string {
	if sid == "" {
		return ""
	}
	return profileOfSID(sid)
}
