package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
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

// debugLogDir points the logs at a new folder, with the debug log let go
// after the test.
func debugLogDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	withLogDir(t, dir)
	t.Cleanup(closeDebugLog)
	return dir
}

// readLogText is a log file's text, a compressed part unpacked.
func readLogText(t *testing.T, p string) string {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(p, ".gz") {
		return string(data)
	}
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("%s: %v", p, err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("%s: %v", p, err)
	}
	return string(out)
}

// readDebugLog is the debug log's current file.
func readDebugLog(t *testing.T, dir string) string {
	t.Helper()
	data, _ := os.ReadFile(filepath.Join(dir, debugLogName()))
	return string(data)
}

// Debug lines go to the debug log, not the run's own log, marked [DEBUG]
// and with the run, scrubbed, one line each; off, nothing is written; the
// protocol trace comes whole lines.
func TestWriteDebugDetail(t *testing.T) {
	debugOff(t)
	dir := debugLogDir(t)
	path := filepath.Join(dir, "backup-20261217-101500-host1.log")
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
	if run, _ := os.ReadFile(path); len(run) > 0 {
		t.Errorf("the run log has debug lines:\n%s", run)
	}
	got := readDebugLog(t, dir)
	if strings.Contains(got, "not written") {
		t.Error("written while off")
	}
	tag := "] [backup-20261217-101500-host1] "
	for _, want := range []string{tag + "file a.txt: read\n", tag + "two\n", tag + "lines\n",
		tag + "PBS: Authorization: PBSAPIToken=user@pbs!tok:<redacted>\n", tag + "PBS: Header: x\n"} {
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
	if kind, _, _, ok := classifyLog(debugLogName()); !ok || kind != debugLogKind {
		t.Errorf("the debug log is listed as %q %v", kind, ok)
	}
}

// A run writes per-entry detail up to its limit, then one line that says
// so; its few run lines still go in; the next run has a limit of its own,
// and a restore one apart from both.
func TestDebugRunDetailLimit(t *testing.T) {
	debugOff(t)
	dir := debugLogDir(t)
	debugEnv.Store(true)
	runA, err := NewRotatingLogger(filepath.Join(dir, "backup-20261217-101500-a.log"), MaxLogSize, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = runA.Close() }()
	ctxA := withRun(context.Background(), nil, runA)
	line := strings.Repeat("x", 1<<20)
	for i := 0; i < debugRunDetailLimit>>20+5; i++ {
		writeDebugEntry(ctxA, line)
	}
	writeDebugDetail(ctxA, "Timing: run lines still go in")
	writeDebugEntry(ctxA, "entry after the limit")
	ctxR := withDebugBudget(context.Background(), "restore r1")
	writeDebugEntry(ctxR, "restored entry")
	forgetDebugRun(runA)
	writeDebugEntry(withRun(context.Background(), nil, runA), "a new run on the same log")
	closeDebugLog()
	var all strings.Builder
	paths, _ := filepath.Glob(filepath.Join(dir, "debug-*"))
	for _, p := range paths {
		all.WriteString(readLogText(t, p))
	}
	got := all.String()
	if n := strings.Count(got, "Per-entry detail stopped at 50 MB for this run"); n != 1 {
		t.Errorf("the limit line %d times", n)
	}
	if n := strings.Count(got, line); n < debugRunDetailLimit>>20 || n > debugRunDetailLimit>>20+1 {
		t.Errorf("%d lines of 1 MB written", n)
	}
	for _, want := range []string{"Timing: run lines still go in", "] [restore r1] restored entry", "a new run on the same log"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q", want)
		}
	}
	if strings.Contains(got, "entry after the limit") {
		t.Error("an entry after the limit was written")
	}
	if len(paths) > debugLogParts+1 {
		t.Errorf("%d debug log files", len(paths))
	}
}

