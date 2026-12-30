//go:build windows

package main

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
	"pbscommon"
)

// trustedInstallerSID is NT SERVICE\TrustedInstaller, which owns the
// system's own files and links.
const trustedInstallerSID = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"

// systemPlacedLink reports whether the junction or symbolic link p is the
// system's: owned by SYSTEM, the Administrators group or TrustedInstaller
// (the link itself, not where it leads), and not in a folder of the user
// profiles, where a user may make or replace one (C:\Documents and Settings
// is such a link, at the root of the drive).
func systemPlacedLink(p string, _ os.FileInfo) bool {
	if pathWithin(filepath.Dir(p), filepath.Clean(profilesDirectory())) {
		return false
	}
	name, err := windows.UTF16PtrFromString(pbscommon.OSPath(p))
	if err != nil {
		return false
	}
	h, err := windows.CreateFile(name, windows.READ_CONTROL,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil {
		return false
	}
	return owner.IsWellKnown(windows.WinLocalSystemSid) || owner.IsWellKnown(windows.WinBuiltinAdministratorsSid) ||
		owner.String() == trustedInstallerSID
}
