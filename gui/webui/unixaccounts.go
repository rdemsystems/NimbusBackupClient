package webui

import (
	"bufio"
	"errors"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"time"
)

// UnixAccounts checks a sign-in against the computer's own account files
// (/etc/passwd, /etc/shadow and /etc/group): the service runs as root, so it
// can read the shadow file itself. On Linux it is what PAMAuth falls back to
// where PAM cannot be used (no libpam, no PAM helper, no
// /etc/pam.d/salvanza). An administrator is root, or a member of sudo, wheel
// or admin, or of a group of Policy.
//
// PAM is not used, so its own rules (pam_faillock, two factor modules,
// pam_access, time rules) do not apply to this check; the shadow file's
// locks, expiry and password ageing do.
type UnixAccounts struct {
	Passwd, Shadow, Group string
	// LoginDefs is /etc/login.defs, for the hash method of new passwords when
	// no account has a hash to time a refusal against.
	LoginDefs string
	// Now is the clock for account expiry (time.Now when nil).
	Now func() time.Time
	// Policy adds administrator groups and sudo's rights (AdminPolicy).
	Policy AdminPolicy
	// SudoList runs sudo -l -U for an account (for Policy.Sudo); nil when
	// sudo cannot be asked.
	SudoList func(account string) (string, error)
}

// AdminGroups are the groups whose members count as administrators.
var AdminGroups = []string{"sudo", "wheel", "admin"}

// SystemUnixAccounts reads the usual files.
func SystemUnixAccounts() UnixAccounts {
	return UnixAccounts{Passwd: "/etc/passwd", Shadow: "/etc/shadow", Group: "/etc/group", LoginDefs: "/etc/login.defs"}
}

// Mode is "system".
func (u UnixAccounts) Mode() string { return "system" }

// Hashes a refusal is timed against when no account on the computer has a
// hash to use (dummyHash): one per method of /etc/login.defs.
const (
	dummySHA512   = "$6$Kq3sFx8b0Gm2Lz7w$P2u0q5o2o9H6X3Z5v0eB3w9a6u0dX8vF7Lr2s6b5H8gk1yQe3cT4n7jJ0aU2iW9pD5fS1mR8lK6hG3zV0xC4."
	dummySHA256   = "$5$saltstring$5B8vYYiY.CVt1RlTTf8KbXBH3hsxY/GNooZaBBGWEc5"
	dummyYescrypt = "$y$j9T$Fn32eNEo9vs6LIyaQHl5v.$Q8co1vJ84wemJ0a.69efw3ttXINm0sNqqM1zvzDX..A"
)

// Check verifies password for account and that the account is an
// administrator. A wrong password, an unknown account, and a locked, expired
// or passwordless account all give ErrBadPassword (with the reason for the
// access log in a Refusal); the right password of an account that is not an
// administrator gives ErrNotAdmin. Every refusal before the password is
// checked still computes a hash of the computer's own kind, so the time of
// the answer does not tell which accounts exist or are locked.
func (u UnixAccounts) Check(account, password string) (string, error) {
	if !validUnixName(account) || password == "" {
		u.dummy(password, nil)
		return "", ErrBadPassword
	}
	pw, err := readColonFile(u.Passwd)
	if err != nil {
		return "", &UnavailableError{Reason: "cannot read the account list: " + err.Error()}
	}
	sh, err := readColonFile(u.Shadow)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) || errors.Is(err, fs.ErrNotExist) {
			return "", &UnavailableError{Reason: "the service cannot read the shadow password file (it must run as root): use the web password instead"}
		}
		return "", &UnavailableError{Reason: "cannot read the shadow password file: " + err.Error()}
	}
	user := findEntry(pw, account)
	entry := findEntry(sh, account)
	if user == nil || entry == nil || len(entry) < 2 {
		u.dummy(password, sh)
		return "", ErrBadPassword
	}
	if lockedHash(entry[1]) {
		u.dummy(password, sh)
		return "", refuse(ErrBadPassword, "account locked or without a password")
	}
	ok, err := VerifyShadowHash(password, entry[1])
	if err != nil {
		return "", refuse(ErrBadPassword, "the account's password hash cannot be checked here: "+err.Error())
	}
	if !ok {
		return "", ErrBadPassword
	}
	if why := shadowRefused(entry, u.now()); why != "" {
		return "", refuse(ErrBadPassword, why)
	}
	groups, err := readColonFile(u.Group)
	if err != nil {
		return "", &UnavailableError{Reason: "cannot read the group list: " + err.Error()}
	}
	if len(user) > 2 && user[2] == "0" {
		return account, nil
	}
	names := unixGroupNames(account, user, groups)
	for _, g := range names {
		if isAdminGroup(g) {
			return account, nil
		}
	}
	if ok, _ := u.Policy.ExtraAdmin(names); ok {
		return account, nil
	}
	if u.Policy.Sudo && sudoAdmin(u.SudoList, account) {
		return account, nil
	}
	return "", ErrNotAdmin
}

