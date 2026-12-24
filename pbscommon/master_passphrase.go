package pbscommon

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The rule for a master key's passphrase. The private half is kept away
// from the computer (a USB stick, or a download from the web page), where
// whoever finds it can try passphrases on it without limit, so it needs more
// than the 5 characters an encryption key's passphrase does:
//   - 12 characters or more, of any kind (several random words work well);
//   - or 10 or 11 that mix uppercase and lowercase letters, numbers and
//     symbols (at least one of each);
//   - and never a whole passphrase that is one character repeated, a simple
//     run (123456..., abcdef..., in either direction) or one of the most
//     common passwords.

// MasterPassphraseHint says the rule in one sentence, for the windows.
const MasterPassphraseHint = "Use 12 or more characters (several random words work well), or at least 10 mixing uppercase and lowercase letters, numbers and symbols. Write it down and keep it with the master key."

// commonPasswords are passwords of 10 or more characters seen most often in
// leaked lists, compared without case.
var commonPasswords = map[string]bool{
	"password1234": true, "password123!": true, "password12345": true, "password123456": true,
	"passw0rd1234": true, "p@ssw0rd1234": true, "p@ssword1234": true, "password1!": true,
	"qwertyuiop": true, "qwertyuiop1": true, "qwertyuiop12": true, "qwertyuiop123": true,
	"qwerty123456": true, "1q2w3e4r5t": true, "1q2w3e4r5t6y": true, "1qaz2wsx3edc": true,
	"zaq12wsxcde3": true, "asdfghjkl1": true, "iloveyou123": true, "iloveyou1234": true,
	"letmein1234": true, "welcome1234": true, "welcome123!": true, "football123": true,
	"baseball123": true, "superman123": true, "princess123": true, "sunshine123": true,
	"administrator": true, "changeme123": true, "changeme1234": true, "trustno1234": true,
	"masterkey123": true, "backup123456": true, "proxmox12345": true, "monkey123456": true,
	"dragon123456": true, "abc123456789": true, "a1b2c3d4e5f6": true, "aa12345678": true,
}

// CommonMasterPassphrases lists the common passwords the rule refuses (the
// app's web page keeps the same list).
func CommonMasterPassphrases() []string {
	out := make([]string, 0, len(commonPasswords))
	for p := range commonPasswords {
		out = append(out, p)
	}
	return out
}

// CheckMasterPassphrase reports why pass does not meet the master key's
// passphrase rule, or nil when it does.
func CheckMasterPassphrase(pass []byte) error {
	s := string(pass)
	if !utf8.ValidString(s) {
		return errors.New("the passphrase is not valid text")
	}
	runes := []rune(s)
	n := len(runes)
	if n < 10 {
		return errors.New("the passphrase is too short: " + MasterPassphraseHint)
	}
	if n < 12 {
		var upper, lower, digit, symbol bool
		for _, r := range runes {
			switch {
			case unicode.IsUpper(r):
				upper = true
			case unicode.IsLower(r):
				lower = true
			case unicode.IsDigit(r):
				digit = true
			default:
				symbol = true
			}
		}
		if !upper || !lower || !digit || !symbol {
			return errors.New("a passphrase of 10 or 11 characters needs uppercase and lowercase letters, numbers and symbols: " + MasterPassphraseHint)
		}
	}
	if allSame(runes) {
		return errors.New("the passphrase is one character repeated")
	}
	if simpleRun(runes) {
		return errors.New("the passphrase is a simple run of characters (such as 123456... or abcdef...)")
	}
	if commonPasswords[strings.ToLower(s)] {
		return errors.New("the passphrase is one of the most common passwords")
	}
	return nil
}

func allSame(r []rune) bool {
	for _, c := range r[1:] {
		if c != r[0] {
			return false
		}
	}
	return true
}

// simpleRun reports whether every character is the one before it plus 1, or
// every one is the one before it minus 1 (capitals aside).
func simpleRun(r []rune) bool {
	up, down := true, true
	for i := 1; i < len(r); i++ {
		d := unicode.ToLower(r[i]) - unicode.ToLower(r[i-1])
		up = up && d == 1
		down = down && d == -1
	}
	return up || down
}
