//go:build service

package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/salvanza/salvanza_client/gui/api"
	"github.com/salvanza/salvanza_client/gui/webui"
)

// The installer's WEBUI and WEBUI_NETWORK, as msiexec passes them (empty
// when not given).
func TestWebInstallArgs(t *testing.T) {
	cases := []struct {
		args        []string
		on, network string
		ok, bad     bool
	}{
		{[]string{"-web-interface", "1", "-web-network", ""}, "1", "", true, false},
		{[]string{"-web-interface", "", "-web-network", "1"}, "", "1", true, false},
		{[]string{"-web-interface=0"}, "0", "", true, false},
		{[]string{"-service", "install"}, "", "", false, false},
		// Nothing else may ride along, and only 1, 0 or empty.
		{[]string{"-web-interface", "1", "-apply-settings", "x.json"}, "", "", true, true},
		{[]string{"-web-interface", "1", "-web-interface", "0"}, "", "", true, true},
		{[]string{"-web-interface", "yes"}, "", "", true, true},
		{[]string{"-web-network"}, "", "", true, true},
		{[]string{"extra", "-web-network", "1"}, "", "", true, true},
	}
	for _, c := range cases {
		on, network, ok, err := webInstallArgs(c.args)
		if on != c.on || network != c.network || ok != c.ok || (err != nil) != c.bad {
			t.Errorf("%q: %q %q %v %v", c.args, on, network, ok, err)
		}
	}
	w := api.WebSettings{Enabled: true, Network: true, Port: 9000}
	if err := applyWebInstall(&w, "", "0"); err != nil || !w.Enabled || w.Network || w.Port != 9000 {
		t.Errorf("network off only: %+v %v", w, err)
	}
	if err := applyWebInstall(&w, "yes", ""); err == nil {
		t.Error("WEBUI=yes accepted")
	}
}

