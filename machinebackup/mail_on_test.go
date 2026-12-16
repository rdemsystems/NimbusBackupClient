package machinebackup

import (
	"clientcommon"
	"encoding/json"
	"errors"
	"machinebackuplib"
	"strings"
	"testing"
)

// TestCLIMailOnFlag runs the command with -mail-on. Nothing listens on the
// PBS port or the mail port, so every run fails: under success no mail is
// tried and the run says so; under failure it is tried (and cannot connect);
// a wrong value stops the run before it starts.
func TestCLIMailOnFlag(t *testing.T) {
	args := func(on string) []string {
		return []string{"-baseurl", "https://127.0.0.1:1", "-certfingerprint", "00:11",
			"-authid", "a@pbs!t", "-secret", "s", "-datastore", "ds", "-backupdev", "nosuchdisk.img",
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
