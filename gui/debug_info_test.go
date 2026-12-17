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
	withLogDir(t, t.TempDir())
	for _, withSettings := range []bool{false, true} {
		data, err := a.LogBundleWithInfoForAPI(0, withSettings)
		if err != nil {
			t.Fatal(err)
		}
		names := zipNames(t, data)
		f := names[debugInfoName]
		if f == nil {
			t.Fatalf("the bundle lacks %s: %v", debugInfoName, zipKeys(names))
		}
		if got := strings.Contains(zipText(t, f), `"Documents"`); got != withSettings {
			t.Errorf("with settings %v: the Backup Set listed is %v", withSettings, got)
		}
	}
}