// A set's commands can be set and changed from the page, each time with
// the password typed again, and the change is in the access log. A new set
// may not reuse an ID (so it never gets another set's commands); a change
// that leaves the commands as they are needs no password.
func TestWebJobCommands(t *testing.T) {
	deployTestDir(t)
	schedulerOn(t, false)
	a := &App{}
	stored := wakingSet("03:00")
	stored.RunAppBefore, stored.RunAppAfter = "stored-before", "stored-after"
	if err := a.SaveScheduledJob(stored); err != nil {
		t.Fatal(err)
	}
	arg := func(j ScheduledJob) []json.RawMessage {
		b, _ := json.Marshal(j)
		return []json.RawMessage{b}
	}
	var lines []string
	log := webui.NewAccessLog(func(l string) { lines = append(lines, l) })
	checks := 0
	right := webui.NewCaller("admin", "10.0.0.5", func() (string, error) { checks++; return "fake-typed", nil }, log)
	wrong := webui.NewCaller("admin", "10.0.0.5", func() (string, error) { checks++; return "", &webui.ConfirmError{Message: "wrong"} }, log)
	none := webui.NewCaller("admin", "10.0.0.5", nil, log)
	commands := func(id string) (string, string) {
		jobs, _ := a.GetScheduledJobs()
		for _, j := range jobs {
			if j.ID == id {
				return j.RunAppBefore, j.RunAppAfter
			}
		}
		return "?", "?"
	}
	var ce *webui.ConfirmError

	// The same ID as a new set: refused, whatever its commands.
	taken := stored
	taken.RunAppBefore, taken.RunAppAfter = "", ""
	if err := webJobCall(a, right, arg(taken), false); err == nil || !strings.Contains(err.Error(), "exists already") {
		t.Fatalf("new set with a taken ID: %v", err)
	}

	// Changing the commands: refused without the password or with a wrong
	// one, nothing saved; saved with it, and logged.
	changed := stored
	changed.RunAppBefore = "new-before"
	if err := webJobCall(a, none, arg(changed), true); !errors.As(err, &ce) {
		t.Fatalf("no password: %v", err)
	}
	if err := webJobCall(a, wrong, arg(changed), true); !errors.As(err, &ce) {
		t.Fatalf("wrong password: %v", err)
	}
	if b, _ := commands("nl"); b != "stored-before" {
		t.Fatalf("saved without the password: %q", b)
	}
	if err := webJobCall(a, right, arg(changed), true); err != nil {
		t.Fatal(err)
	}
	if b, af := commands("nl"); b != "new-before" || af != "stored-after" {
		t.Fatalf("after the change: %q %q", b, af)
	}
	if len(lines) != 1 || !strings.Contains(lines[0], "event=commands-changed") || !strings.Contains(lines[0], ` before="new-before"`) ||
		!strings.Contains(lines[0], ` was_before="stored-before"`) || !strings.Contains(lines[0], ` after="stored-after"`) || !strings.Contains(lines[0], `ip="10.0.0.5"`) {
		t.Fatalf("access log %q", lines)
	}

	// The commands left as they are: no password, nothing logged.
	n := checks
	changed.Name = "Renamed"
	if err := webJobCall(a, none, arg(changed), true); err != nil || checks != n || len(lines) != 1 {
		t.Fatalf("rename: %v, checks %d, log %d", err, checks-n, len(lines))
	}

	// A new set: none needs no password; with commands it does.
	fresh := wakingSet("04:00")
	fresh.ID, fresh.Name = "other", "Other"
	if err := webJobCall(a, none, arg(fresh), false); err != nil {
		t.Fatal(err)
	}
	fresh2 := fresh
	fresh2.ID, fresh2.Name, fresh2.RunAppAfter = "third", "Third", "after-3"
	if err := webJobCall(a, none, arg(fresh2), false); !errors.As(err, &ce) {
		t.Fatalf("new set with a command, no password: %v", err)
	}
	if err := webJobCall(a, right, arg(fresh2), false); err != nil {
		t.Fatal(err)
	}
	if _, af := commands("third"); af != "after-3" {
		t.Fatalf("new set's command %q", af)
	}
	if _, err := webJobArg(a, arg(wakingSet("05:00")), true); err != nil {
		t.Fatalf("existing set: %v", err)
	}
	unknown := fresh
	unknown.ID = "nope"
	if err := webJobCall(a, right, arg(unknown), true); err == nil {
		t.Fatal("an unknown set was changed")
	}
}

// A set's commands saved from the page are logged without the passwords:
// the one typed again, and every secret in the service's settings. (All
// made up for the test.)
func TestWebCommandsLoggedWithoutSecrets(t *testing.T) {
	deployTestDir(t)
	schedulerOn(t, false)
	a := &App{}
	stored := wakingSet("03:00")
	if err := a.SaveScheduledJob(stored); err != nil {
		t.Fatal(err)
	}
	secrets := []string{"fake-legacy-tok", "fake-srv-tok", "fake-srv-pw", "fake-key-pass", "fake-mail-pw", "fake-share-pw"}
	a.config = &Config{Secret: secrets[0], SMTPPassword: secrets[4],
		PBSServers:  map[string]*PBSServer{"p1": {ID: "p1", Secret: secrets[1], Password: secrets[2], EncryptionKeyPassphrase: secrets[3]}, "nil": nil},
		ShareLogins: map[string]*ShareLogin{"nas": {Password: secrets[5]}, "none": nil}}
	got := strings.Join(configSecretList(a.config), "\n")
	for i, s := range secrets {
		if !strings.Contains(got, s) {
			t.Errorf("secret %d missing from configSecretList", i)
		}
	}
	if configSecretList(nil) != nil || configSecretList(&Config{}) != nil {
		t.Error("no settings: secrets")
	}
	// Saving publishes them.
	if err := a.config.Save(); err != nil {
		t.Fatal(err)
	}
	if strings.Join(knownConfigSecrets(), "\n") == "" {
		t.Fatal("nothing published")
	}
	var lines []string
	log := webui.NewAccessLog(func(l string) { lines = append(lines, l) })
	log.SetSecrets(knownConfigSecrets)
	typed := "Fake-Admin-PW"
	right := webui.NewCaller("admin", "10.0.0.5", func() (string, error) { return typed, nil }, log)
	changed := stored
	changed.RunAppBefore = "/opt/pre.sh " + strings.Join(secrets, " ") + " " + typed
	changed.RunAppAfter = "mysqldump --password=fake-other db"
	b, _ := json.Marshal(changed)
	if err := webJobCall(a, right, []json.RawMessage{b}, true); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(lines, "")
	for i, s := range append(secrets, typed, "fake-other") {
		if strings.Contains(all, s) {
			t.Errorf("secret %d is in the access log", i)
		}
	}
	if !strings.Contains(all, `before="/opt/pre.sh [password removed] [password removed]`) || !strings.Contains(all, `after="mysqldump --password=[password removed] db"`) {
		t.Errorf("access log %q", all)
	}
	// The set itself keeps the commands as typed.
	jobs, _ := a.GetScheduledJobs()
	if len(jobs) != 1 || jobs[0].RunAppBefore != changed.RunAppBefore {
		t.Error("the stored command changed")
	}
}

