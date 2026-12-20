package webui

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/openwall/yescrypt-go"
	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
)

// Authenticator checks a sign-in: the account and password of an
// administrator of this computer (SystemAuth), or the web password of a
// container (PasswordAuth). It returns the account as it should be shown and
// logged.
type Authenticator interface {
	Check(account, password string) (string, error)
	// Mode is "system" or "password", for the sign-in page.
	Mode() string
}

// RemoteChecker is an Authenticator that is told the address a sign-in
// comes from (PAM's PAM_RHOST, so pam_access's rules and the system's log
// see it).
type RemoteChecker interface {
	CheckFrom(account, password, ip string) (string, error)
}

// SIDChecker is an Authenticator that also gives the Windows SID of the
// account it signed in, read from the logon token Windows made for that
// password (the computer's own sign-in on Windows only).
type SIDChecker interface {
	CheckSID(account, password string) (name, sid string, err error)
}

// checkFrom checks a sign-in from ip with a, telling it ip when it asks.
func checkFrom(a Authenticator, account, password, ip string) (string, error) {
	if rc, ok := a.(RemoteChecker); ok {
		return rc.CheckFrom(account, password, ip)
	}
	return a.Check(account, password)
}

// checkIdentity is checkFrom with the account's Windows SID ("" when a is
// not a SIDChecker: other systems, a directory sign-in, the web password).
func checkIdentity(a Authenticator, account, password, ip string) (name, sid string, err error) {
	if sc, ok := a.(SIDChecker); ok {
		return sc.CheckSID(account, password)
	}
	name, err = checkFrom(a, account, password, ip)
	return name, "", err
}

var (
	// ErrBadPassword is a wrong account or password: the page says only that,
	// so it does not tell which accounts exist.
	ErrBadPassword = errors.New("incorrect account name or password")
	// ErrNotAdmin is a right password for an account that is not an
	// administrator of this computer.
	ErrNotAdmin = errors.New("only administrators of this computer can sign in")
	// ErrUnavailable is a sign-in method this computer cannot check.
	ErrUnavailable = errors.New("signing in is not available")
)

// MaxPasswordBytes is the longest password the web interface checks: a
// longer one is refused before any hashing, so a sign-in cannot make the
// service spend long on SHA-crypt (whose cost grows with the length).
const MaxPasswordBytes = 1024

// Refusal is a sign-in refused for a reason only the access log keeps: the
// page shows the same message for every refusal, so it never tells which
// accounts exist, which passwords are right or who is an administrator.
type Refusal struct {
	Base   error
	Detail string
}

func (r *Refusal) Error() string { return r.Detail }

// Unwrap makes errors.Is(err, r.Base) true.
func (r *Refusal) Unwrap() error { return r.Base }

func refuse(base error, detail string) error { return &Refusal{Base: base, Detail: detail} }

// UnavailableError explains why sign-in cannot be checked here; it matches
// ErrUnavailable with errors.Is. Reason is shown on the sign-in page;
// Detail, for the access log only, may name servers and accounts.
type UnavailableError struct{ Reason, Detail string }

func (e *UnavailableError) Error() string {
	if e.Detail == "" {
		return e.Reason
	}
	return e.Reason + " (" + e.Detail + ")"
}

// Is makes errors.Is(err, ErrUnavailable) true.
func (e *UnavailableError) Is(target error) bool { return target == ErrUnavailable }

// PasswordAuth is the web password of a computer without accounts of its own
// to check (a container on a NAS): one password, stored as an Argon2id hash.
type PasswordAuth struct {
	// Hash is what HashPassword returned.
	Hash string
}

// PasswordAccount is the account name the web password signs in as.
const PasswordAccount = "admin"

// Mode is "password".
func (p PasswordAuth) Mode() string { return "password" }

// Check compares password with the stored hash; the account typed is not
// used.
func (p PasswordAuth) Check(_, password string) (string, error) {
	if p.Hash == "" {
		return "", &UnavailableError{Reason: "no web password is set: set one from the text window (salvanza-cli tui) or SALVANZA_WEBUI_PASSWORD_FILE"}
	}
	ok, err := VerifyPassword(password, p.Hash)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrBadPassword
	}
	return PasswordAccount, nil
}

