//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Connecting to a share with a login: what net use \\server\share does,
// through mpr.dll. The connection belongs to this program's logon session
// (the service's, SYSTEM's) and has no drive letter; it is not remembered
// across restarts.

var (
	mpr                       = windows.NewLazySystemDLL("mpr.dll")
	procWNetAddConnection2W   = mpr.NewProc("WNetAddConnection2W")
	procWNetCancelConnection2 = mpr.NewProc("WNetCancelConnection2W")
	procWNetGetConnectionW    = mpr.NewProc("WNetGetConnectionW")
)

// netResource is NETRESOURCEW.
type netResource struct {
	Scope       uint32
	Type        uint32
	DisplayType uint32
	Usage       uint32
	LocalName   *uint16
	RemoteName  *uint16
	Comment     *uint16
	Provider    *uint16
}

const (
	resourcetypeDisk               = 1
	errorSessionCredentialConflict = syscall.Errno(1219)
	errorNotConnected              = syscall.Errno(2250)
)

func connectShare(root, username, password string) error {
	remote, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return err
	}
	user, err := windows.UTF16PtrFromString(username)
	if err != nil {
		return err
	}
	pass, err := windows.UTF16PtrFromString(password)
	if err != nil {
		return err
	}
	nr := netResource{Type: resourcetypeDisk, RemoteName: remote}
	if strings.HasSuffix(strings.ToUpper(root), `\IPC$`) {
		nr.Type = 0 // RESOURCETYPE_ANY: IPC$ is not a disk (share listing, NetShareEnum)
	}
	add := func() error {
		r, _, _ := procWNetAddConnection2W.Call(uintptr(unsafe.Pointer(&nr)), uintptr(unsafe.Pointer(pass)), uintptr(unsafe.Pointer(user)), 0)
		if r != 0 {
			return syscall.Errno(r)
		}
		return nil
	}
	// A connection under another user name already made by this session
	// (ERROR_SESSION_CREDENTIAL_CONFLICT) is handled by the caller
	// (connectShareConn), which knows whether a share of that server is
	// still in use here.
	if err := add(); err != nil {
		return describeShareError(err)
	}
	return nil
}

// isShareCredentialConflict reports that this session is already connected
// to the server under another user name (a run of an older version that did
// not let go, or one ended abruptly): Windows takes one per server.
func isShareCredentialConflict(err error) bool {
	return errors.Is(err, errorSessionCredentialConflict)
}

func disconnectShare(root string) {
	remote, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return
	}
	// fForce: a file left open does not keep the connection.
	r, _, _ := procWNetCancelConnection2.Call(uintptr(unsafe.Pointer(remote)), 0, 1)
	if r != 0 && syscall.Errno(r) != errorNotConnected {
		writeDebugLog(fmt.Sprintf("Network share: letting go of %s: %v", root, syscall.Errno(r)))
	}
}

// disconnectServer drops this session's connections to root's server: the
// share itself and the server's IPC$, which hold the user name Windows
// compares a new one with.
func disconnectServer(root string) {
	disconnectShare(root)
	if server, _, ok := splitShare(root); ok {
		disconnectShare(`\\` + server + `\IPC$`)
	}
}