// The service does not start the web interface with the web password as
// its sign-in outside a container (a config.json edited by hand, or
// SALVANZA_WEBUI_AUTH=password), and says why.
func TestWebPasswordStartRefusedOutsideContainer(t *testing.T) {
	deployTestDir(t)
	saved := webContainer
	t.Cleanup(func() { webContainer = saved })
	webContainer = func() string { return "" }
	t.Setenv(envWebAuth, "")
	a := &App{config: &Config{}}
	w := &webService{app: a, runs: func() api.RunsResponse { return api.RunsResponse{} }, accessLog: webui.NewAccessLog(nil)}
	for name, cfg := range map[string]*Config{
		"setting":     {WebInterface: &api.WebSettings{Enabled: true, Auth: api.WebAuthPassword, PasswordHash: "x"}},
		"environment": {WebInterface: &api.WebSettings{Enabled: true, PasswordHash: "x"}},
	} {
		if name == "environment" {
			t.Setenv(envWebAuth, "password")
		}
		webSettingsMu.Lock()
		st := w.Apply(cfg)
		webSettingsMu.Unlock()
		if st.Running || !strings.Contains(st.Error, "only for an application container") {
			t.Errorf("%s: running %v, error %q", name, st.Running, st.Error)
		}
	}
	if err := w.startLocked(api.WebSettings{Enabled: true, Auth: api.WebAuthPassword, PasswordHash: "x"}); !errors.Is(err, api.ErrWebPasswordNotHere) {
		t.Errorf("startLocked: %v", err)
	}
}

// A connection test with an empty secret uses the stored one only for the
// same address and pinned certificate: a changed fingerprint or a changed
// address (here only the port) gets errStoredSecretElsewhere.
func TestWebConnectionTestKeepsSecretWithItsCertificate(t *testing.T) {
	deployTestDir(t)
	a := &App{config: &Config{BaseURL: "https://pbs.example:8007", AuthID: "backup@pbs!t", Secret: "s3cret",
		CertFingerprint: fpOf("AA")}}
	raw := func(v any) []json.RawMessage {
		b, _ := json.Marshal(v)
		return []json.RawMessage{b}
	}
	if _, err := webTestConfigArg(a, raw(Config{BaseURL: "https://PBS.example:8007/", AuthID: "backup@pbs!t", CertFingerprint: strings.ToLower(fpOf("AA"))})); err != nil {
		t.Errorf("same server and certificate refused: %v", err)
	}
	for name, c := range map[string]Config{
		"other fingerprint": {BaseURL: "https://pbs.example:8007", AuthID: "backup@pbs!t", CertFingerprint: fpOf("BB")},
		"no fingerprint":    {BaseURL: "https://pbs.example:8007", AuthID: "backup@pbs!t"},
		"other address":     {BaseURL: "https://evil.example:8007", AuthID: "backup@pbs!t", CertFingerprint: fpOf("AA")},
	} {
		if _, err := webTestConfigArg(a, raw(c)); err == nil {
			t.Errorf("%s: the stored secret would be used", name)
		}
	}
	if _, err := webTestConfigArg(a, raw(Config{BaseURL: "https://pbs.example:8007", AuthID: "backup@pbs!t", CertFingerprint: fpOf("BB")})); !errors.Is(err, errStoredSecretElsewhere) {
		t.Errorf("other fingerprint: %v", err)
	}
	if _, err := webTestConfigArg(a, raw(Config{BaseURL: "https://pbs.example:8443", AuthID: "backup@pbs!t", CertFingerprint: fpOf("AA")})); err == nil {
		t.Error("other port: the stored secret would be used")
	}
	if _, err := webTestConfigArg(a, raw(Config{BaseURL: "https://evil.example:8007", AuthID: "backup@pbs!t", CertFingerprint: fpOf("BB"), Secret: "typed"})); err != nil {
		t.Errorf("a typed secret refused: %v", err)
	}
}

