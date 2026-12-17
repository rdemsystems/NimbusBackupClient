package webui

import "strings"

// Windows account helpers, kept free of Windows calls so they are tested on
// every system.

// AdministratorsSID is the well known SID of the local Administrators group.
const AdministratorsSID = "S-1-5-32-544"

// seGroupUseForDenyOnly marks a group a filtered (UAC) token holds only to
// deny access: an administrator signed in without elevation has
// Administrators like this.
const seGroupUseForDenyOnly = 0x00000010

// tokenGroup is one group of a token: its SID as a string and its attributes.
type tokenGroup struct {
	SID   string
	Attrs uint32
}

// hasAdministrators reports whether groups hold the Administrators group,
// enabled or deny-only: a member of Administrators is an administrator of the
// computer whether or not the token was filtered by UAC. Domain accounts in
// the local Administrators group (directly or through a domain group) carry
// the group in their token too.
func hasAdministrators(groups []tokenGroup) bool {
	for _, g := range groups {
		if strings.EqualFold(g.SID, AdministratorsSID) {
			return true
		}
	}
	return false
}

// splitWindowsAccount splits "DOMAIN\user", "user@domain" or "user" into the
// user and domain LogonUser takes: a UPN keeps its domain in the user name
// (domain empty), a bare name is a local account (".").
func splitWindowsAccount(account string) (user, domain string) {
	account = strings.TrimSpace(account)
	if i := strings.IndexByte(account, '\\'); i >= 0 {
		return account[i+1:], account[:i]
	}
	if strings.Contains(account, "@") {
		return account, ""
	}
	return account, "."
}
