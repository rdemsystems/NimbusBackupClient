package directorybackup

import (
	"clientcommon"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

var (
	runOK      = &clientcommon.MailCtx{}
	runPartial = &clientcommon.MailCtx{ReadErrors: []string{"/data/locked"}}
	runFailed  = &clientcommon.MailCtx{Error: errors.New("connection lost")}
)

func mailTos(ms []MailSendConfig) string {
	var to []string
	for _, m := range ms {
		to = append(to, m.To)
	}
	return strings.Join(to, ",")
}

// TestCLIMailOnFlag runs the command with -mail-on. Nothing listens on the
// PBS port or the mail port, so every run fails: under success no mail is
// tried and the run says so; under failure it is tried (and cannot connect);
// a wrong value stops the run before it starts.
func TestCLIMailOnFlag(t *testing.T) {
	dir := t.TempDir()
	args := func(on string) []string {
		return []string{"-baseurl", "https://127.0.0.1:1", "-certfingerprint", "00:11",
			"-authid", "a@pbs!t", "-secret", "s", "-datastore", "ds", "-backupdir", dir, "-novss",
			"-mail-host", "127.0.0.1", "-mail-port", "1", "-mail-from", "b@example.com", "-mail-to", "a@example.com",
			"-mail-on", on}
	}
	stdout, stderr, code := runMain(t, args("success")...)
	if code == 2 {
		t.Skip("another backup job holds the process lock on this machine")
	}
	if code != 1 || !strings.Contains(stdout, clientcommon.MailNotWantedNote) || strings.Contains(stderr, "mail server") {
		t.Errorf("-mail-on success, a failed run: exit %d, want 1 and no mail\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	stdout, stderr, code = runMain(t, args("failure")...)
	if code != 1 || !strings.Contains(stderr, "Cannot connect to the mail server") || strings.Contains(stdout, clientcommon.MailNotWantedNote) {
		t.Errorf("-mail-on failure, a failed run: exit %d, want 1 and a mail tried\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	_, stderr, code = runMain(t, args("fail")...)
	if code != 1 || !strings.Contains(stderr, `smtp: "on" is "fail": use always, failure or success`) {
		t.Errorf("-mail-on fail: exit %d\n%s", code, stderr)
	}
}

// TestOldMailConfigMailsEveryRun: a config file from before -mail-on (issue
// #183) is valid and still sends every pair a report of every run.
func TestOldMailConfigMailsEveryRun(t *testing.T) {
	raw := `{
		"baseurl": "https://pbs:8007", "authid": "user@pbs!tok", "secret": "s",
		"datastore": "ds", "backupdir": "/data",
		"smtp": {"host": "mail.example.com", "port": "587", "username": "u", "password": "p",
			"insecure": false, "mails": [{"from": "b@example.com", "to": "one@example.com"},
				{"from": "b@example.com", "to": "two@example.com"}],
			"template": {"subject": "", "body": ""}}
	}`
	var cfg Config
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	if !cfg.valid() {
		t.Fatalf("old config refused: %s", cfg.SMTP.problem())
	}
	for name, run := range map[string]*clientcommon.MailCtx{"worked": runOK, "partial": runPartial, "failed": runFailed} {
		if got := mailTos(cfg.SMTP.wantedMails(run)); got != "one@example.com,two@example.com" {
			t.Errorf("%s run: sent to %q, want both", name, got)
		}
	}
}

// TestMailOnInConfigFile: "on" in the smtp block applies to every pair, and a
// pair's own "on" wins, so one address can hear of every run and another only
// of problems, as the app's two addresses do.
func TestMailOnInConfigFile(t *testing.T) {
	raw := `{"smtp": {"host": "h", "port": "25", "on": "failure", "mails": [
		{"from": "b@x", "to": "ops@x"},
		{"from": "b@x", "to": "log@x", "on": "always"},
		{"from": "b@x", "to": "boss@x", "on": "success"}]}}`
	var cfg Config
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	if p := cfg.SMTP.problem(); p != "" {
		t.Fatal(p)
	}
	for name, c := range map[string]struct {
		run  *clientcommon.MailCtx
		want string
	}{
		"worked":  {runOK, "log@x,boss@x"},
		"partial": {runPartial, "ops@x,log@x,boss@x"},
		"failed":  {runFailed, "ops@x,log@x"},
	} {
		if got := mailTos(cfg.SMTP.wantedMails(c.run)); got != c.want {
			t.Errorf("%s run: sent to %q, want %q", name, got, c.want)
		}
	}
}

// TestMailOnRefusesUnknownValues: a mistyped value stops the run with what
// is wrong, rather than mailing more or less than asked.
func TestMailOnRefusesUnknownValues(t *testing.T) {
	base := func() *SMTPConfig {
		return &SMTPConfig{Host: "h", Port: "25", Mails: []MailSendConfig{{From: "a@x", To: "b@x"}}}
	}
	s := base()
	s.On = "errors"
	if p := s.problem(); p != `smtp: "on" is "errors": use always, failure or success` {
		t.Errorf("block: %q", p)
	}
	s = base()
	s.Mails[0].On = "Failure"
	if p := s.problem(); !strings.HasPrefix(p, `smtp: mails[0]: "on" is "Failure"`) {
		t.Errorf("pair: %q", p)
	}
	c := Config{BaseURL: "https://pbs:8007", AuthID: "a@pbs!t", Secret: "s", Datastore: "ds", BackupSourceDir: "/data", SMTP: s}
	if c.valid() {
		t.Error("a config with a bad \"on\" must not be valid")
	}
}
