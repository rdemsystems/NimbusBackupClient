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
// can read the shadow file itself, with no helper program and no PAM module
// (the service is built without cgo). An administrator is root, or a member
// of sudo, wheel or admin.
type UnixAccounts struct {
	Passwd, Shadow, Group string
	// Now is the clock for account expiry (time.Now when nil).
	Now func() time.Time
}

// AdminGroups are the groups whose members count as administrators.
var AdminGroups = []string{"sudo", "wheel", "admin"}

// SystemUnixAccounts reads the usual files.
func SystemUnixAccounts() UnixAccounts {
	return UnixAccounts{Passwd: "/etc/passwd", Shadow: "/etc/shadow", Group: "/etc/group"}
}

// Mode is "system".
func (u UnixAccounts) Mode() string { return "system" }

// dummyHash is checked for an account that does not exist, so the answer
// takes about as long as for one that does.
const dummyHash = "$6$Kq3sFx8b0Gm2Lz7w$P2u0q5o2o9H6X3Z5v0eB3w9a6u0dX8vF7Lr2s6b5H8gk1yQe3cT4n7jJ0aU2iW9pD5fS1mR8lK6hG3zV0xC4."

// Check verifies password for account and that the account is an
// administrator. A wrong password, an unknown account, and a locked, expired
// or passwordless account all give ErrBadPassword; the right password of an
// account that is not an administrator gives ErrNotAdmin.
func (u UnixAccounts) Check(account, password string) (string, error) {
	if !validUnixName(account) || password == "" {
		_, _ = VerifyShadowHash(password, dummyHash)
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
		_, _ = VerifyShadowHash(password, dummyHash)
		return "", ErrBadPassword
	}
	ok, err := VerifyShadowHash(password, entry[1])
	if err != nil || !ok {
		return "", ErrBadPassword
	}
	if shadowExpired(entry, u.now()) {
		return "", ErrBadPassword
	}
	groups, err := readColonFile(u.Group)
	if err != nil {
		return "", &UnavailableError{Reason: "cannot read the group list: " + err.Error()}
	}
	if !unixAdmin(account, user, groups) {
		return "", ErrNotAdmin
	}
	return account, nil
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
	f, err := os.Open(path) // #nosec G304 -- the system's account files
	if err != nil {
		return nil, err
	}
	defer f.Close()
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

// shadowExpired reports whether the shadow entry's account expiry date
// (field 8, days since 1970) has passed.
func shadowExpired(entry []string, now time.Time) bool {
	if len(entry) < 8 || entry[7] == "" {
		return false
	}
	days, err := strconv.ParseInt(entry[7], 10, 64)
	if err != nil {
		return false
	}
	return now.Unix()/86400 >= days
}

// unixAdmin reports whether the passwd entry user (of account) is root or in
// one of AdminGroups, by name in the group's member list or as the primary
// group.
func unixAdmin(account string, user []string, groups [][]string) bool {
	if len(user) > 2 && user[2] == "0" {
		return true
	}
	primary := ""
	if len(user) > 3 {
		primary = user[3]
	}
	for _, g := range groups {
		if len(g) < 3 || !isAdminGroup(g[0]) {
			continue
		}
		if primary != "" && g[2] == primary {
			return true
		}
		if len(g) > 3 {
			for _, m := range strings.Split(g[3], ",") {
				if strings.TrimSpace(m) == account {
					return true
				}
			}
		}
	}
	return false
}

func isAdminGroup(name string) bool {
	for _, a := range AdminGroups {
		if name == a {
			return true
		}
	}
	return false
}
