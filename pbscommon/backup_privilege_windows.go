//go:build windows

package pbscommon

import (
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The backup privilege. An administrator, and the SYSTEM account the service
// runs as, hold SeBackupPrivilege, but Windows keeps it disabled until a
// program switches it on. With it on, and a file opened with
// FILE_FLAG_BACKUP_SEMANTICS, Windows skips the permission check on the open,
// so a file the account has no right to read is still backed up with its
// content, permissions, attributes, streams and extended attributes. Without
// the privilege nothing changes: files are opened as before.

var backupPrivState atomic.Int32 // 0 not tried, 1 enabled, 2 not available
var backupPrivMu sync.Mutex

// EnableBackupPrivilege switches SeBackupPrivilege on for this process (once)
// and reports whether it is on. It is safe to call from every backup run.
func EnableBackupPrivilege() bool {
	switch backupPrivState.Load() {
	case 1:
		return true
	case 2:
		return false
	}
	backupPrivMu.Lock()
	defer backupPrivMu.Unlock()
	if backupPrivState.Load() != 0 {
		return backupPrivState.Load() == 1
	}
	if enablePrivilege("SeBackupPrivilege") {
		backupPrivState.Store(1)
		return true
	}
	backupPrivState.Store(2)
	return false
}

// BackupPrivilegeActive reports whether SeBackupPrivilege is on for this
// process (EnableBackupPrivilege was called and the token holds it).
func BackupPrivilegeActive() bool { return backupPrivState.Load() == 1 }

var secPrivState atomic.Int32 // 0 not tried, 1 enabled, 2 not available
var secPrivMu sync.Mutex

// EnableSecurityPrivilege switches SeSecurityPrivilege on for this process
// (once) and reports whether it is on. With it, a backup reads the audit list
// (SACL) of files, and a restore puts it back.
func EnableSecurityPrivilege() bool {
	switch secPrivState.Load() {
	case 1:
		return true
	case 2:
		return false
	}
	secPrivMu.Lock()
	defer secPrivMu.Unlock()
	if secPrivState.Load() != 0 {
		return secPrivState.Load() == 1
	}
	if enablePrivilege("SeSecurityPrivilege") {
		secPrivState.Store(1)
		return true
	}
	secPrivState.Store(2)
	return false
}

// enablePrivilege enables one named privilege on the process token. It reports
// true only when the token holds the privilege and it is now enabled.
func enablePrivilege(name string) bool {
	var token windows.Token
	if windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token) != nil {
		return false
	}
	defer token.Close()
	var luid windows.LUID
	if windows.LookupPrivilegeValue(nil, windows.StringToUTF16Ptr(name), &luid) != nil {
		return false
	}
	tp := windows.Tokenprivileges{PrivilegeCount: 1}
	tp.Privileges[0] = windows.LUIDAndAttributes{Luid: luid, Attributes: windows.SE_PRIVILEGE_ENABLED}
	// Called directly: AdjustTokenPrivileges succeeds even when the token does
	// not hold the privilege, and says so only through the last error
	// (ERROR_NOT_ALL_ASSIGNED, which the x/sys wrapper drops).
	r, _, errno := procAdjustTokenPrivilegesApply.Call(uintptr(token), 0, uintptr(unsafe.Pointer(&tp)), uintptr(unsafe.Sizeof(tp)), 0, 0)
	return r != 0 && errno == windows.Errno(0)
}

// openBackupRead opens a file for reading with backup semantics, sharing it
// with every other user as a backup read should. A long path is opened in its
// \\?\ form (APIPath); errors and the file's name keep path as given.
func openBackupRead(path string) (*os.File, error) {
	return openBackupReadAs(path, path)
}

// openBackupReadAs is openBackupRead with the file named name.
func openBackupReadAs(path, name string) (*os.File, error) {
	p, err := windows.UTF16PtrFromString(APIPath(path))
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), name), nil
}

// openPlain is os.Open, with backup semantics once the backup privilege is on.
func openPlain(path string) (*os.File, error) {
	if BackupPrivilegeActive() {
		return openBackupRead(path)
	}
	return os.Open(path)
}

// readDirSource lists a folder the walk is about to archive, as os.ReadDir
// does (sorted by name), but also a folder the account may not list when the
// backup privilege is on.
func readDirSource(path string) ([]os.DirEntry, error) {
	if !BackupPrivilegeActive() {
		return os.ReadDir(path)
	}
	return readDirBackup(path)
}

// readDirBackup lists a folder opened with backup semantics, sorted by name.
func readDirBackup(path string) ([]os.DirEntry, error) {
	// Go lists some folders by their name, not the handle (FindFirstFile, for
	// a share on Windows 7): the file is named in the form that reaches a long
	// path, and an error keeps path.
	f, err := openBackupReadAs(path, APIPath(path))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	ents, err := f.ReadDir(-1)
	if pe, ok := err.(*os.PathError); ok {
		pe.Path = path
	}
	sort.Slice(ents, func(i, j int) bool { return ents[i].Name() < ents[j].Name() })
	return ents, err
}
