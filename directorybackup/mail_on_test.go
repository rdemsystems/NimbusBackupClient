package directorybackup

import (
	"clientcommon"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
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

// failingRunArgs are the options of a run that fails at once: nothing
// listens on the PBS port or on the mail port.
func failingRunArgs(dir string) []string {
	return []string{"-baseurl", "https://127.0.0.1:1", "-certfingerprint", "00:11",
		"-authid", "a@pbs!t", "-secret", "s", "-datastore", "ds", "-backupdir", dir, "-novss"}
}

var mailArgs = []string{"-mail-host", "127.0.0.1", "-mail-port", "1", "-mail-from", "b@example.com", "-mail-to", "a@example.com"}

// mailTried says whether the run tried to send its report (it cannot connect)
// and whether it said none was wanted; never both.
func mailTried(t *testing.T, what, stdout, stderr string, code int) (tried, notWanted bool) {
	t.Helper()
	if code == 2 {
		t.Skip("another backup job holds the process lock on this machine")
	}
	if code != 1 {
		t.Errorf("%s: exit %d, want 1 (the run fails)\nstdout:\n%s\nstderr:\n%s", what, code, stdout, stderr)
	}
	tried = strings.Contains(stderr, "Cannot connect to the mail server")
	notWanted = strings.Contains(stdout, clientcommon.MailNotWantedNote)
	if tried == notWanted {
		t.Errorf("%s: mail tried %v, said not wanted %v\nstdout:\n%s\nstderr:\n%s", what, tried, notWanted, stdout, stderr)
	}
	return tried, notWanted
}

// TestCLIMailOnFlag runs the command with -mail-on on a failed run: under
// success no mail is tried and the run says so; under failure it is tried;
// with no -mail-on it is tried and nothing new is printed, as before.
func TestCLIMailOnFlag(t *testing.T) {
	dir := t.TempDir()
	run := func(extra ...string) (string, string, int) {
		return runMain(t, append(append(failingRunArgs(dir), mailArgs...), extra...)...)
	}
	o, e, c := run("-mail-on", "success")
	if _, notWanted := mailTried(t, "success", o, e, c); !notWanted {
		t.Error("-mail-on success: a failed run must not be mailed")
	}
	o, e, c = run("-mail-on", "failure")
	if tried, _ := mailTried(t, "failure", o, e, c); !tried {
		t.Error("-mail-on failure: a failed run must be mailed")
	}
	o, e, c = run()
	if tried, _ := mailTried(t, "no -mail-on", o, e, c); !tried {
		t.Error("without -mail-on every run is mailed, as before")
	}
}

// TestCLIMailOnProblems: a wrong value stops the run, and is reported even
// when the other mail settings are missing too; -mail-on alone needs them.
func TestCLIMailOnProblems(t *testing.T) {
	dir := t.TempDir()
	_, stderr, code := runMain(t, append(append(failingRunArgs(dir), mailArgs...), "-mail-on", "fail")...)
	if code != 1 || !strings.Contains(stderr, `smtp: "on" is "fail": use always, failure or success`) {
		t.Errorf("-mail-on fail: exit %d\n%s", code, stderr)
	}
	_, stderr, code = runMain(t, append(failingRunArgs(dir), "-mail-on", "fail")...)
	if code != 1 || !strings.Contains(stderr, `smtp: "host" and "port" are needed`) || !strings.Contains(stderr, `smtp: "on" is "fail"`) {
		t.Errorf("-mail-on fail alone: exit %d, want both problems\n%s", code, stderr)
	}
	_, stderr, code = runMain(t, append(failingRunArgs(dir), "-mail-on", "failure")...)
	if code != 1 || !strings.Contains(stderr, `smtp: "host" and "port" are needed`) {
		t.Errorf("-mail-on failure alone: exit %d\n%s", code, stderr)
	}
}

// TestCLIMailOnConfigFile: "on" in a -config file picks the runs, and
// -mail-on on the command line wins over it, a pair's own included.
func TestCLIMailOnConfigFile(t *testing.T) {
	dir := t.TempDir()
	cfgFile := filepath.Join(t.TempDir(), "config.json")
	raw := `{"smtp": {"host": "127.0.0.1", "port": "1", "mails": [{"from": "b@example.com", "to": "a@example.com", "on": "success"}]}}`
	if err := os.WriteFile(cfgFile, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	o, e, c := runMain(t, append(failingRunArgs(dir), "-config", cfgFile)...)
	if _, notWanted := mailTried(t, "pair on success", o, e, c); !notWanted {
		t.Error(`a pair with "on": "success" must not be mailed a failed run`)
	}
	o, e, c = runMain(t, append(failingRunArgs(dir), "-config", cfgFile, "-mail-on", "always")...)
	if tried, _ := mailTried(t, "flag over pair", o, e, c); !tried {
		t.Error("-mail-on always on the command line must win over the pair's own \"on\"")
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
		t.Fatalf("old config refused: %q", cfg.problems())
	}
	for name, run := range map[string]*clientcommon.MailCtx{"worked": runOK, "partial": runPartial, "failed": runFailed} {
		if got := mailTos(cfg.SMTP.wantedMails(run)); got != "one@example.com,two@example.com" {
			t.Errorf("%s run: sent to %q, want both", name, got)
		}
	}
}

// TestMailOnInConfigFile: "on" in the smtp block applies to every pair, and a
// pair's own "on" wins, so one address can hear of every run and another only
// of problems.
func TestMailOnInConfigFile(t *testing.T) {
	raw := `{"smtp": {"host": "h", "port": "25", "on": "failure", "mails": [
		{"from": "b@x", "to": "ops@x"},
		{"from": "b@x", "to": "log@x", "on": "always"},
		{"from": "b@x", "to": "boss@x", "on": "success"}]}}`
	var cfg Config
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	if p := cfg.SMTP.problem() + cfg.SMTP.onProblem(); p != "" {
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
	if p := s.onProblem(); p != `smtp: "on" is "errors": use always, failure or success` {
		t.Errorf("block: %q", p)
	}
	s = base()
	s.Mails[0].On = "Failure"
	if p := s.onProblem(); !strings.HasPrefix(p, `smtp: mails[0]: "on" is "Failure"`) {
		t.Errorf("pair: %q", p)
	}
	c := Config{BaseURL: "https://pbs:8007", AuthID: "a@pbs!t", Secret: "s", Datastore: "ds", BackupSourceDir: "/data", SMTP: s}
	if c.valid() {
		t.Error("a config with a bad \"on\" must not be valid")
	}
}
