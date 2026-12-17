package webui

import (
	"fmt"
	"strings"
)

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

// Windows errors of LogonUser the access log names (winerror.h).
const (
	errLogonFailure        = 1326
	errAccountRestriction  = 1327
	errInvalidLogonHours   = 1328
	errInvalidWorkstation  = 1329
	errPasswordExpired     = 1330
	errAccountDisabled     = 1331
	errLogonTypeNotGranted = 1385
	errPasswordMustChange  = 1907
	errAccountLockedOut    = 1909
	errAccountExpired      = 1793
	errNoLogonServers      = 1311
	errTrustedRelationship = 1789
	errDomainTrustFailure  = 1788
	errNoSuchDomain        = 1355
	errDowngradeDetected   = 1265
	errAuthFirewallFailed  = 1935
	errLogonNotGranted     = 1380
)

// windowsLogonDetail is the access log's reason for a LogonUser failure.
// The page shows the same message for all of them.
func windowsLogonDetail(code uint32) string {
	switch code {
	case errLogonFailure:
		return "incorrect account name or password"
	case errLogonTypeNotGranted, errLogonNotGranted:
		return "Windows refused a network sign-in for this account: a policy (such as \"Deny access to this computer from the network\", which security baselines set for local administrators) stops it; use a domain account in Administrators, or allow network sign-in for this account"
	case errPasswordExpired, errPasswordMustChange:
		return "the password has expired or must be changed: change it on the computer first"
	case errAccountDisabled:
		return "the account is disabled"
	case errAccountLockedOut:
		return "the account is locked out by Windows"
	case errAccountExpired:
		return "the account has expired"
	case errAccountRestriction, errInvalidLogonHours, errInvalidWorkstation:
		return "an account restriction stops this sign-in (sign-in hours, computers, or a blank password)"
	case errNoLogonServers, errTrustedRelationship, errDomainTrustFailure, errNoSuchDomain, errDowngradeDetected, errAuthFirewallFailed:
		return fmt.Sprintf("the domain could not be asked (Windows error %d)", code)
	}
	return fmt.Sprintf("Windows refused the sign-in (error %d)", code)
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
