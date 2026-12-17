//go:build service

package main

import (
	"encoding/json"
	"testing"

	"github.com/salvanza/salvanza_client/gui/api"
)

// The installer's WEBUI and WEBUI_NETWORK, as msiexec passes them (empty
// when not given).
func TestWebInstallArgs(t *testing.T) {
	cases := []struct {
		args        []string
		on, network string
		ok          bool
	}{
		{[]string{"-web-interface", "1", "-web-network", ""}, "1", "", true},
		{[]string{"-web-interface", "", "-web-network", "1"}, "", "1", true},
		{[]string{"-web-interface=0"}, "0", "", true},
		{[]string{"-service", "install"}, "", "", false},
	}
	for _, c := range cases {
		on, network, ok := webInstallArgs(c.args)
		if on != c.on || network != c.network || ok != c.ok {
			t.Errorf("%q: %q %q %v", c.args, on, network, ok)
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
