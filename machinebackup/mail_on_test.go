package machinebackup

import (
	"clientcommon"
	"encoding/json"
	"errors"
	"machinebackuplib"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// failingDiskArgs are the options of a run that fails at once: the device
// does not exist, and nothing listens on the PBS port or the mail port.
var failingDiskArgs = []string{"-baseurl", "https://127.0.0.1:1", "-certfingerprint", "00:11",
	"-authid", "a@pbs!t", "-secret", "s", "-datastore", "ds", "-backupdev", "nosuchdisk.img"}

var diskMailArgs = []string{"-mail-host", "127.0.0.1", "-mail-port", "1", "-mail-from", "b@example.com", "-mail-to", "a@example.com"}

func withArgs(parts ...[]string) []string {
	var out []string
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// diskMailTried says whether the run tried to send its report (it cannot
// connect) and whether it said none was wanted; never both.
func diskMailTried(t *testing.T, what, stdout, stderr string, code int) (tried, notWanted bool) {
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
	o, e, c := runMain(t, withArgs(failingDiskArgs, diskMailArgs, []string{"-mail-on", "success"})...)
	if _, notWanted := diskMailTried(t, "success", o, e, c); !notWanted {
		t.Error("-mail-on success: a failed run must not be mailed")
	}
	o, e, c = runMain(t, withArgs(failingDiskArgs, diskMailArgs, []string{"-mail-on", "failure"})...)
	if tried, _ := diskMailTried(t, "failure", o, e, c); !tried {
		t.Error("-mail-on failure: a failed run must be mailed")
	}
	o, e, c = runMain(t, withArgs(failingDiskArgs, diskMailArgs)...)
	if tried, _ := diskMailTried(t, "no -mail-on", o, e, c); !tried {
		t.Error("without -mail-on every run is mailed, as before")
	}
}

// TestCLIMailOnProblems: a wrong value stops the run, and is reported even
// when the other mail settings are missing too; -mail-on alone needs them.
func TestCLIMailOnProblems(t *testing.T) {
	_, stderr, code := runMain(t, withArgs(failingDiskArgs, diskMailArgs, []string{"-mail-on", "fail"})...)
	if code != 1 || !strings.Contains(stderr, `smtp: "on" is "fail": use always, failure or success`) {
		t.Errorf("-mail-on fail: exit %d\n%s", code, stderr)
	}
	_, stderr, code = runMain(t, withArgs(failingDiskArgs, []string{"-mail-on", "fail"})...)
	if code != 1 || !strings.Contains(stderr, `smtp: "host" and "port" are needed`) || !strings.Contains(stderr, `smtp: "on" is "fail"`) {
		t.Errorf("-mail-on fail alone: exit %d, want both problems\n%s", code, stderr)
	}
	_, stderr, code = runMain(t, withArgs(failingDiskArgs, []string{"-mail-on", "failure"})...)
	if code != 1 || !strings.Contains(stderr, `smtp: "host" and "port" are needed`) {
		t.Errorf("-mail-on failure alone: exit %d\n%s", code, stderr)
	}
}

// TestCLIMailOnConfigFile: "on" in a -config file picks the runs, and
// -mail-on on the command line wins over it, a pair's own included.
func TestCLIMailOnConfigFile(t *testing.T) {
	cfgFile := filepath.Join(t.TempDir(), "config.json")
	raw := `{"smtp": {"host": "127.0.0.1", "port": "1", "mails": [{"from": "b@example.com", "to": "a@example.com", "on": "success"}]}}`
	if err := os.WriteFile(cfgFile, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	o, e, c := runMain(t, withArgs(failingDiskArgs, []string{"-config", cfgFile})...)
	if _, notWanted := diskMailTried(t, "pair on success", o, e, c); !notWanted {
		t.Error(`a pair with "on": "success" must not be mailed a failed run`)
	}
	o, e, c = runMain(t, withArgs(failingDiskArgs, []string{"-config", cfgFile, "-mail-on", "always"})...)
	if tried, _ := diskMailTried(t, "flag over pair", o, e, c); !tried {
		t.Error("-mail-on always on the command line must win over the pair's own \"on\"")
	}
}

func diskMailTos(ms []machinebackuplib.MailSendConfig) string {
	var to []string
	for _, m := range ms {
		to = append(to, m.To)
	}
	return strings.Join(to, ",")
}

// TestDiskMailOn: backup-disk reads -mail-on (issue #183) as backup-folder
// does. A config file without "on" mails every run, as before; "on" in the
// block or a pair picks the runs; a wrong value is refused.
func TestDiskMailOn(t *testing.T) {
	ok := clientcommon.MailCtx{}
	partial := clientcommon.MailCtx{ReadErrors: []string{"sectors 100-107"}}
	failed := clientcommon.MailCtx{Error: errors.New("connection lost")}

	var old machinebackuplib.Config
	if err := json.Unmarshal([]byte(`{"smtp": {"host": "h", "port": "25",
		"mails": [{"from": "b@x", "to": "one@x"}, {"from": "b@x", "to": "two@x"}]}}`), &old); err != nil {
		t.Fatal(err)
	}
	for name, run := range map[string]clientcommon.MailCtx{"worked": ok, "partial": partial, "failed": failed} {
		if got := diskMailTos(wantedMails(old.SMTP, &run)); got != "one@x,two@x" {
			t.Errorf("old config, %s run: sent to %q, want both", name, got)
		}
	}

	var cfg machinebackuplib.Config
	if err := json.Unmarshal([]byte(`{"smtp": {"host": "h", "port": "25", "on": "failure",
		"mails": [{"from": "b@x", "to": "ops@x"}, {"from": "b@x", "to": "log@x", "on": "always"}]}}`), &cfg); err != nil {
		t.Fatal(err)
	}
	if p := mailOnProblem(cfg.SMTP); p != "" {
		t.Fatal(p)
	}
	for name, c := range map[string]struct {
		run  clientcommon.MailCtx
		want string
	}{
		"worked":  {ok, "log@x"},
		"partial": {partial, "ops@x,log@x"},
		"failed":  {failed, "ops@x,log@x"},
	} {
		if got := diskMailTos(wantedMails(cfg.SMTP, &c.run)); got != c.want {
			t.Errorf("%s run: sent to %q, want %q", name, got, c.want)
		}
	}

	full := machinebackuplib.Config{BaseURL: "https://pbs:8007", AuthID: "a@pbs!t", Secret: "s", Datastore: "ds",
		BackupDevices: []string{"/dev/sda"}, BackupType: "host",
		SMTP: &machinebackuplib.SMTPConfig{Host: "h", Port: "25", On: "failure",
			Mails: []machinebackuplib.MailSendConfig{{From: "a@x", To: "b@x"}}}}
	if p := problems(&full); len(p) != 0 {
		t.Errorf("on failure: %q", p)
	}
	full.SMTP.On = "errors"
	if got := strings.Join(problems(&full), " | "); got != `smtp: "on" is "errors": use always, failure or success` {
		t.Errorf("bad block value: %q", got)
	}
	full.SMTP.On = ""
	full.SMTP.Mails[0].On = "never"
	if got := strings.Join(problems(&full), " | "); !strings.HasPrefix(got, `smtp: mails[0]: "on" is "never"`) {
		t.Errorf("bad pair value: %q", got)
	}
}