// An empty secret stands for the stored one only for the same server and
// account (and the same mail server and user).
func TestWebStoredSecretsStayWithTheirServer(t *testing.T) {
	deployTestDir(t)
	a := &App{config: &Config{BaseURL: "https://pbs.example:8007", AuthID: "backup@pbs!t", Secret: "s3cret",
		SMTPHost: "mail.example", SMTPPort: "587", SMTPUsername: "u", SMTPPassword: "mailpw"}}
	if err := a.config.AddPBSServer(&PBSServer{ID: "p1", Name: "P1", BaseURL: "https://pbs.example:8007", AuthID: "backup@pbs!t",
		Secret: "s3cret", Datastore: "ds"}); err != nil {
		t.Fatal(err)
	}
	raw := func(v any) []json.RawMessage {
		b, _ := json.Marshal(v)
		return []json.RawMessage{b}
	}
	if _, err := webTestConfigArg(a, raw(Config{BaseURL: "https://pbs.example:8007/", AuthID: "backup@pbs!t"})); err != nil {
		t.Errorf("same server refused: %v", err)
	}
	for name, c := range map[string]Config{
		"other address": {BaseURL: "https://evil.example:8007", AuthID: "backup@pbs!t"},
		"other account": {BaseURL: "https://pbs.example:8007", AuthID: "root@pam"},
	} {
		if _, err := webTestConfigArg(a, raw(c)); err == nil {
			t.Errorf("%s: the stored secret would be used", name)
		}
	}
	if _, err := webTestConfigArg(a, raw(Config{BaseURL: "https://evil.example:8007", AuthID: "x", Secret: "typed"})); err != nil {
		t.Errorf("a typed secret refused: %v", err)
	}
	if _, err := webServerArg(a, raw(PBSServer{ID: "p1", BaseURL: "https://evil.example:8007", AuthID: "backup@pbs!t"})); err == nil {
		t.Error("server moved with its stored secret")
	}
	if _, err := webServerArg(a, raw(PBSServer{ID: "p1", Name: "Renamed", BaseURL: "https://pbs.example:8007", AuthID: "backup@pbs!t"})); err != nil {
		t.Errorf("rename refused: %v", err)
	}
	// The pinned certificate changed, or the port: the stored secret stays
	// behind too, both for a token and for a password.
	if _, err := webServerArg(a, raw(PBSServer{ID: "p1", BaseURL: "https://pbs.example:8007", AuthID: "backup@pbs!t", CertFingerprint: "AA:BB"})); !errors.Is(err, errStoredSecretElsewhere) {
		t.Errorf("fingerprint changed with the stored secret: %v", err)
	}
	if _, err := webServerArg(a, raw(PBSServer{ID: "p1", BaseURL: "https://pbs.example:9999", AuthID: "backup@pbs!t"})); !errors.Is(err, errStoredSecretElsewhere) {
		t.Errorf("port changed with the stored secret: %v", err)
	}
	// A typed secret may go anywhere.
	if _, err := webServerArg(a, raw(PBSServer{ID: "p1", BaseURL: "https://other.example:8007", AuthID: "backup@pbs!t", Secret: "typed", CertFingerprint: "AA:BB"})); err != nil {
		t.Errorf("typed secret refused: %v", err)
	}
	smtp := func(host, port, user, pw string, insecure bool) []json.RawMessage {
		var out []json.RawMessage
		for _, v := range []any{host, port, user, pw, insecure, "from@example"} {
			b, _ := json.Marshal(v)
			out = append(out, b)
		}
		return out
	}
	for name, in := range map[string][]json.RawMessage{
		"host":     smtp("evil.example", "587", "u", "", false),
		"port":     smtp("mail.example", "2525", "u", "", false),
		"user":     smtp("mail.example", "587", "other", "", false),
		"insecure": smtp("mail.example", "587", "u", "", true),
	} {
		if err := webSMTPCall(a, in); err == nil || a.config.SMTPHost != "mail.example" || a.config.SMTPInsecure {
			t.Errorf("%s changed with the stored mail password: %v", name, err)
		}
	}
	smtp4 := func(host, user, pw string) []json.RawMessage { return smtp(host, "587", user, pw, false) }
	if err := webSMTPCall(a, smtp4("evil.example", "u", "")); err == nil || a.config.SMTPHost != "mail.example" {
		t.Errorf("mail server moved with its stored password: %v", err)
	}
	if err := webSMTPCall(a, smtp4("mail.example", "u", "")); err != nil || a.config.SMTPPassword != "mailpw" {
		t.Errorf("same mail server: %v", err)
	}
}

