//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"pbscommon"
)

// runFolderPlaces are the system's folders on Windows: the Windows folder,
// the Program Files folders and ProgramData, and the profiles folder (where
// only who's own profile is not a system folder). They are asked of Windows
// itself (systemFolders), never taken from the environment, which the
// caller sets. A drive's root is found by its path alone: a volume mounted
// in a folder is not taken as a run's folder (checkRunFolder), so it is
// never a root to find.
func runFolderPlaces(who actor) systemPlaces {
	return systemPlaces{
		system: systemFolders(),
		homes:  []string{profilesDirectory()},
		own:    ownHomeOf(who),
	}
}

// systemFolders are the Windows folder (GetWindowsDirectory) and the known
// folders Windows, Program Files (each kind) and ProgramData
// (SHGetKnownFolderPath), and on the Windows folder's drive the usual
// Program Files, Program Files (x86) and ProgramData, as a 32-bit process
// is not told of the 64-bit Program Files. A folder Windows does not give
// is left out.
func systemFolders() []string {
	var sys []string
	if dir, err := windows.GetWindowsDirectory(); err == nil && dir != "" {
		sys = append(sys, dir)
		if vol := filepath.VolumeName(dir); vol != "" {
			for _, name := range []string{"Program Files", "Program Files (x86)", "ProgramData"} {
				sys = append(sys, filepath.Join(vol+`\`, name))
			}
		}
	}
	for _, id := range []*windows.KNOWNFOLDERID{
		windows.FOLDERID_Windows,
		windows.FOLDERID_ProgramFiles,
		windows.FOLDERID_ProgramFilesX86,
		windows.FOLDERID_ProgramFilesX64,
		windows.FOLDERID_ProgramData,
	} {
		if p, err := windows.KnownFolderPath(id, windows.KF_FLAG_DONT_VERIFY); err == nil && p != "" {
			sys = append(sys, p)
		}
	}
	return sys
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
// altogether) as it is. Only a folder that is not there counts as missing:
// any other answer of the system refuses the path.
func runFolderLongPath(clean string) (string, error) {
	exist, rest := clean, ""
	for {
		_, err := os.Lstat(pbscommon.OSPath(exist))
		if err == nil {
			break
		}
		if !os.IsNotExist(err) {
			return "", fmt.Errorf("%s cannot be checked: %v", quotePath(exist), err)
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
