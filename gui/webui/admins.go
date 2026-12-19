package webui

import (
	"bufio"
	"errors"
	"regexp"
	"strings"
)

// AdminPolicy is who counts as an administrator of this computer besides
// the system's own (root and the members of sudo, wheel or admin on Linux,
// admin on macOS, Administrators on Windows).
type AdminPolicy struct {
	// Groups are more groups whose members are administrators here, such as
	// "domain admins" or "Salvanza Admins" (MatchGroup says how a name
	// matches).
	Groups []string
	// Sudo (Linux) also lets in the accounts sudo allows to run every
	// command as root (sudo -l -U), which covers rights given in sudoers
	// and in directory sudo rules.
	Sudo bool
}

// splitGroupName splits "DOMAIN\group", "group@domain" or "group" into the
// group's own name and its domain ("" for none).
func splitGroupName(s string) (name, domain string) {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\\'); i >= 0 {
		return strings.TrimSpace(s[i+1:]), strings.TrimSpace(s[:i])
	}
	if i := strings.LastIndexByte(s, '@'); i >= 0 {
		return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+1:])
	}
	return s, ""
}

// MatchGroup reports whether the group the system names have is the
// administrator group want. Case is ignored, as Active Directory ignores
// it. A name without a domain ("domain admins") matches that group in any
// domain and a local group of that name; a name with one ("domain
// admins@corp.example" or "CORP\domain admins") matches only a group the
// system names with that domain, where CORP and corp.example are the same
// domain (the NetBIOS name is taken to be the first label of the DNS name).
func MatchGroup(want, have string) bool {
	wn, wd := splitGroupName(want)
	hn, hd := splitGroupName(have)
	if wn == "" || !strings.EqualFold(wn, hn) {
		return false
	}
	if wd == "" {
		return true
	}
	return hd != "" && sameDomain(wd, hd)
}

func sameDomain(a, b string) bool {
	a, b = strings.ToLower(strings.TrimSuffix(a, ".")), strings.ToLower(strings.TrimSuffix(b, "."))
	if a == b {
		return true
	}
	first := func(s string) string { f, _, _ := strings.Cut(s, "."); return f }
	return (!strings.Contains(a, ".") && a == first(b)) || (!strings.Contains(b, ".") && b == first(a))
}

// ExtraAdmin reports whether groups (the names the system gives an
// account's groups) include one of the policy's groups (MatchGroup), and
// which. The system's own administrator groups are checked by the caller,
// each the way its system knows them (on Linux by number in /etc/group, as
// a directory group may be called sudo or admin too).
func (p AdminPolicy) ExtraAdmin(groups []string) (bool, string) {
	for _, want := range p.Groups {
		for _, g := range groups {
			if MatchGroup(want, g) {
				return true, g
			}
		}
	}
	return false, ""
}

// sudoAllLine is a sudo -l line that allows every command as root: (ALL),
// (ALL : ALL) or (root), any tags (NOPASSWD:, SETENV:), then ALL.
var sudoAllLine = regexp.MustCompile(`^\(\s*(ALL|root)\s*(:\s*[^)]*)?\)\s+(([A-Z_]+:\s*)*)ALL$`)

// SudoAllowsAll reports whether the output of sudo -l -U <account> (with
// LC_ALL=C) allows the account to run every command as root.
func SudoAllowsAll(out string) bool {
	listing := false
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "User ") && strings.Contains(line, " may run the following commands") {
			listing = true
			continue
		}
		if !listing || line == "" {
			continue
		}
		if sudoAllLine.MatchString(line) {
			return true
		}
	}
	return false
}

// errAdminUnknown: the account's groups could not be listed.
var errAdminUnknown = errors.New("admin group membership not known")