// sudoAdmin asks sudo whether account may run every command as root.
func sudoAdmin(list func(string) (string, error), account string) bool {
	if list == nil {
		return false
	}
	out, err := list(account)
	return err == nil && SudoAllowsAll(out)
}

// AccountNote is why the shadow file refuses account whatever its password
// ("" when it does not, or the account is not in it), for the access log of
// a refusal by PAM's account step, which only says "Authentication
// failure" on Debian.
func (u UnixAccounts) AccountNote(account string) string {
	sh, err := readColonFile(u.Shadow)
	if err != nil {
		return ""
	}
	e := findEntry(sh, account)
	if len(e) < 2 {
		return ""
	}
	if lockedHash(e[1]) {
		return "account locked or without a password"
	}
	return shadowRefused(e, u.now())
}

func (u UnixAccounts) now() time.Time {
	if u.Now != nil {
		return u.Now()
	}
	return time.Now()
}

// validUnixName refuses names that cannot be accounts, or could confuse the
// colon separated files.
func validUnixName(s string) bool {
	if s == "" || len(s) > 64 || strings.HasPrefix(s, "-") || strings.HasPrefix(s, "+") {
		return false
	}
	for _, r := range s {
		if r <= ' ' || r == ':' || r == '/' || r == 0x7f {
			return false
		}
	}
	return true
}

// readColonFile reads a colon separated account file, skipping comments and
// NIS lines.
func readColonFile(path string) ([][]string, error) {
	f, err := os.Open(path) // #nosec G304 G703 -- the system's account files (/etc/passwd, /etc/shadow, /etc/group), fixed paths, not user input
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var out [][]string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4<<20)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-") {
			continue
		}
		out = append(out, strings.Split(line, ":"))
	}
	return out, sc.Err()
}

func findEntry(entries [][]string, name string) []string {
	for _, e := range entries {
		if len(e) > 0 && e[0] == name {
			return e
		}
	}
	return nil
}

// lockedHash reports a shadow password field that no password matches: empty,
// "!" or "*" (locked or no password), or a hash locked with a leading "!".
func lockedHash(h string) bool {
	return h == "" || strings.HasPrefix(h, "!") || strings.HasPrefix(h, "*")
}

// usableHash reports a hash VerifyShadowHash checks.
func usableHash(h string) bool {
	for _, p := range []string{"$y$", "$6$", "$5$", "$2a$", "$2b$", "$2y$"} {
		if strings.HasPrefix(h, p) {
			return true
		}
	}
	return false
}

// dummy spends on password what a real check spends, for a refusal before
// any real check: against a hash of this computer (root's, else the first
// account's, locked ones unlocked for the purpose; the result is thrown
// away), else one of the method /etc/login.defs sets for new passwords.
func (u UnixAccounts) dummy(password string, sh [][]string) {
	if sh == nil {
		sh, _ = readColonFile(u.Shadow)
	}
	_, _ = VerifyShadowHash(password, dummyHash(sh, u.LoginDefs))
}