// Every name on the web page's list is a stand-in or a method of the
// service's App, and what must never reach the page is not on it.
func TestWebCallNamesResolve(t *testing.T) {
	a := &App{config: &Config{}}
	w := &webService{app: a, runs: func() api.RunsResponse { return api.RunsResponse{} }}
	d, err := w.dispatcher()
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{
		"SetWebInterface", "SetWebPassword", "UnblockWebAddress", "RequestQuit", "RequestElevation", "MinimizeToTray",
		"OpenLogsFolder", "OpenServiceLogsFolder", "OpenEncryptionKeyDialog", "OpenEncryptionKeySaveDialog",
		"OpenMasterKeyFileDialog", "ChooseMasterKeyFolder", "PrintPaperKeyInBrowser", "SaveLogs", "SaveManual",
		"AdminSaveBlob", "AdminUploadLog", "SaveEncryptionKeyCopy", "ExportSettings", "ImportSettings",
		"InstallService", "RemoveService", "StartBackgroundService", "StopBackgroundService", "ConnectService",
		"UseOwnSettings", "InstallSnapshotModule", "SaveConfig", "GetConfig",
	} {
		if d.Allowed(n) {
			t.Errorf("%s is on the web page's list", n)
		}
	}
	for _, n := range []string{"GetScheduledJobs", "RunScheduledJobNow", "GetBackupRuns", "GetSystemInfo", "ListDirectory",
		"GetDebugLogging", "SetDebugLogging"} {
		if !d.Allowed(n) {
			t.Errorf("%s is missing from the web page's list", n)
		}
	}
	res, err := d.Call("GetSystemInfo", nil)
	if err != nil {
		t.Fatal(err)
	}
	info := res.(map[string]interface{})
	if info["service_connected"] != true || info["is_admin"] != true || info["web"] != true {
		t.Errorf("GetSystemInfo %v", info)
	}
	if res, err := d.Call("GetBackupRuns", []json.RawMessage{}); err != nil || len(res.([]BackupRunInfo)) != 0 {
		t.Errorf("GetBackupRuns %v %v", res, err)
	}
	// A key path outside the service's folder is refused (apiCalls' check).
	if _, err := d.Call("GenerateEncryptionKeyFile", []json.RawMessage{json.RawMessage(`"/etc/passwd"`)}); err == nil {
		t.Error("a key was written outside the settings folder")
	}
}