// Turning off (here by its time) lets go of the debug log but keeps its
// files, and the normal logs keep their own parts; a week after its last
// line a file is removed.
func TestDebugAutoOffKeepsTheDebugLog(t *testing.T) {
	strictHome(t)
	debugOff(t)
	dir := debugLogDir(t)
	d := api.NewDebugSettings(true, time.Hour, time.Now())
	a := &App{config: &Config{PBSServers: map[string]*PBSServer{}, Debug: &d}}
	applyDebugLogging(a.config)
	writeDebugDetail(context.Background(), "a line while on")
	old := filepath.Join(dir, "debug-service.log.20261101-010203.gz")
	if err := os.WriteFile(old, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	weekAgo := time.Now().Add(-debugLogKeep - time.Hour)
	if err := os.Chtimes(old, weekAgo, weekAgo); err != nil {
		t.Fatal(err)
	}
	lastDebugPrune.Store(0)
	a.debugAutoOff(time.Now().Add(2 * time.Hour))
	if debugOn() {
		t.Fatal("still on")
	}
	if !strings.Contains(readDebugLog(t, dir), "a line while on") {
		t.Error("the debug log is gone at auto off")
	}
	if _, err := os.Stat(old); err == nil {
		t.Error("a debug log file a week old was kept")
	}
	pruneDebugLogs(dir, time.Now().Add(debugLogKeep+time.Hour))
	if _, err := os.Stat(filepath.Join(dir, debugLogName())); err == nil {
		t.Error("the debug log was kept past its week")
	}
}

// The scrubber takes each kind of secret out, whole, and leaves lines
// without one as they were.
func TestDebugScrub(t *testing.T) {
	for _, c := range []struct{ in, want, secret string }{
		{`{"password": "two words \"and\" quotes", "x": 1}`, `{"password": "<redacted>", "x": 1}`, "two words"},
		{`{"secret":'single quoted value'}`, `{"secret":'<redacted>'}`, "single quoted"},
		{`{"data":{"ticket":"PBS:root@pam:6767:ABC::sig/xyz==","CSRFPreventionToken":"6767:abc"}}`,
			`{"data":{"ticket":"<redacted>","CSRFPreventionToken":"<redacted>"}}`, "sig/xyz"},
		{"Authorization: PBSAPIToken=user@pbs!tok:0123-secret", "Authorization: PBSAPIToken=user@pbs!tok:<redacted>", "0123-secret"},
		{"GET /x?auth=PBSAPIToken%3Duser%40pbs%21tok%3Aenc-secret", "GET /x?auth=PBSAPIToken%3Duser%40pbs%21tok%3A<redacted>", "enc-secret"},
		{"Cookie: PBSAuthCookie%3DPBS%3Aticket-enc", "Cookie: PBSAuthCookie%3D<redacted>", "ticket-enc"},
		{"Authorization: Basic dXNlcjpwYXNz", "Authorization: Basic <redacted>", "dXNlcjpwYXNz"},
		{`"authorization": "Bearer eyJhbGciOi.payload.sig"`, `"authorization": "Bearer <redacted>"`, "eyJhbGciOi"},
		{"sent bearer abcdefghijklmnopqrstuvwxyz", "sent bearer <redacted>", "abcdefghijkl"},
		{"url https://me@example.com:pa55@pbs.example:8007/api2", "url https://<redacted>@pbs.example:8007/api2", "pa55"},
		{"smb://DOMAIN;user:pw@nas/share", "smb://<redacted>@nas/share", "pw@"},
		{"api_token=abc123 apikey: k1 X-Api-Key=k2 pwd=p1 passwd:p2 key=k3", "api_token=<redacted> apikey: <redacted> X-Api-Key=<redacted> pwd=<redacted> passwd:<redacted> key=<redacted>", "abc123"},
		{"form password%3Dpct-secret&x=1", "form password%3D<redacted>&x=1", "pct-secret"},
		{"SMTPPassword:hunter2 EncryptionKeyPassphrase:pp", "SMTPPassword:<redacted> EncryptionKeyPassphrase:<redacted>", "hunter2"},
		{`C:\Users\me\Documents\report.docx backed up (5 bytes)`, `C:\Users\me\Documents\report.docx backed up (5 bytes)`, ""},
		{"/srv/keys/server.pem: read, 3 KB", "/srv/keys/server.pem: read, 3 KB", ""},
	} {
		got := debugScrub(c.in)
		if got != c.want {
			t.Errorf("debugScrub(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
		if c.secret != "" && strings.Contains(got, c.secret) {
			t.Errorf("%q left in %q", c.secret, got)
		}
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
