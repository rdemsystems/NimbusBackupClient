//go:build service

package main

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/salvanza/salvanza_client/gui/webui"
)

// fakeRuns stands in for the service's run list (its API server).
type fakeRuns struct {
	mu        sync.Mutex
	begun     []string
	finished  map[string]string
	backupIDs map[string]string
}

func (f *fakeRuns) SetRunBackupID(id, backupID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.backupIDs == nil {
		f.backupIDs = map[string]string{}
	}
	f.backupIDs[id] = backupID
}

func (f *fakeRuns) BeginRun(name string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.begun = append(f.begun, name)
	return "run-" + name
}

func (f *fakeRuns) ReportProgress(string, float64, string) {}

func (f *fakeRuns) ReportStats(string, map[string]interface{}) {}

func (f *fakeRuns) ReportFile(string, string) {}

func (f *fakeRuns) FinishRun(id string, ok bool, message string) {
	f.FinishRunKeyed(id, ok, message, "", nil)
}

func (f *fakeRuns) FinishRunKeyed(id string, _ bool, message, _ string, _ map[string]interface{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.finished == nil {
		f.finished = map[string]string{}
	}
	f.finished[id] = message
}

// A one-off backup from the page: an administrator's only; checked before a
// run is listed; then started in the background under its own entry of the
// run list, and logged with the backup ID, the folders or disks and the
// server. A run that fails to start ends its entry with the reason.
func TestWebOneOffBackup(t *testing.T) {
	r := newWebRig(t)
	r.a.config = &Config{PBSServers: map[string]*PBSServer{
		"pbs1": {ID: "pbs1", Name: "Main", BaseURL: "https://pbs.example:8007", AuthID: "backup@pbs!t", Secret: "stored-token-secret", Datastore: "store"},
	}}
	runs := &fakeRuns{}
	r.a.runReporter = runs
	saved := webRunOneOff
	t.Cleanup(func() { webRunOneOff = saved })
	ran := make(chan webOneOff, 4)
	webRunOneOff = func(_ *App, b webOneOff, key string) error {
		if key == "" {
			t.Error("a one-off run with no key")
		}
		ran <- b
		if b.comment == "fail" {
			return errors.New("the server refused the login")
		}
		return nil
	}
	d, err := webui.NewDispatcher(r.a, []string{"StartBackup", "StartMachineBackup"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := webBackupCalls(r.a, d); err != nil {
		t.Fatal(err)
	}
	ev := webui.EventBackupStarted
	wait := func() webOneOff {
		select {
		case b := <-ran:
			return b
		case <-time.After(5 * time.Second):
			t.Fatal("the run did not start")
		}
		return webOneOff{}
	}

	// Folders, to the named server.
	if _, err := d.CallAs(r.none, "StartBackup", args(t, "directory", []string{` C:\Data `, ""}, []string{}, []string{"*.tmp"}, "laptop", true, "", "pbs1", " Before the move ", "")); err != nil {
		t.Fatal(err)
	}
	b := wait()
	if b.machine || len(b.paths) != 1 || b.paths[0] != `C:\Data` || b.excludes[0] != "*.tmp" || b.backupID != "laptop" || !b.useVSS || b.pbsServerID != "pbs1" || b.comment != "Before the move" {
		t.Fatalf("ran %#v", b)
	}
	// The run's entry carries its backup ID: a split one-off waits for each
	// part's end by it.
	runs.mu.Lock()
	gotID := runs.backupIDs["run-Before the move"]
	runs.mu.Unlock()
	if gotID != "laptop" {
		t.Fatalf("run entry's backup ID %q", gotID)
	}
	l := r.logged(ev)
	if len(l) != 1 || !strings.Contains(l[0], `folders="C:\\Data"`) || !strings.Contains(l[0], `backup="laptop"`) ||
		!strings.Contains(l[0], "pbs.example") || !strings.Contains(l[0], "mick") {
		t.Fatalf("log %q", l)
	}

	// Disks, to the default server, failing as it starts.
	if _, err := d.CallAs(r.none, "StartMachineBackup", args(t, "machine", []string{`\\.\PhysicalDrive0`}, "laptop", false, "", "", "fail", "")); err != nil {
		t.Fatal(err)
	}
	if b := wait(); !b.machine || b.paths[0] != `\\.\PhysicalDrive0` || b.backupType != "machine" {
		t.Fatalf("ran %#v", b)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		runs.mu.Lock()
		msg := runs.finished["run-fail"]
		runs.mu.Unlock()
		if msg != "" {
			if msg != "the server refused the login" {
				t.Fatalf("failed run ended with %q", msg)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the failed run's entry was not ended")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if l := r.logged(ev); len(l) != 2 || !strings.Contains(l[1], `disks="\\\\.\\PhysicalDrive0"`) {
		t.Fatalf("log %q", l)
	}

	// Refused before a run is listed or logged.
	user := webui.NewCaller("alice", "10.0.0.8", func() (string, error) { return "", nil }, webui.NewAccessLog(func(string) {}))
	user.Admin = false
	refused := []struct {
		who  *webui.Caller
		name string
		in   []any
	}{
		{user, "StartBackup", []any{"directory", []string{`C:\Data`}, []string{}, []string{}, "laptop", false, "", "", "", ""}},
		{user, "StartMachineBackup", []any{"machine", []string{"/dev/sda"}, "laptop", false, "", "", "", ""}},
		{r.none, "StartBackup", []any{"machine", []string{`C:\Data`}, []string{}, []string{}, "laptop", false, "", "", "", ""}},
		{r.none, "StartBackup", []any{"directory", []string{" ", ""}, []string{}, []string{}, "laptop", false, "", "", "", ""}},
		{r.none, "StartBackup", []any{"directory", []string{`C:\Data`}, []string{}, []string{}, "laptop", false, "best", "", "", ""}},
		{r.none, "StartBackup", []any{"directory", []string{`C:\Data`}, []string{}, []string{}, "laptop", false, "", "", "", "key"}},
		{r.none, "StartBackup", []any{"directory", []string{`C:\Data`}, []string{}, []string{}, "laptop", false, "", "nosuch", "", ""}},
		{r.none, "StartMachineBackup", []any{"directory", []string{"/dev/sda"}, "laptop", false, "", "", "", ""}},
		{r.none, "StartMachineBackup", []any{"machine", []string{}, "laptop", false, "", "", "", ""}},
	}
	for i, c := range refused {
		if _, err := d.CallAs(c.who, c.name, args(t, c.in...)); err == nil {
			t.Errorf("case %d (%s) done", i, c.name)
		} else if c.who == user && err.Error() != "This needs an administrator sign-in." {
			t.Errorf("case %d: %v", i, err)
		}
	}
	if _, err := d.CallAs(r.none, "StartBackup", args(t, "directory", []string{`C:\Data`}, []string{}, []string{}, "laptop", false, "", "", "", "")); err != nil {
		t.Fatal(err)
	}
	wait()
	runs.mu.Lock()
	begun := len(runs.begun)
	runs.mu.Unlock()
	if begun != 3 || len(r.logged(ev)) != 3 || len(ran) != 0 {
		t.Fatalf("begun %d, logged %d, queued %d", begun, len(r.logged(ev)), len(ran))
	}

	// No run list yet: refused, not run with no entry to follow.
	r.a.runReporter = nil
	if _, err := d.CallAs(r.none, "StartBackup", args(t, "directory", []string{`C:\Data`}, []string{}, []string{}, "laptop", false, "", "", "", "")); !errors.Is(err, errWebOneOffNoRuns) {
		t.Fatalf("with no run list: %v", err)
	}
}

// A one-off with no backup ID is listed under the ID its run uses:
// SALVANZA_BACKUP_ID when it is set (a container), not the hostname.
func TestWebOneOffBackupDefaultID(t *testing.T) {
	t.Setenv("SALVANZA_BACKUP_ID", "my-nas")
	r := newWebRig(t)
	r.a.config = &Config{PBSServers: map[string]*PBSServer{
		"pbs1": {ID: "pbs1", Name: "Main", BaseURL: "https://pbs.example:8007", AuthID: "backup@pbs!t", Secret: "stored-token-secret", Datastore: "store"},
	}}
	runs := &fakeRuns{}
	r.a.runReporter = runs
	saved := webRunOneOff
	t.Cleanup(func() { webRunOneOff = saved })
	ran := make(chan struct{}, 1)
	webRunOneOff = func(*App, webOneOff, string) error {
		ran <- struct{}{}
		return nil
	}
	d, err := webui.NewDispatcher(r.a, []string{"StartBackup", "StartMachineBackup"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := webBackupCalls(r.a, d); err != nil {
		t.Fatal(err)
	}
	if _, err := d.CallAs(r.none, "StartBackup", args(t, "directory", []string{"/volume1/photos"}, []string{}, []string{}, "", false, "", "pbs1", "nas", "")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ran:
	case <-time.After(5 * time.Second):
		t.Fatal("the run did not start")
	}
	runs.mu.Lock()
	defer runs.mu.Unlock()
	if got := runs.backupIDs["run-nas"]; got != "my-nas" {
		t.Fatalf("run entry's backup ID %q, want SALVANZA_BACKUP_ID's", got)
	}
}
