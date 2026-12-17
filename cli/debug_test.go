package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/salvanza/salvanza_client/gui/api"
)

func TestDebugStateLine(t *testing.T) {
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	on7 := api.NewDebugSettings(true, 7*24*time.Hour, now)
	forever := api.NewDebugSettings(true, 0, now)
	past := api.NewDebugSettings(true, time.Hour, now.Add(-2*time.Hour))
	for _, tc := range []struct {
		st   api.DebugStatus
		want string
	}{
		{api.DebugStatus{}, "off"},
		{api.DebugStatus{Setting: on7, Active: true}, "(in 7d)"},
		{api.DebugStatus{Setting: forever, Active: true}, "on until turned off"},
		{api.DebugStatus{Setting: past}, "off (its time has passed)"},
	} {
		if got := debugStateLine(tc.st, now); !strings.Contains(got, tc.want) {
			t.Errorf("debugStateLine(%+v) = %q, want %q in it", tc.st, got, tc.want)
		}
	}
	for d, want := range map[time.Duration]string{90 * time.Minute: "1h 30m", 25*time.Hour + time.Minute: "1d 1h 1m", 10 * time.Second: "less than a minute"} {
		if got := roundDebugLeft(d); got != want {
			t.Errorf("roundDebugLeft(%v) = %q, want %q", d, got, want)
		}
	}
	var b bytes.Buffer
	printDebugStatus(&b, api.DebugStatus{Env: true}, now)
	if !strings.Contains(b.String(), api.DebugEnv) {
		t.Errorf("the environment variable is not named: %s", b.String())
	}
}

// With the service stopped, the setting goes into its config.json and every
// other setting stays as it was.
func TestDebugChangeEditsTheStoppedServicesSettings(t *testing.T) {
	if !debugIsAdmin() {
		t.Skip("needs root or an elevated prompt")
	}
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfg, []byte(`{"default_pbs_id":"main","pbs_servers":{"main":{"secret":"kept"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(api.TokenEnvVar, "")
	// No service answers on this port.
	old := newDebugClient
	newDebugClient = func(p string) *api.Client { return api.NewClientAt("http://127.0.0.1:1", p) }
	t.Cleanup(func() { newDebugClient = old })
	tokenFile := filepath.Join(dir, "api-token")
	tg, err := openDebugTarget(tokenFile)
	if err != nil {
		t.Fatal(err)
	}
	if tg.running {
		t.Skip("a service answers where the test expected none")
	}
	debugChange(tokenFile, true, 30*24*time.Hour)
	d, err := api.ReadDebugSettingsFile(cfg)
	if err != nil || !d.On || !d.ActiveAt(time.Now().Add(29*24*time.Hour)) || d.ActiveAt(time.Now().Add(31*24*time.Hour)) {
		t.Fatalf("after on -for 30d: %+v, %v", d, err)
	}
	debugChange(tokenFile, false, 0)
	data, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["debug"]; ok || !strings.Contains(string(data), `"kept"`) || !strings.Contains(string(data), `"main"`) {
		t.Errorf("after off the file is %s", data)
	}
}
