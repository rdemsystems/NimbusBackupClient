//go:build service

package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/salvanza/salvanza_client/gui/api"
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

// A new set from the page gets no commands and may not reuse an ID; a
// changed set keeps its own commands; neither can set them.
func TestWebJobArgCommands(t *testing.T) {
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
	evil := stored
	evil.RunAppBefore, evil.RunAppAfter = "evil-before", "evil-after"

	// The same ID as a new set: refused, not a copy of the stored commands.
	if _, err := webJobArg(a, arg(evil), false); err == nil || !strings.Contains(err.Error(), "exists already") {
		t.Fatalf("new set with a taken ID: %v", err)
	}
	fresh := evil
	fresh.ID, fresh.Name = "other", "Other"
	got, err := webJobArg(a, arg(fresh), false)
	if err != nil || got.RunAppBefore != "" || got.RunAppAfter != "" {
		t.Fatalf("new set: %+v %v", got, err)
	}
	got, err = webJobArg(a, arg(evil), true)
	if err != nil || got.RunAppBefore != "stored-before" || got.RunAppAfter != "stored-after" {
		t.Fatalf("changed set: %q %q %v", got.RunAppBefore, got.RunAppAfter, err)
	}
	if _, err := webJobArg(a, arg(fresh), true); err == nil {
		t.Fatal("an unknown set was changed")
	}
}

// An empty secret stands for the stored one only for the same server and
// account (and the same mail server and user).
func TestWebStoredSecretsStayWithTheirServer(t *testing.T) {
	deployTestDir(t)
	a := &App{config: &Config{BaseURL: "https://pbs.example:8007", AuthID: "backup@pbs!t", Secret: "s3cret",
		SMTPHost: "mail.example", SMTPUsername: "u", SMTPPassword: "mailpw"}}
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
	smtp := func(host, user, pw string) []json.RawMessage {
		var out []json.RawMessage
		for _, v := range []any{host, "587", user, pw, false, "from@example"} {
			b, _ := json.Marshal(v)
			out = append(out, b)
		}
		return out
	}
	if err := webSMTPCall(a, smtp("evil.example", "u", "")); err == nil || a.config.SMTPHost != "mail.example" {
		t.Errorf("mail server moved with its stored password: %v", err)
	}
	if err := webSMTPCall(a, smtp("mail.example", "u", "")); err != nil || a.config.SMTPPassword != "mailpw" {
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
		"SetWebInterface", "SetWebPassword", "RequestQuit", "RequestElevation", "MinimizeToTray",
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
	for _, n := range []string{"GetScheduledJobs", "RunScheduledJobNow", "GetBackupRuns", "GetSystemInfo", "ListDirectory"} {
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
