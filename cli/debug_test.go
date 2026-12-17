package main

import (
	"bytes"
	"encoding/json"
	"errors"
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
	dir, tokenFile := stoppedService(t, false)
	cfg := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfg, []byte(`{"default_pbs_id":"main","pbs_servers":{"main":{"secret":"kept"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tg, err := openDebugTarget(tokenFile)
	if err != nil {
		t.Fatal(err)
	}
	if tg.running || tg.unreachable {
		t.Fatalf("target %+v", tg)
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
	// Not an administrator: refused, the file as it was.
	isAdmin = func() bool { return false }
	if err := debugChangeTo(&bytes.Buffer{}, tokenFile, true, 0); err == nil || !strings.Contains(err.Error(), "administrator") {
		t.Errorf("not an administrator: %v", err)
	}
	if d, _ := api.ReadDebugSettingsFile(cfg); d.On {
		t.Error("changed without the right")
	}
}

// stoppedService is a service folder of a service that does not answer
// (nothing listens where the client asks), the service manager saying it
// runs or not, and this process allowed to change its settings.
func stoppedService(t *testing.T, managerSaysRunning bool) (dir, tokenFile string) {
	t.Helper()
	dir = t.TempDir()
	t.Setenv(api.TokenEnvVar, "")
	oldClient, oldRuns, oldAdmin := newDebugClient, serviceRuns, isAdmin
	newDebugClient = func(p string) *api.Client { return api.NewClientAt("http://127.0.0.1:1", p) }
	serviceRuns = func() (bool, bool) { return managerSaysRunning, true }
	isAdmin = func() bool { return true }
	t.Cleanup(func() { newDebugClient, serviceRuns, isAdmin = oldClient, oldRuns, oldAdmin })
	return dir, filepath.Join(dir, "api-token")
}

// A service the service manager says runs, that does not answer: its
// settings file is not changed, and the status says it may not be in use.
func TestDebugChangeLeavesARunningServiceThatDoesNotAnswer(t *testing.T) {
	dir, tokenFile := stoppedService(t, true)
	cfg := filepath.Join(dir, "config.json")
	orig := `{"default_pbs_id":"main"}`
	if err := os.WriteFile(cfg, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	err := debugChangeTo(&bytes.Buffer{}, tokenFile, true, time.Hour)
	if !errors.Is(err, errServiceUnreachable) {
		t.Errorf("changed a running service's file: %v", err)
	}
	if data, _ := os.ReadFile(cfg); string(data) != orig {
		t.Errorf("the file is now %s", data)
	}
	tg, err := openDebugTarget(tokenFile)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := printStoppedDebugStatus(&b, tg, time.Now()); err != nil || !strings.Contains(b.String(), "running but does not answer") {
		t.Errorf("status %q %v", b.String(), err)
	}
}

// With SALVANZA_DEBUG set here, the stopped service's status says so.
func TestDebugStatusStoppedNamesTheEnvironment(t *testing.T) {
	dir, tokenFile := stoppedService(t, false)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tg, err := openDebugTarget(tokenFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, env := range []string{"", "1"} {
		t.Setenv(api.DebugEnv, env)
		var b bytes.Buffer
		if err := printStoppedDebugStatus(&b, tg, time.Now()); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(b.String(), api.DebugEnv+" is set here"); got != (env != "") {
			t.Errorf("with %s=%q: %q", api.DebugEnv, env, b.String())
		}
		if !strings.Contains(b.String(), "not running") {
			t.Errorf("not said stopped: %q", b.String())
		}
	}
}