func dummyHash(sh [][]string, loginDefs string) string {
	pick := func(e []string) string {
		if len(e) < 2 {
			return ""
		}
		if h := strings.TrimLeft(e[1], "!"); usableHash(h) {
			return h
		}
		return ""
	}
	if h := pick(findEntry(sh, "root")); h != "" {
		return h
	}
	for _, e := range sh {
		if h := pick(e); h != "" {
			return h
		}
	}
	switch strings.ToUpper(loginDefsValue(loginDefs, "ENCRYPT_METHOD")) {
	case "YESCRYPT":
		return dummyYescrypt
	case "SHA256":
		return dummySHA256
	}
	return dummySHA512
}

// loginDefsValue is the value of key in the login.defs file at path, "" if
// none.
func loginDefsValue(path, key string) string {
	if path == "" {
		return ""
	}
	b, err := os.ReadFile(path) // #nosec G304 -- the system's login.defs
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] == key {
			return f[1]
		}
	}
	return ""
}

// shadowRefused is why a shadow entry may not sign in although its password
// is right, "" when it may: the account has expired (field 8), the password
// must be changed first (last change 0), or the password has expired
// (last change plus the maximum age, field 5; past the inactive days, field
// 7, the account is inactive). Signing in here cannot change a password, so
// an expired one is refused as login would ask for a new one. Days count
// from 1970.
func shadowRefused(entry []string, now time.Time) string {
	field := func(i int) (int64, bool) {
		if len(entry) <= i || entry[i] == "" {
			return 0, false
		}
		n, err := strconv.ParseInt(entry[i], 10, 64)
		return n, err == nil
	}
	today := now.Unix() / 86400
	if exp, ok := field(7); ok && today >= exp {
		return "account expired"
	}
	last, ok := field(2)
	if !ok {
		return ""
	}
	if last == 0 {
		return "the password must be changed first, on the computer"
	}
	maxAge, ok := field(4)
	if !ok || maxAge < 0 || maxAge >= 99999 || today <= last+maxAge {
		return ""
	}
	if inactive, ok := field(6); ok && inactive >= 0 && today > last+maxAge+inactive {
		return "account inactive: its password expired more than the allowed days ago"
	}
	return "password expired: change it on the computer first"
}

// unixGroupNames are the groups of the group file the passwd entry user (of
// account) is in: by name in a group's member list, or as its primary group.
func unixGroupNames(account string, user []string, groups [][]string) []string {
	primary := ""
	if len(user) > 3 {
		primary = user[3]
	}
	var out []string
	for _, g := range groups {
		if len(g) < 3 {
			continue
		}
		if primary != "" && g[2] == primary {
			out = append(out, g[0])
			continue
		}
		if len(g) > 3 {
			for _, m := range strings.Split(g[3], ",") {
				if strings.TrimSpace(m) == account {
					out = append(out, g[0])
					break
				}
			}
		}
	}
	return out
}

// LocalAdminGIDs are the numbers of the administrator groups (AdminGroups)
// in the group file at path: the computer's own groups, never a directory's.
func LocalAdminGIDs(path string) (map[uint32]bool, error) {
	groups, err := readColonFile(path)
	if err != nil {
		return nil, err
	}
	out := map[uint32]bool{}
	for _, g := range groups {
		if len(g) < 3 || !isAdminGroup(g[0]) {
			continue
		}
		if n, err := strconv.ParseUint(g[2], 10, 32); err == nil {
			out[uint32(n)] = true
		}
	}
	return out, nil
}

func isAdminGroup(name string) bool {
	for _, a := range AdminGroups {
		if name == a {
			return true
		}
	}
	return false
}
