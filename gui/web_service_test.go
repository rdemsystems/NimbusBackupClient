//go:build service

package main

import (
	"encoding/json"
	"testing"

	"github.com/salvanza/salvanza_client/gui/api"
)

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
