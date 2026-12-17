package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/salvanza/salvanza_client/gui/api"
)

// debugOff puts debug logging back off after a test.
func debugOff(t *testing.T) {
	t.Helper()
	env := debugEnv.Swap(false)
	t.Cleanup(func() {
		applyDebugLogging(nil)
		debugEnv.Store(env)
	})
}

// The setting is saved, applied at once and read back; off takes it away;
// a time out of range is refused.
func TestSetDebugLoggingPersists(t *testing.T) {
	strictHome(t)
	debugOff(t)
	a := &App{config: &Config{PBSServers: map[string]*PBSServer{},
		BaseURL: "https://pbs.example:8007", AuthID: "user@pbs!tok", Secret: "s", Datastore: "store1"}}
	if debugOn() {
		t.Fatal("on before it was turned on")
	}
	st, err := a.SetDebugLogging(true, 3600)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Active || !st.Setting.On || st.Setting.Until == "" || !debugOn() {
		t.Fatalf("on for an hour: %+v", st)
	}
	if c := LoadConfig(); c.Debug == nil || !c.Debug.ActiveAt(time.Now()) || c.Debug.ActiveAt(time.Now().Add(2*time.Hour)) {
		t.Errorf("saved: %+v", c.Debug)
	}
	if st, _ = a.SetDebugLogging(true, 0); st.Setting.Until != "" || !debugOn() {
		t.Errorf("until turned off: %+v", st)
	}
	if st, _ = a.SetDebugLogging(false, 0); st.Active || st.Setting.On || debugOn() {
		t.Errorf("off: %+v", st)
	}
	if c := LoadConfig(); c.Debug != nil {
		t.Errorf("off but saved: %+v", c.Debug)
	}
	for _, bad := range []int64{-1, maxDebugSeconds + 1} {
		if _, err := a.SetDebugLogging(true, bad); err == nil {
			t.Errorf("%d seconds accepted", bad)
		}
	}
	// A save of the whole settings (the window's form) keeps it.
	if _, err := a.SetDebugLogging(true, 600); err != nil {
		t.Fatal(err)
	}
	form := *a.config
	form.Debug = nil
	if err := a.SaveConfig(&form); err != nil {
		t.Fatal(err)
	}
	if c := LoadConfig(); c.Debug == nil || !c.Debug.On {
		t.Errorf("SaveConfig dropped it: %+v", c.Debug)
	}
}

// At its time the setting turns itself off, saved, and the logs say so.
func TestDebugAutoOff(t *testing.T) {
	strictHome(t)
	debugOff(t)
	a := &App{config: &Config{PBSServers: map[string]*PBSServer{}}}
	if _, err := a.SetDebugLogging(true, 120); err != nil {
		t.Fatal(err)
	}
	a.debugAutoOff(time.Now()) // not yet
	if a.config.Debug == nil || !debugOn() {
		t.Fatal("turned off before its time")
	}
	// Its time comes: debugOn is false at once, before the tick saves it.
	past := api.DebugSettings{On: true, Until: time.Now().Add(-time.Second).UTC().Format(time.RFC3339)}
	a.config.Debug = &past
	applyDebugLogging(a.config)
	if debugOn() {
		t.Error("on after its time")
	}
	a.debugAutoOff(time.Now())
	if a.config.Debug != nil {
		t.Errorf("not turned off: %+v", a.config.Debug)
	}
	if c := LoadConfig(); c.Debug != nil {
		t.Errorf("not saved off: %+v", c.Debug)
	}
	data, _ := os.ReadFile(GetServiceLogPath())
	if !strings.Contains(string(data), "Debug logging turned off automatically") {
		t.Error("the service log does not say it was turned off")
	}
}

// A time that cannot be read (a hand edit) is off, never "until turned
// off", and the tick takes the setting away.
func TestDebugUnreadableUntilIsOff(t *testing.T) {
	strictHome(t)
	debugOff(t)
	a := &App{config: &Config{PBSServers: map[string]*PBSServer{},
		Debug: &api.DebugSettings{On: true, Until: "next tuesday"}}}
	applyDebugLogging(a.config)
	if debugOn() {
		t.Fatal("an unreadable time turned debug logging on")
	}
	if st := debugStatus(a.config); st.Active {
		t.Errorf("status %+v", st)
	}
	a.debugAutoOff(time.Now())
	if a.config.Debug != nil {
		t.Errorf("not turned off: %+v", a.config.Debug)
	}
}

// The setting changed from the API, the scheduler's tick and the settings
// form at once: each change is whole, and the race detector is quiet.
func TestDebugSettingChangesAtOnce(t *testing.T) {
	strictHome(t)
	debugOff(t)
	form := debugForm()
	a := &App{config: &form}
	done := make(chan struct{})
	for g := 0; g < 3; g++ {
		go func(g int) {
			defer func() { done <- struct{}{} }()
			for i := 0; i < 20; i++ {
				switch g {
				case 0:
					_, _ = a.SetDebugLogging(i%2 == 0, 60)
				case 1:
					a.debugAutoOff(time.Now().Add(time.Hour))
				default:
					form := debugForm()
					_ = a.SaveConfig(&form)
				}
			}
		}(g)
	}
	for g := 0; g < 3; g++ {
		<-done
	}
	if _, err := a.SetDebugLogging(true, 600); err != nil {
		t.Fatal(err)
	}
	last := debugForm()
	if err := a.SaveConfig(&last); err != nil {
		t.Fatal(err)
	}
	if c := LoadConfig(); c.Debug == nil || !c.Debug.On {
		t.Errorf("the last change was lost: %+v", c.Debug)
	}
}

