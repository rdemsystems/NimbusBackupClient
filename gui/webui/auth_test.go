package webui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// Shadow lines made by chpasswd in a Debian 13 container (test passwords).
const (
	shadowYescrypt = "alice:$y$j9T$Fn32eNEo9vs6LIyaQHl5v.$Q8co1vJ84wemJ0a.69efw3ttXINm0sNqqM1zvzDX..A:20804:0:99999:7:::"
	shadowSHA512   = "bob:$6$UAoeikknV4WG3Juv$8FVQXGxfZmJhrtWYIPzoSVsdMOADkW4PpPsi.EIkuYO3prrOVxYfUotWqQMKJ6ksQtyPPR8rFk596vNgBOLkm1:20804:0:99999:7:::"
	shadowSHA256   = "carol:$5$yj7Jn8fzCWcb2e3Z$pLvlwC97PWh5zea8zu.oeIlXdYciWw3beS1xMkSCEn9:20804:0:99999:7:::"
	shadowRounds   = "dave:$6$rounds=12000$jfSelMXFw7/ZPG.N$yPga3U4GI2cl98qOQH3PGBKM.tMuRJz/Xq62qx0Qmjps0I6tCnbZX2Vq5wxwSKCBd.yDwt7cYp86vGxIiPJad.:20804:0:99999:7:::"
)

func shadowHash(line string) string { return strings.Split(line, ":")[1] }

func TestVerifyShadowHashVectors(t *testing.T) {
	cases := []struct{ line, pw string }{
		{shadowYescrypt, "Alice-test-pw1"},
		{shadowSHA512, "Bob-test-pw2"},
		{shadowSHA256, "Carol-test-pw3"},
		{shadowRounds, "Dave-test-pw4"},
	}
	for _, c := range cases {
		h := shadowHash(c.line)
		if ok, err := VerifyShadowHash(c.pw, h); !ok || err != nil {
			t.Errorf("%s: right password refused (%v)", h[:3], err)
		}
		if ok, _ := VerifyShadowHash(c.pw+"x", h); ok {
			t.Errorf("%s: wrong password accepted", h[:3])
		}
	}
}

// The examples of Drepper's SHA-crypt specification ($5$ checked against
// openssl passwd -5).
func TestShaCryptSpecVectors(t *testing.T) {
	cases := []struct{ setting, pw, want string }{
		{"$5$saltstring", "Hello world!", "$5$saltstring$5B8vYYiY.CVt1RlTTf8KbXBH3hsxY/GNooZaBBGWEc5"},
		{"$6$saltstring", "Hello world!", "$6$saltstring$svn8UoSVapNtMuq1ukKS4tPQd8iKwSMHWjl/O817G3uBnIFNjnQJuesI68u4OTLiBFdcbYEdFCoEOfaS35inz1"},
		{"$6$rounds=10000$saltstringsaltstring", "Hello world!", "$6$rounds=10000$saltstringsaltst$OW1/O6BYHV6BcXZu8QVeXbDWra3Oeqh0sbHbbMCVNSnCM/UrjmM0Dp8vOuZeHBy/YTBmSK6H9qs/y3RnOaw5v."},
	}
	for _, c := range cases {
		got, err := shaCrypt(c.pw, c.setting)
		if err != nil || got != c.want {
			t.Errorf("shaCrypt(%q) = %q, %v; want %q", c.setting, got, err, c.want)
		}
	}
}

func TestVerifyShadowHashLockedAndOther(t *testing.T) {
	h := shadowHash(shadowSHA512)
	for _, locked := range []string{"", "!", "*", "!" + h, "!!"} {
		if ok, _ := VerifyShadowHash("Bob-test-pw2", locked); ok {
			t.Errorf("locked hash %q accepted", locked)
		}
	}
	// MD5 crypt and DES are refused, not checked.
	if ok, err := VerifyShadowHash("x", "$1$abc$def"); ok || err == nil {
		t.Errorf("MD5 crypt: ok %v err %v", ok, err)
	}
	b, _ := bcrypt.GenerateFromPassword([]byte("bcrypt-pw"), bcrypt.MinCost)
	if ok, err := VerifyShadowHash("bcrypt-pw", string(b)); !ok || err != nil {
		t.Errorf("bcrypt refused: %v", err)
	}
}

func TestPasswordHashRoundTrip(t *testing.T) {
	if _, err := HashPassword("short"); err == nil {
		t.Error("a short password was accepted")
	}
	h, err := HashPassword("a-long-web-password")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$") || strings.Contains(h, "a-long-web-password") {
		t.Fatalf("hash %q", h)
	}
	p := PasswordAuth{Hash: h}
	if acc, err := p.Check("anyone", "a-long-web-password"); err != nil || acc != PasswordAccount {
		t.Errorf("right password: %q %v", acc, err)
	}
	if _, err := p.Check("", "a-long-web-passworD"); !errors.Is(err, ErrBadPassword) {
		t.Errorf("wrong password: %v", err)
	}
	if _, err := (PasswordAuth{}).Check("", "x"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("no hash: %v", err)
	}
	// A planted hash asking for huge memory is refused, not computed.
	if _, err := VerifyPassword("x", "$argon2id$v=19$m=4194304,t=3,p=2$c2FsdHNhbHQ$aGFzaGhhc2hoYXNoaGFzaA"); err == nil {
		t.Error("oversized argon2 setting accepted")
	}
}

