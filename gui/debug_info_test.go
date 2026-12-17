package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// debugInfoApp is an App with a server and a Backup Set full of secrets,
// e-mail addresses and commands, none of which may reach debug-info.txt.
func debugInfoApp(t *testing.T) *App {
	t.Helper()
	strictHome(t)
	a := &App{isServiceProcess: true, config: &Config{
		PBSServers: map[string]*PBSServer{"main": {
			ID: "main", BaseURL: "https://user:pw-in-url@pbs.example:8007/some/path?q=1", AuthID: "backup@pbs!tok",
			Secret: "token-secret-1234", Password: "server-password-5678", Datastore: "store1",
			EncryptionKeyFile: "/keys/k.json", EncryptionKeyPassphrase: "key-passphrase-90",
		}},
		DefaultPBSID: "main",
		SMTPHost:     "smtp.example", SMTPUsername: "mailer@example.org", SMTPPassword: "smtp-password-42",
		EmailFrom: "from@example.org",
	}}
	p, err := getScheduledJobsPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	jobs := []ScheduledJob{{
		ID: "j1", Name: "Documents", BackupDirs: []string{"/data/docs"}, BackupID: "pc1", PBSServerID: "main",
		Enabled: true, EmailOnFailure: true, EmailOnFailureTo: "owner@example.org",
		RunAppBefore: "/bin/mount-it --password=cmd-secret-77", ExcludeList: []string{"*.tmp"},
	}}
	data, err := json.Marshal(jobs)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return a
}

var debugInfoSecrets = []string{
	"token-secret-1234", "server-password-5678", "key-passphrase-90", "smtp-password-42", "pw-in-url",
	"mailer@example.org", "from@example.org", "owner@example.org", "cmd-secret-77", "mount-it", "/some/path",
}

func TestDebugInfoWithSettingsLeavesSecretsOut(t *testing.T) {
	info := debugInfoApp(t).debugInfoText(true)
	for _, want := range []string{
		"Program:", "Operating system:", "Time zone:", "File system of /data/docs",
		`server "main": https://pbs.example:8007, datastore "store1"`, "key set (encrypt)",
		`"Documents" (id j1)`, `sources ["/data/docs"]`, "1 exclusion patterns", "program before set, after not set",
		"e-mail account: server set, user set, password set, from set",
	} {
		if !strings.Contains(info, want) {
			t.Errorf("debug-info.txt lacks %q:\n%s", want, info)
		}
	}
	for _, s := range debugInfoSecrets {
		if strings.Contains(info, s) {
			t.Errorf("debug-info.txt has %q:\n%s", s, info)
		}
	}
}

func TestDebugInfoWithoutTheTokenHasNoSettings(t *testing.T) {
	info := debugInfoApp(t).debugInfoText(false)
	if !strings.Contains(info, "Operating system:") || !strings.Contains(info, "Settings and Backup Sets: not included") {
		t.Errorf("debug-info.txt without the token:\n%s", info)
	}
	for _, s := range append(debugInfoSecrets, "/data/docs", "store1", "Documents", "pbs.example") {
		if strings.Contains(info, s) {
			t.Errorf("debug-info.txt without the token has %q:\n%s", s, info)
		}
	}
}

func TestServiceBundleHasDebugInfo(t *testing.T) {
	a := debugInfoApp(t)
	dir := t.TempDir()
	withLogDir(t, dir)
	for _, n := range []string{"backup-service.log", "debug-service.log", "debug-service.log.20261201-010203.gz"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("[INFO] x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, full := range []bool{false, true} {
		data, err := a.LogBundleWithInfoForAPI(0, full, a.DebugInfoForAPI(full))
		if err != nil {
			t.Fatal(err)
		}
		names := zipNames(t, data)
		f := names[debugInfoName]
		if f == nil {
			t.Fatalf("the bundle lacks %s: %v", debugInfoName, zipKeys(names))
		}
		if got := strings.Contains(zipText(t, f), `"Documents"`); got != full {
			t.Errorf("with the token %v: the Backup Set listed is %v", full, got)
		}
		// The debug log only with the token; the others always.
		if names["backup-service.log"] == nil {
			t.Errorf("with the token %v: no backup log: %v", full, zipKeys(names))
		}
		for _, n := range []string{"debug-service.log", "debug-service.log.20261201-010203.gz"} {
			if got := names[n] != nil; got != full {
				t.Errorf("with the token %v: %s in the bundle is %v", full, n, got)
			}
		}
	}
}

// Without the token the debug log is neither listed nor read.
func TestDebugLogOnlyWithTheToken(t *testing.T) {
	a := &App{config: &Config{PBSServers: map[string]*PBSServer{}}, isServiceProcess: true}
	dir := t.TempDir()
	withLogDir(t, dir)
	for _, n := range []string{"backup-service.log", "debug-service.log"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("[INFO] x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, full := range []bool{false, true} {
		raw, err := a.ListLogsForAPIAs(full)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(string(raw), "debug-service.log"); got != full {
			t.Errorf("with the token %v: listed %v: %s", full, got, raw)
		}
		_, err = a.ReadLogForAPIAs(json.RawMessage(`{"folder":0,"name":"debug-service.log"}`), full)
		if (err == nil) != full {
			t.Errorf("with the token %v: read: %v", full, err)
		}
		if _, err := a.ReadLogForAPIAs(json.RawMessage(`{"folder":0,"name":"backup-service.log"}`), full); err != nil {
			t.Errorf("with the token %v: the backup log: %v", full, err)
		}
	}
	if raw, _ := a.ListLogsForAPI(); strings.Contains(string(raw), "debug-") {
		t.Errorf("the plain list has the debug log: %s", raw)
	}
}