// isLoginRefusal reports a refusal that a (different) login could cure: access
// denied, a wrong user name or password, an account not allowed in.
func isLoginRefusal(err error) bool {
	if errors.Is(err, os.ErrPermission) {
		return true
	}
	for _, e := range []syscall.Errno{
		windows.ERROR_ACCESS_DENIED,
		windows.ERROR_LOGON_FAILURE,
		windows.ERROR_INVALID_PASSWORD,
		windows.ERROR_ACCOUNT_RESTRICTION,
		windows.ERROR_ACCOUNT_DISABLED,
		windows.ERROR_ACCOUNT_EXPIRED,
		windows.ERROR_PASSWORD_EXPIRED,
		windows.ERROR_LOGON_TYPE_NOT_GRANTED,
		windows.ERROR_BAD_USERNAME,
		errorSessionCredentialConflict,
	} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// describeShareError words the usual failures to connect, keeping the error
// for errors.Is.
func describeShareError(err error) error {
	switch {
	case errors.Is(err, windows.ERROR_LOGON_FAILURE), errors.Is(err, windows.ERROR_INVALID_PASSWORD):
		return fmt.Errorf("the user name or password is incorrect: %w", err)
	case errors.Is(err, windows.ERROR_BAD_NETPATH), errors.Is(err, windows.ERROR_BAD_NET_NAME):
		return fmt.Errorf("the server or share cannot be found: %w", err)
	case errors.Is(err, windows.ERROR_ACCESS_DENIED):
		return fmt.Errorf("access is denied to this user: %w", err)
	}
	return err
}

var (
	netapi32          = windows.NewLazySystemDLL("netapi32.dll")
	procNetShareEnum  = netapi32.NewProc("NetShareEnum")
	stypeDiskTree     = uint32(0)
	stypeMask         = uint32(0xff)
	stypeSpecial      = uint32(0x80000000)
	maxPreferredLen   = uint32(0xFFFFFFFF)
	shareInfo1Size    = unsafe.Sizeof(shareInfo1{})
	shareEnumMaxCount = 4096
)

// shareInfo1 is SHARE_INFO_1.
type shareInfo1 struct {
	Netname *uint16
	Type    uint32
	Remark  *uint16
}

// serverShares lists the folder shares of server (NetShareEnum, level 1):
// not the hidden or special ones (C$, ADMIN$, IPC$) nor printers. The caller
// connects to the server first, with its saved login.
func serverShares(server string) ([]string, error) {
	name, err := windows.UTF16PtrFromString(`\\` + server)
	if err != nil {
		return nil, err
	}
	var out []string
	var resume uint32
	for {
		var buf *byte
		var read, total uint32
		r, _, _ := procNetShareEnum.Call(uintptr(unsafe.Pointer(name)), 1, uintptr(unsafe.Pointer(&buf)), uintptr(maxPreferredLen),
			uintptr(unsafe.Pointer(&read)), uintptr(unsafe.Pointer(&total)), uintptr(unsafe.Pointer(&resume)))
		if r != 0 && syscall.Errno(r) != errorMoreData {
			if buf != nil {
				windows.NetApiBufferFree(buf)
			}
			return nil, describeShareError(syscall.Errno(r))
		}
		if buf != nil {
			for i := uint32(0); i < read; i++ {
				si := (*shareInfo1)(unsafe.Pointer(uintptr(unsafe.Pointer(buf)) + uintptr(i)*shareInfo1Size))
				if si.Type&stypeMask == stypeDiskTree && si.Type&stypeSpecial == 0 {
					n := windows.UTF16PtrToString(si.Netname)
					if n != "" && !strings.HasSuffix(n, "$") {
						out = append(out, n)
					}
				}
			}
			windows.NetApiBufferFree(buf)
		}
		if syscall.Errno(r) != errorMoreData || len(out) > shareEnumMaxCount {
			break
		}
	}
	return out, nil
}

// shareIOReason says in words why reading or writing on a share failed, for
// the usual failures: the share full, the connection lost or the server not
// reached, the login refused, access denied, a folder not found. It reports
// false for anything else.
func shareIOReason(err error) (string, bool) {
	is := func(errs ...syscall.Errno) bool {
		for _, e := range errs {
			if errors.Is(err, e) {
				return true
			}
		}
		return false
	}
	switch {
	case is(windows.ERROR_DISK_FULL, windows.ERROR_HANDLE_DISK_FULL):
		return "the network share is full", true
	case is(windows.ERROR_NETNAME_DELETED, windows.ERROR_UNEXP_NET_ERR, windows.ERROR_NETWORK_UNREACHABLE,
		windows.ERROR_HOST_UNREACHABLE, windows.ERROR_SEM_TIMEOUT, windows.ERROR_BAD_NETPATH, windows.ERROR_BAD_NET_NAME,
		windows.ERROR_CONNECTION_ABORTED, windows.ERROR_NETWORK_BUSY, windows.ERROR_REM_NOT_LIST):
		return "the network share cannot be reached, or the connection to it was lost", true
	case is(windows.ERROR_LOGON_FAILURE, windows.ERROR_INVALID_PASSWORD, windows.ERROR_ACCOUNT_DISABLED,
		windows.ERROR_ACCOUNT_EXPIRED, windows.ERROR_PASSWORD_EXPIRED, windows.ERROR_ACCOUNT_RESTRICTION):
		return "the server refused the saved network share login", true
	case is(windows.ERROR_ACCESS_DENIED, windows.ERROR_NETWORK_ACCESS_DENIED):
		return "access is denied to the saved network share login", true
	case is(windows.ERROR_PATH_NOT_FOUND, windows.ERROR_FILE_NOT_FOUND):
		return "the folder was not found on the network share", true
	}
	return "", false
}

// resolveMappedDrive turns a path on a drive letter mapped to a share (Z:\x)
// into the share's own path (\\server\share\x). The background service does
// not see the drive letters a user maps, so a Backup Set keeps the share's
// path. Anything else is returned unchanged. It must run in the user's
// program (the app), where the letter is mapped.
func resolveMappedDrive(path string) string {
	if len(path) < 2 || path[1] != ':' {
		return path
	}
	drive := strings.ToUpper(path[:2])
	root, err := windows.UTF16PtrFromString(drive + `\`)
	if err != nil || windows.GetDriveType(root) != windows.DRIVE_REMOTE {
		return path
	}
	local, err := windows.UTF16PtrFromString(drive)
	if err != nil {
		return path
	}
	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	r, _, _ := procWNetGetConnectionW.Call(uintptr(unsafe.Pointer(local)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if r != 0 {
		return path
	}
	remote := strings.TrimRight(windows.UTF16ToString(buf), `\`)
	if _, _, ok := splitShare(remote); !ok {
		return path
	}
	rest := strings.TrimLeft(path[2:], `\/`)
	if rest == "" {
		return remote
	}
	return remote + `\` + rest
}
