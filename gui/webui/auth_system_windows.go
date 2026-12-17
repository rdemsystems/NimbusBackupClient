//go:build windows

package webui

import (
	"errors"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modAdvapi32    = windows.NewLazySystemDLL("advapi32.dll")
	procLogonUserW = modAdvapi32.NewProc("LogonUserW")
)

const (
	logon32LogonNetwork    = 3
	logon32ProviderDefault = 0
)

// SystemAuth signs in administrators of this computer: on Windows members
// of the local Administrators group (local or domain accounts), checked with
// LogonUser.
func SystemAuth() Authenticator { return windowsAccounts{} }

// SystemSignInNote is "": the computer's accounts can sign in here.
func SystemSignInNote() string { return "" }

type windowsAccounts struct{}

func (windowsAccounts) Mode() string { return "system" }

// Check logs the account on (a network logon: no profile is loaded and no
// "log on locally" right is needed) and looks for Administrators in the
// token, also when UAC has filtered it to deny-only, and in its linked token.
func (windowsAccounts) Check(account, password string) (string, error) {
	user, domain := splitWindowsAccount(account)
	if user == "" || password == "" {
		return "", ErrBadPassword
	}
	u16, err := windows.UTF16PtrFromString(user)
	if err != nil {
		return "", ErrBadPassword
	}
	var d16 *uint16
	if domain != "" {
		if d16, err = windows.UTF16PtrFromString(domain); err != nil {
			return "", ErrBadPassword
		}
	}
	pw, err := windows.UTF16FromString(password)
	if err != nil {
		return "", ErrBadPassword
	}
	var tok windows.Token
	r, _, callErr := procLogonUserW.Call(uintptr(unsafe.Pointer(u16)), uintptr(unsafe.Pointer(d16)),
		uintptr(unsafe.Pointer(&pw[0])), logon32LogonNetwork, logon32ProviderDefault, uintptr(unsafe.Pointer(&tok)))
	for i := range pw {
		pw[i] = 0
	}
	if r == 0 {
		// Wrong password, unknown, disabled or locked account, expired
		// password: all the same to the page; the access log has the reason.
		return "", refuse(ErrBadPassword, windowsLogonDetail(errnoOf(callErr)))
	}
	defer func() { _ = tok.Close() }()
	if tokenIsAdmin(tok) {
		return account, nil
	}
	return "", ErrNotAdmin
}

func errnoOf(err error) uint32 {
	var e syscall.Errno
	if errors.As(err, &e) {
		return uint32(e)
	}
	return 0
}

func tokenIsAdmin(tok windows.Token) bool {
	if hasAdministrators(tokenGroups(tok)) {
		return true
	}
	var linked windows.Token
	var n uint32
	if err := windows.GetTokenInformation(tok, windows.TokenLinkedToken, (*byte)(unsafe.Pointer(&linked)),
		uint32(unsafe.Sizeof(linked)), &n); err != nil {
		return false
	}
	defer func() { _ = linked.Close() }()
	return hasAdministrators(tokenGroups(linked))
}

func tokenGroups(tok windows.Token) []tokenGroup {
	g, err := tok.GetTokenGroups()
	if err != nil {
		return nil
	}
	var out []tokenGroup
	for _, sa := range g.AllGroups() {
		if sa.Sid == nil {
			continue
		}
		out = append(out, tokenGroup{SID: sa.Sid.String(), Attrs: sa.Attributes})
	}
	return out
}