// The Argon2id settings of a new web password hash: 64 MiB, 3 passes, 2
// lanes (the "second recommended option" of RFC 9106 uses less memory than
// the first, which suits a small NAS).
const (
	argonTime    = 3
	argonMemory  = 64 * 1024
	argonThreads = 2
	argonKeyLen  = 32
	// MinPasswordLength is the shortest web password accepted.
	MinPasswordLength = 12
)

// HashPassword returns the Argon2id hash of a new web password, in the
// usual $argon2id$v=19$m=...,t=...,p=...$salt$hash form.
func HashPassword(password string) (string, error) {
	if len(password) < MinPasswordLength {
		return "", fmt.Errorf("the web password must be at least %d characters", MinPasswordLength)
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	enc := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

// VerifyPassword reports whether password matches hash: an Argon2id hash
// from HashPassword, or a bcrypt hash.
func VerifyPassword(password, hash string) (bool, error) {
	if strings.HasPrefix(hash, "$2a$") || strings.HasPrefix(hash, "$2b$") || strings.HasPrefix(hash, "$2y$") {
		err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
		if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
			return false, nil
		}
		return err == nil, err
	}
	parts := strings.Split(hash, "$")
	// "", "argon2id", "v=19", "m=..,t=..,p=..", salt, key
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != "v="+strconv.Itoa(argon2.Version) {
		return false, errBadCryptSetting
	}
	var m, t uint32
	var p uint8
	for _, kv := range strings.Split(parts[3], ",") {
		k, v, _ := strings.Cut(kv, "=")
		n, err := strconv.ParseUint(v, 10, 32)
		if err != nil {
			return false, errBadCryptSetting
		}
		switch k {
		case "m":
			m = uint32(n)
		case "t":
			t = uint32(n)
		case "p":
			if n > 255 {
				return false, errBadCryptSetting
			}
			p = uint8(n)
		}
	}
	// Bounds, so a damaged or planted setting cannot make the service spend
	// gigabytes or minutes on one sign-in.
	if m < 8*1024 || m > 1024*1024 || t < 1 || t > 20 || p < 1 || p > 16 {
		return false, errBadCryptSetting
	}
	enc := base64.RawStdEncoding
	salt, err1 := enc.DecodeString(parts[4])
	want, err2 := enc.DecodeString(parts[5])
	if err1 != nil || err2 != nil || len(salt) < 8 || len(want) < 16 || len(want) > 64 {
		return false, errBadCryptSetting
	}
	got := argon2.IDKey([]byte(password), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// VerifyShadowHash reports whether password matches hash, the second field
// of an /etc/shadow line: SHA-512 or SHA-256 crypt ($6$, $5$), yescrypt
// ($y$, the default of Debian and Ubuntu) or bcrypt ($2b$ and its kin). An
// empty or locked hash ("!", "*", "!$6$...") never matches; other kinds (MD5,
// DES) are refused as too weak to rely on.
func VerifyShadowHash(password, hash string) (bool, error) {
	switch {
	case hash == "" || strings.HasPrefix(hash, "!") || strings.HasPrefix(hash, "*"):
		return false, nil
	case strings.HasPrefix(hash, "$5$") || strings.HasPrefix(hash, "$6$"):
		got, err := shaCrypt(password, hash)
		if err != nil {
			return false, err
		}
		return subtle.ConstantTimeCompare([]byte(got), []byte(hash)) == 1, nil
	case strings.HasPrefix(hash, "$y$"):
		got, err := yescrypt.Hash([]byte(password), []byte(hash))
		if err != nil {
			return false, err
		}
		return subtle.ConstantTimeCompare(got, []byte(hash)) == 1, nil
	case strings.HasPrefix(hash, "$2a$") || strings.HasPrefix(hash, "$2b$") || strings.HasPrefix(hash, "$2y$"):
		return VerifyPassword(password, hash)
	}
	return false, errBadCryptSetting
}
