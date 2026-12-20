//go:build windows

package webui

import (
	"errors"
	"strings"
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
// of the local Administrators group (local or domain accounts), and of the
// groups opts.Policy adds (such as "PBSTEST\Salvanza Admins"), checked with
// LogonUser.
func SystemAuth(opts SystemOptions) Authenticator { return windowsAccounts{policy: opts.Policy} }

// SystemSignInNote is "": the computer's accounts can sign in here.
func SystemSignInNote() string { return "" }

type windowsAccounts struct{ policy AdminPolicy }

func (windowsAccounts) Mode() string { return "system" }

// Check logs the account on (a network logon: no profile is loaded and no
// "log on locally" right is needed) and looks for Administrators in the
// token, also when UAC has filtered it to deny-only, and in its linked token.
func (w windowsAccounts) Check(account, password string) (string, error) {
	name, _, err := w.CheckSID(account, password)
	return name, err
}

// CheckSID is Check that also gives the SID of the account Windows signed in
// (the logon token's user), so what is read for the account later (its
// mapped drives) is that account's and no other's with a similar name.
func (w windowsAccounts) CheckSID(account, password string) (string, string, error) {
	user, domain := splitWindowsAccount(account)
	if user == "" || password == "" {
		return "", "", ErrBadPassword
	}
	u16, err := windows.UTF16PtrFromString(user)
	if err != nil {
		return "", "", ErrBadPassword
	}
	var d16 *uint16
	if domain != "" {
		if d16, err = windows.UTF16PtrFromString(domain); err != nil {
			return "", "", ErrBadPassword
		}
	}
	pw, err := windows.UTF16FromString(password)
	if err != nil {
		return "", "", ErrBadPassword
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
		return "", "", refuse(ErrBadPassword, windowsLogonDetail(errnoOf(callErr)))
	}
	defer func() { _ = tok.Close() }()
	sid := ""
	if tu, err := tok.GetTokenUser(); err == nil && tu.User.Sid != nil {
		sid = tu.User.Sid.String()
	}
	if domain != "." {
		// A domain account, typed as CORP\alice or alice@corp.example:
		// named as Windows names it, so the access log and the session
		// show one name whatever form was typed.
		account = tokenUserName(tok, account)
	}
	if tokenIsAdmin(tok) || w.extraAdmin(tok) {
		return account, sid, nil
	}
	return "", "", ErrNotAdmin
}

// extraAdmin: the token holds one of the policy's groups. A group given
// without a domain matches by name in any domain; one given with its domain
// (CORP\Salvanza Admins, Salvanza Admins@corp.example) is looked up by
// Windows (LookupAccountName, the DNS form as corp.example\Salvanza Admins)
// and matched by its SID, so only that domain's group counts.
func (w windowsAccounts) extraAdmin(tok windows.Token) bool {
	var bare []string
	var sids []*windows.SID
	for _, g := range w.policy.Groups {
		name, domain := splitGroupName(g)
		if domain == "" {
			bare = append(bare, g)
			continue
		}
		for _, form := range []string{strings.TrimSpace(g), domain + `\` + name} {
			if sid, _, _, err := windows.LookupSID("", form); err == nil && sid != nil {
				sids = append(sids, sid)
				break
			}
		}
	}
	if len(bare) > 0 {
		if ok, _ := (AdminPolicy{Groups: bare}).ExtraAdmin(tokenGroupNames(tok)); ok {
			return true
		}
	}
	if len(sids) == 0 {
		return false
	}
	for _, have := range tokenSIDs(tok) {
		for _, want := range sids {
			if have.Equals(want) {
				return true
			}
		}
	}
	return false
}

// tokenUserName is the token's account as DOMAIN\name, or typed when
// Windows cannot name it.
func tokenUserName(tok windows.Token, typed string) string {
	tu, err := tok.GetTokenUser()
	if err != nil || tu.User.Sid == nil {
		return typed
	}
	name, domain, _, err := tu.User.Sid.LookupAccount("")
	if err != nil || name == "" || domain == "" {
		return typed
	}
	return domain + `\` + name
}

// tokenGroupNames are the names of the token's groups as DOMAIN\name (the
// ones Windows can name), for the extra administrator groups. A group the
// account is in only by UAC's filter (deny-only) counts too, as for
// Administrators.
func tokenGroupNames(tok windows.Token) []string {
	var out []string
	for _, g := range tokenSIDs(tok) {
		account, domain, _, err := g.LookupAccount("")
		if err != nil || account == "" {
			continue
		}
		if domain != "" {
			out = append(out, domain+`\`+account)
		} else {
			out = append(out, account)
		}
	}
	return out
}

func tokenSIDs(tok windows.Token) []*windows.SID {
	g, err := tok.GetTokenGroups()
	if err != nil {
		return nil
	}
	var out []*windows.SID
	for _, sa := range g.AllGroups() {
		if sa.Sid != nil {
			out = append(out, sa.Sid)
		}
	}
	return out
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
