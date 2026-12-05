//go:build windows

package pbscommon

import (
	"errors"
	"fmt"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The Windows details of the side-car, as the app puts them back
// (gui/restore_meta_windows.go, gui/restore_attrs_windows.go).

func applyXattrs(string, map[string][]byte, bool, bool) error { return nil }

var procAdjustTokenPrivilegesApply = windows.NewLazySystemDLL("advapi32.dll").NewProc("AdjustTokenPrivileges")

// restorePrivilegesOnce switches on, once, the privileges that let an
// elevated restore set any recorded owner. Windows keeps them disabled even
// for an administrator.
var restorePrivilegesOnce = sync.OnceFunc(func() {
	var token windows.Token
	if windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token) != nil {
		return
	}
	defer token.Close()
	for _, name := range []string{"SeRestorePrivilege", "SeTakeOwnershipPrivilege"} {
		var luid windows.LUID
		if windows.LookupPrivilegeValue(nil, windows.StringToUTF16Ptr(name), &luid) != nil {
			continue
		}
		tp := windows.Tokenprivileges{PrivilegeCount: 1}
		tp.Privileges[0] = windows.LUIDAndAttributes{Luid: luid, Attributes: windows.SE_PRIVILEGE_ENABLED}
		_, _, _ = procAdjustTokenPrivilegesApply.Call(uintptr(token), 0, uintptr(unsafe.Pointer(&tp)), uintptr(unsafe.Sizeof(tp)), 0, 0)
	}
})

// applyCreationTime sets the creation time (a FILETIME) of a file or folder,
// a link's own.
func applyCreationTime(path string, created int64) error {
	if created <= 0 {
		return nil
	}
	p, err := windows.UTF16PtrFromString(OSPath(path))
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.FILE_WRITE_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return fmt.Errorf("open for creation time: %w", err)
	}
	defer windows.CloseHandle(h)
	ft := windows.Filetime{LowDateTime: uint32(created), HighDateTime: uint32(created >> 32)}
	return windows.SetFileTime(h, &ft, nil, nil)
}

// applyFileAttrs sets read-only, hidden, system and archive.
func applyFileAttrs(path string, attrs uint32) {
	a := attrs & (0x1 | 0x2 | 0x4 | 0x20)
	if a == 0 {
		a = 0x80 // FILE_ATTRIBUTE_NORMAL
	}
	if p, err := windows.UTF16PtrFromString(OSPath(path)); err == nil {
		_ = windows.SetFileAttributes(p, a)
	}
}

// applySecurity sets the recorded owner, group and DACL. When the owner
// cannot be set here, the rest is set and ErrFileMetaOwnerKept returned.
func applySecurity(path string, entry FileMetaEntry, sddls []string) error {
	if entry.SDDLIdx < 0 || entry.SDDLIdx >= len(sddls) || sddls[entry.SDDLIdx] == "" {
		return errNoSecurity
	}
	sd, err := windows.SecurityDescriptorFromString(sddls[entry.SDDLIdx])
	if err != nil {
		return fmt.Errorf("parse SDDL: %w", err)
	}
	var info windows.SECURITY_INFORMATION
	owner, _, err := sd.Owner()
	if err == nil && owner != nil {
		info |= windows.OWNER_SECURITY_INFORMATION
	} else {
		owner = nil
	}
	group, _, err := sd.Group()
	if err == nil && group != nil {
		info |= windows.GROUP_SECURITY_INFORMATION
	} else {
		group = nil
	}
	dacl, _, err := sd.DACL()
	if err == nil && dacl != nil {
		info |= windows.DACL_SECURITY_INFORMATION
	} else {
		dacl = nil
	}
	if info == 0 {
		return errNoSecurity
	}
	if control, _, err := sd.Control(); err == nil && control&windows.SE_DACL_PROTECTED != 0 && info&windows.DACL_SECURITY_INFORMATION != 0 {
		info |= windows.PROTECTED_DACL_SECURITY_INFORMATION
	}
	restorePrivilegesOnce()
	p := OSPath(path)
	err = windows.SetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, info, owner, group, dacl, nil)
	if err != nil && info&windows.OWNER_SECURITY_INFORMATION != 0 &&
		(errors.Is(err, windows.ERROR_INVALID_OWNER) || errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD)) {
		if windows.SetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, info&^windows.OWNER_SECURITY_INFORMATION, nil, group, dacl, nil) == nil {
			return fmt.Errorf("%w (%s): %v", ErrFileMetaOwnerKept, owner.String(), err)
		}
	}
	if err != nil {
		return fmt.Errorf("SetNamedSecurityInfo: %w", err)
	}
	return nil
}