// debugForm is a settings form as the window saves it.
func debugForm() Config {
	return Config{PBSServers: map[string]*PBSServer{},
		BaseURL: "https://pbs.example:8007", AuthID: "user@pbs!tok", Secret: "s", Datastore: "store1"}
}

// SALVANZA_DEBUG turns it on whatever the setting.
func TestDebugEnvironment(t *testing.T) {
	debugOff(t)
	applyDebugLogging(&Config{})
	if debugOn() {
		t.Fatal("on")
	}
	debugEnv.Store(true)
	if !debugOn() {
		t.Error("the environment did not turn it on")
	}
	if st := debugStatus(&Config{}); !st.Active || !st.Env || st.Setting.On {
		t.Errorf("status %+v", st)
	}
}

// Debug lines go to the run's own log, marked [DEBUG], scrubbed, one line
// each; off, nothing is written; the protocol trace comes whole lines.
func TestWriteDebugDetail(t *testing.T) {
	debugOff(t)
	path := filepath.Join(t.TempDir(), "run.log")
	logger, err := NewRotatingLogger(path, MaxLogSize, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = logger.Close() }()
	ctx := withRun(context.Background(), nil, logger)
	writeDebugDetail(ctx, "not written %d", 1)
	debugEnv.Store(true)
	writeDebugDetail(ctx, "file %s: %s", "a.txt", "read")
	writeDebugDetail(ctx, "two\nlines")
	w := debugTrace(ctx)
	_, _ = w.Write([]byte("Authorization: PBSAPIToken=user@pbs!tok:0123-secret-4567\r\nHea"))
	_, _ = w.Write([]byte("der: x\n"))
	writeDebugDetail(ctx, `{"password": "hunter2", "secret":"s3cr3t", "passphrase=pp1"}`)
	writeDebugDetail(ctx, "Cookie: PBSAuthCookie=PBS:ticket-value; CSRFPreventionToken: csrf-value")
	data, _ := os.ReadFile(path)
	got := string(data)
	if strings.Contains(got, "not written") {
		t.Error("written while off")
	}
	for _, want := range []string{"] file a.txt: read\n", "] two\n", "] lines\n",
		"] PBS: Authorization: PBSAPIToken=user@pbs!tok:<redacted>\n", "] PBS: Header: x\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(got), "\n") {
		if !strings.HasPrefix(line, "[DEBUG] [") {
			t.Errorf("line not marked: %q", line)
		}
	}
	for _, secret := range []string{"0123-secret-4567", "hunter2", "s3cr3t", "pp1", "ticket-value", "csrf-value"} {
		if strings.Contains(got, secret) {
			t.Errorf("%q in the log:\n%s", secret, got)
		}
	}
	if logLineTime(strings.SplitN(got, "\n", 2)[0]) == "" {
		t.Error("the log viewer cannot read a debug line's time")
	}
}

// The service runs GetDebugLogging and SetDebugLogging for the app.
func TestDebugLoggingServiceCalls(t *testing.T) {
	debugOff(t)
	for _, name := range []string{"GetDebugLogging", "SetDebugLogging"} {
		if _, ok := apiCalls[name]; !ok {
			t.Fatalf("%s is not on the service's list", name)
		}
	}
	svc := strictServiceApp(t)
	if _, err := svc.CallForAPI("SetDebugLogging", json.RawMessage(`["yes", 60]`)); err == nil {
		t.Error("a string for on accepted")
	}
	out, err := svc.CallForAPI("SetDebugLogging", json.RawMessage(`[true, 86400]`))
	if err != nil {
		t.Fatal(err)
	}
	var st api.DebugStatus
	if err := json.Unmarshal(out, &st); err != nil || !st.Active || st.Setting.Until == "" {
		t.Errorf("answer %s (%v)", out, err)
	}
	out, err = svc.CallForAPI("GetDebugLogging", json.RawMessage(`[]`))
	if err != nil || !strings.Contains(string(out), `"active":true`) {
		t.Errorf("status %s (%v)", out, err)
	}
}

// The header names the program, the system and the sources' file systems.
func TestDebugHeader(t *testing.T) {
	debugOff(t)
	lines := debugHeaderLines([]string{t.TempDir()})
	all := strings.Join(lines, "\n")
	for _, want := range []string{"==== debug logging is off ====", "Program: ", "Operating system: ", "File system of "} {
		if !strings.Contains(all, want) {
			t.Errorf("no %q in:\n%s", want, all)
		}
	}
}