func writeAccountFiles(t *testing.T, shadow string) UnixAccounts {
	t.Helper()
	dir := t.TempDir()
	passwd := "root:x:0:0:root:/root:/bin/bash\n" +
		"alice:x:1000:1000::/home/alice:/bin/bash\n" +
		"bob:x:1001:1001::/home/bob:/bin/bash\n" +
		"carol:x:1002:27::/home/carol:/bin/bash\n" +
		"dave:x:1003:1003::/home/dave:/bin/bash\n" +
		"eve:x:1004:1004::/home/eve:/bin/bash\n"
	group := "root:x:0:\nsudo:x:27:alice\nwheel:x:10:bob,zed\nusers:x:100:dave\n"
	for name, body := range map[string]string{"passwd": passwd, "shadow": shadow, "group": group} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return UnixAccounts{Passwd: filepath.Join(dir, "passwd"), Shadow: filepath.Join(dir, "shadow"), Group: filepath.Join(dir, "group"),
		Now: func() time.Time { return time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC) }}
}

func TestUnixAccountsAdminCheck(t *testing.T) {
	// eve is locked; dave's account expired on day 20000 (2024).
	expired := strings.Replace(shadowRounds, ":20804:0:99999:7:::", ":20804:0:99999:7::20000:", 1)
	shadow := strings.Join([]string{shadowYescrypt, shadowSHA512, shadowSHA256, expired,
		"eve:!" + shadowHash(shadowSHA512) + ":20804:0:99999:7:::"}, "\n") + "\n"
	u := writeAccountFiles(t, shadow)
	cases := []struct {
		account, pw string
		want        error
	}{
		{"alice", "Alice-test-pw1", nil},             // in sudo
		{"bob", "Bob-test-pw2", nil},                 // in wheel
		{"carol", "Carol-test-pw3", nil},             // primary group sudo
		{"alice", "wrong", ErrBadPassword},           // wrong password
		{"nobody", "Alice-test-pw1", ErrBadPassword}, // unknown
		{"dave", "Dave-test-pw4", ErrBadPassword},    // expired
		{"eve", "Bob-test-pw2", ErrBadPassword},      // locked
		{"alice:x", "Alice-test-pw1", ErrBadPassword},
		{"alice", "", ErrBadPassword},
	}
	for _, c := range cases {
		acc, err := u.Check(c.account, c.pw)
		if !errors.Is(err, c.want) || (err == nil && acc != c.account) {
			t.Errorf("Check(%q) = %q, %v; want %v", c.account, acc, err, c.want)
		}
	}
	// The right password of an account in no admin group.
	shadow2 := strings.Replace(shadow, "dave:", "dave_old:", 1) + "dave:" + shadowHash(shadowRounds) + ":20804:0:99999:7:::\n"
	u = writeAccountFiles(t, shadow2)
	if _, err := u.Check("dave", "Dave-test-pw4"); !errors.Is(err, ErrNotAdmin) {
		t.Errorf("non-admin: %v, want ErrNotAdmin", err)
	}
	// A shadow file the service cannot read.
	u.Shadow = filepath.Join(t.TempDir(), "missing")
	if _, err := u.Check("alice", "Alice-test-pw1"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("unreadable shadow: %v", err)
	}
}

func TestWindowsAccountHelpers(t *testing.T) {
	cases := []struct{ in, user, domain string }{
		{`CORP\mick`, "mick", "CORP"},
		{"mick@corp.example", "mick@corp.example", ""},
		{"Administrator", "Administrator", "."},
		{`.\local`, "local", "."},
	}
	for _, c := range cases {
		if u, d := splitWindowsAccount(c.in); u != c.user || d != c.domain {
			t.Errorf("split(%q) = %q, %q", c.in, u, d)
		}
	}
	users := tokenGroup{SID: "S-1-5-32-545", Attrs: 7}
	// UAC's filtered token: Administrators deny-only still counts.
	if !hasAdministrators([]tokenGroup{users, {SID: AdministratorsSID, Attrs: seGroupUseForDenyOnly}}) {
		t.Error("deny-only Administrators not seen")
	}
	if !hasAdministrators([]tokenGroup{{SID: "s-1-5-32-544", Attrs: 0xf}}) {
		t.Error("enabled Administrators not seen")
	}
	if hasAdministrators([]tokenGroup{users, {SID: "S-1-5-21-1-2-3-512", Attrs: 7}}) {
		t.Error("a token without Administrators counted as admin")
	}
}
