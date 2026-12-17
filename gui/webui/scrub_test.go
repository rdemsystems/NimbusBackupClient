package webui

import (
	"strings"
	"testing"
)

// All the passwords here are made up for the tests.

// The secrets the service knows are taken out wherever they are, also
// URL-encoded, a longer one whole before a shorter one inside it.
func TestScrubKnownSecrets(t *testing.T) {
	secrets := []string{"fake-Tok-1", "p@ss word", "", "abc", "abcdef"}
	cases := map[string]string{
		"run fake-Tok-1 now":                 "run [password removed] now",
		"http://nas/x?pw=p%40ss+word&a=1":    "http://nas/x?pw=[password removed]&a=1",
		"smbclient //nas/x p%40ss%20word":    "smbclient //nas/x [password removed]",
		"echo 'p@ss word'":                   "echo '[password removed]'",
		"x abcdef y":                         "x [password removed] y",
		"nothing to see":                     "nothing to see",
		"--password fake-Tok-1 --user admin": "--password [password removed] --user admin",
	}
	for in, want := range cases {
		if got := Scrub(in, secrets); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	if Scrub("", secrets) != "" {
		t.Error("empty")
	}
	// A known secret that is only the start of a password: the rest goes too.
	if got := Scrub("tool --password abcxyz", []string{"abc"}); got != "tool --password [password removed]" {
		t.Errorf("start of a password: %q", got)
	}
	// What Scrub uses inside itself cannot be fed to it.
	if got := Scrub("a\x00b --token x", nil); got != "ab --token [password removed]" {
		t.Errorf("NUL: %q", got)
	}
}

// The common ways a command carries a password, without knowing it.
func TestScrubPatterns(t *testing.T) {
	cases := []struct{ in, want string }{
		{"mysqldump --password=fakepw1 db", "mysqldump --password=[password removed] db"},
		{"mysqldump --password fakepw1 db", "mysqldump --password [password removed] db"},
		{"tool -Password fakepw1 -Name x", "tool -Password [password removed] -Name x"},
		{"tool --pass 'two words' -v", "tool --pass '[password removed]' -v"},
		{`tool --passphrase "two \"words\"" -v`, `tool --passphrase "[password removed]" -v`},
		{"sshpass -p fakepw1 ssh host", "sshpass -p [password removed] ssh host"},
		{"mysql -p=fakepw1 db", "mysql -p=[password removed] db"},
		{`robocopy a b /p:fakepw1`, `robocopy a b /p:[password removed]`},
		{"openssl enc -pass pass:fakepw1 -in f", "openssl enc -pass [password removed] -in f"},
		{"PGPASSWORD=fakepw1 pg_dump db", "PGPASSWORD=[password removed] pg_dump db"},
		{"set MYSQL_PWD=fakepw1&& mysqldump db", "set MYSQL_PWD=[password removed] mysqldump db"},
		{"backup.sh --api-key=fakekey1 --token fake.tok", "backup.sh --api-key=[password removed] --token [password removed]"},
		{"notify token=fake.tok secret: fakesec", "notify token=[password removed] secret: [password removed]"},
		{`{"password": "fakepw1", "user": "u"}`, `{"password": "[password removed]", "user": "u"}`},
		{"curl -u admin:fakepw1 https://x", "curl -u admin:[password removed] https://x"},
		{"curl --user=admin:fakepw1 https://x", "curl --user=admin:[password removed] https://x"},
		{"rsync rsync://backup:fakepw1@nas/share /x", "rsync rsync://backup:[password removed]@nas/share /x"},
		{`curl -H "Authorization: Bearer fake.jwt.x" https://x`, `curl -H "Authorization: Bearer [password removed]" https://x`},
		{`curl -H "Authorization: Basic ZmFrZTpwdw==" https://x`, `curl -H "Authorization: Basic [password removed]" https://x`},
		{"$p = ConvertTo-SecureString 'fakepw1' -AsPlainText -Force", "$p = ConvertTo-SecureString '[password removed]' -AsPlainText -Force"},
		// Left as they are.
		{`C:\Scripts\pre.bat "D:\Data"`, `C:\Scripts\pre.bat "D:\Data"`},
		{"find /srv -print -path x", "find /srv -print -path x"},
		{"pg_dump --dbname=db --file=/tmp/db.sql", "pg_dump --dbname=db --file=/tmp/db.sql"},
		{"echo the token is checked", "echo the token is checked"},
		{"tool --password-file /etc/x.pw", "tool --password-file /etc/x.pw"},
		{"powershell -ExecutionPolicy Bypass -File x.ps1", "powershell -ExecutionPolicy Bypass -File x.ps1"},
		// Too much rather than too little: -p is also mkdir's.
		{"mkdir -p /srv/x", "mkdir -p [password removed]"},
	}
	for _, c := range cases {
		if got := Scrub(c.in, nil); got != c.want {
			t.Errorf("%q:\n got %q\nwant %q", c.in, got, c.want)
		}
	}
}

// The access log takes the service's secrets and the password typed again
// for the call out of every detail and field; the account and address stay.
func TestAccessLogLeavesSecretsOut(t *testing.T) {
	var lines []string
	al := NewAccessLog(func(l string) { lines = append(lines, l) })
	al.SetSecrets(func() []string { return []string{"fake-server-tok", "fake-mail-pw"} })
	typed := "Fake typed PW 9"
	c := NewCaller("admin", "10.0.0.5", func() (string, error) { return typed, nil }, al)
	if err := c.Confirm(); err != nil {
		t.Fatal(err)
	}
	c.Log(EventCommands, "Backup Set x (fake-mail-pw)",
		"before", "/opt/pre.sh fake-server-tok '"+typed+"'",
		"after", "curl -u me:whatever https://x",
		"was_before", "-", "was_after", "")
	al.Log(EventSignInFailed, "admin", "10.0.0.6", "ua", "detail fake-server-tok")
	all := strings.Join(lines, "")
	for _, s := range []string{"fake-server-tok", "fake-mail-pw", typed, "whatever"} {
		if strings.Contains(all, s) {
			t.Errorf("a secret is in the access log (%d bytes)", len(s))
		}
	}
	for _, s := range []string{`before="/opt/pre.sh [password removed] '[password removed]'"`, `after="curl -u me:[password removed] https://x"`,
		`detail="Backup Set x ([password removed])"`, `account="admin"`, `ip="10.0.0.5"`, `detail="detail [password removed]"`} {
		if !strings.Contains(all, s) {
			t.Errorf("missing %s in %q", s, all)
		}
	}
	// A caller that typed nothing, and a log without secrets, still work.
	NewCaller("admin", "10.0.0.5", nil, al).Log(EventCommands, "plain", "before", "echo ok")
	NewAccessLog(func(l string) { lines = append(lines, l) }).Log(EventSignIn, "admin", "1.2.3.4", "", "password=fake1")
	if last := lines[len(lines)-2]; !strings.Contains(last, `before="echo ok"`) {
		t.Errorf("plain line %q", last)
	}
	if last := lines[len(lines)-1]; !strings.Contains(last, `detail="password=[password removed]"`) {
		t.Errorf("no secrets set: %q", last)
	}
}
