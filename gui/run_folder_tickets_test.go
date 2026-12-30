package main

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/salvanza/salvanza_client/gui/api"
)

// stubTickets gives the service a ticket store of its own on a clock the
// test moves (*now), and a password check that takes "right" only.
func stubTickets(t *testing.T) *time.Time {
	t.Helper()
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	oldStore, oldCheck, oldApp := runFolderTickets, ticketPasswordCheck, appTicketNow
	runFolderTickets = newRunFolderTicketStore(func() time.Time { return now })
	ticketPasswordCheck = func(_ *App, _, password string) error {
		if password == "right" {
			return nil
		}
		return errRunFoldersPasswordRefused
	}
	appTicketNow = func() time.Time { return now }
	t.Cleanup(func() { runFolderTickets, ticketPasswordCheck, appTicketNow = oldStore, oldCheck, oldApp })
	return &now
}

// apiCall calls the service's API call name with args, as the app sends them.
func apiCall(t *testing.T, a *App, name string, args ...interface{}) (interface{}, error) {
	t.Helper()
	raw := make([]json.RawMessage, len(args))
	for i, v := range args {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		raw[i] = b
	}
	return apiCalls[name](a, raw)
}

// A ticket is good for one set and exactly the folders it was given for,
// for runFolderTicketLife; it is kept by its hash only.
func TestRunFolderTicketStore(t *testing.T) {
	now := stubTickets(t)
	s := runFolderTickets
	folders := []string{"/data/a", "/data/b"}
	ticket, err := s.issue("m", folders)
	if err != nil {
		t.Fatal(err)
	}
	if len(ticket) != 64 {
		t.Errorf("ticket of %d characters, want 32 random bytes in hex", len(ticket))
	}
	for k := range s.m {
		if k == ticket {
			t.Error("the ticket itself is kept")
		}
	}
	if err := s.check(ticket, "m", folders, false); err != nil {
		t.Fatalf("good ticket: %v", err)
	}
	for name, c := range map[string]struct {
		ticket, job string
		folders     []string
	}{
		"missing":       {"", "m", folders},
		"not a ticket":  {strings.Repeat("0", 64), "m", folders},
		"wrong job":     {ticket, "n", folders},
		"fewer folders": {ticket, "m", folders[:1]},
		"other order":   {ticket, "m", []string{folders[1], folders[0]}},
		"other folders": {ticket, "m", []string{"/data/a", "/data/c"}},
		"no folders":    {ticket, "m", nil},
	} {
		if err := s.check(c.ticket, c.job, c.folders, false); !errors.Is(err, errRunFolderTicket) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Ended after its life; a run started with it may still keep and forget
	// its roll back's folders, nothing else.
	other, _ := s.issue("m", folders)
	if err := s.startRun(other, "m", folders); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(runFolderTicketLife)
	if err := s.check(ticket, "m", folders, false); !errors.Is(err, errRunFolderTicket) {
		t.Errorf("expired: %v", err)
	}
	if err := s.check(ticket, "m", folders, true); !errors.Is(err, errRunFolderTicket) {
		t.Errorf("expired, never started: kept %v", err)
	}
	if err := s.check(other, "m", folders, false); !errors.Is(err, errRunFolderTicket) {
		t.Errorf("started, expired: looked with %v", err)
	}
	if err := s.check(other, "m", folders, true); err != nil {
		t.Errorf("started run, keeping its folders: %v", err)
	}
	if err := s.startRun(other, "m", folders); !errors.Is(err, errRunFolderTicket) {
		t.Errorf("started again after it ended: %v", err)
	}
	*now = now.Add(runFolderRecordLife)
	if err := s.check(other, "m", folders, true); !errors.Is(err, errRunFolderTicket) {
		t.Errorf("kept past its run's life: %v", err)
	}
	// Never more than maxRunFolderTickets.
	for i := 0; i < maxRunFolderTickets+5; i++ {
		if _, err := s.issue("m", folders); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.m) > maxRunFolderTickets {
		t.Errorf("%d tickets kept", len(s.m))
	}
}

// ticketRig is a machine set "m" with two folders that are not its own, and
// the service's store as a test may use it.
type ticketRig struct {
	a          *App
	run, other string
	manifest   string
}

func newTicketRig(t *testing.T) *ticketRig {
	t.Helper()
	deployTestDir(t)
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	stubRunFolderStore(t, base)
	r := &ticketRig{a: &App{config: &Config{}}, run: filepath.Join(base, "Chosen"), other: filepath.Join(base, "Other")}
	for _, d := range []string{r.run, r.other} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeTestJobs(t,
		ScheduledJob{ID: "m", Name: "PC", BackupType: "machine"},
		ScheduledJob{ID: "n", Name: "PC 2", BackupType: "machine"})
	safety := filepath.Join(rollbackSafetyRoot(r.run), "PC", "20261229-101500")
	if err := os.MkdirAll(safety, 0o700); err != nil {
		t.Fatal(err)
	}
	r.manifest = filepath.Join(safety, "rollback.json")
	m := &rollbackManifest{JobID: "m", SetName: "PC", Created: time.Date(2026, 12, 29, 10, 15, 0, 0, time.UTC), Status: "done", SafetyRoots: []string{safety}}
	if err := writeRollbackManifest(r.manifest, m); err != nil {
		t.Fatal(err)
	}
	return r
}

// record is the entry of the rig's roll back, of folder run.
func (r *ticketRig) record() runFolderRecord {
	return runFolderRecord{JobID: "m", Manifest: r.manifest, Stamp: "20261229-101500",
		Created: time.Date(2026, 12, 29, 10, 15, 0, 0, time.UTC), Folders: []string{r.run}}
}

// The service gives a ticket only for an administrator's password and the
// folders as it checks them, and asks for it on every call about them:
// a missing, expired, other set's or other folders' ticket is refused on
// each.
func TestRunFolderTicketCalls(t *testing.T) {
	now := stubTickets(t)
	r := newTicketRig(t)
	a := r.a
	folders := []string{r.run}

	// Issued: for the password, and the folders as checked.
	if _, err := apiCall(t, a, "RunFolderTicket", "mick", "incorrect", "m", folders); err == nil {
		t.Error("a ticket for an incorrect password")
	}
	if _, err := apiCall(t, a, "RunFolderTicket", "mick", "right", "m", []string{r.run + string(filepath.Separator) + "."}); err == nil {
		t.Error("a ticket for folders not as checked")
	}
	if _, err := apiCall(t, a, "RunFolderTicket", "mick", "right", "gone", folders); err == nil {
		t.Error("a ticket for a set that is not there")
	}
	got, err := apiCall(t, a, "RunFolderTicket", "mick", "right", "m", folders)
	if err != nil {
		t.Fatal(err)
	}
	ticket := got.(string)
	if len(runFolderTickets.m) != 1 {
		t.Fatalf("%d tickets, want 1", len(runFolderTickets.m))
	}
	otherSet, _ := runFolderTickets.issue("n", folders)
	otherFolders, _ := runFolderTickets.issue("m", []string{r.other})
	expired, _ := runFolderTickets.issue("m", folders)
	runFolderTickets.mu.Lock()
	e := runFolderTickets.m[ticketKey(expired)]
	e.expires = now.Add(-time.Second)
	runFolderTickets.m[ticketKey(expired)] = e
	runFolderTickets.mu.Unlock()
	bad := map[string]string{"missing": "", "expired": expired, "wrong job": otherSet, "wrong folders": otherFolders}

	// Scan, list snapshots, preview and the starts: CheckRunFolderTicket.
	for name, tk := range bad {
		for _, starting := range []bool{false, true} {
			if _, err := apiCall(t, a, "CheckRunFolderTicket", tk, "m", folders, starting); !errors.Is(err, errRunFolderTicket) {
				t.Errorf("check, %s ticket (starting %v): %v", name, starting, err)
			}
		}
	}
	if _, err := apiCall(t, a, "CheckRunFolderTicket", ticket, "m", folders, false); err != nil {
		t.Errorf("check, good ticket: %v", err)
	}
	if _, err := apiCall(t, a, "CheckRunFolderTicket", ticket, "m", []string{r.other}, false); !errors.Is(err, errRunFolderTicket) {
		t.Errorf("check, good ticket for other folders: %v", err)
	}

	// Record.
	for name, tk := range bad {
		if _, err := apiCall(t, a, "RecordRollbackRunFolders", r.record(), tk); !errors.Is(err, errRunFolderTicket) {
			t.Errorf("record, %s ticket: %v", name, err)
		}
	}
	if recs, _ := runFolderRecordsOf("m"); len(recs) != 0 {
		t.Fatalf("stored without a good ticket: %+v", recs)
	}
	if _, err := apiCall(t, a, "RecordRollbackRunFolders", r.record(), ticket); err != nil {
		t.Fatalf("record, good ticket: %v", err)
	}

	// The records list: refused, and with another folders' ticket nothing.
	for name, tk := range map[string]string{"missing": "", "expired": expired, "wrong job": otherSet} {
		if _, err := apiCall(t, a, "RollbackRunFolderRecords", "m", tk); !errors.Is(err, errRunFolderTicket) {
			t.Errorf("records, %s ticket: %v", name, err)
		}
	}
	if got, err := apiCall(t, a, "RollbackRunFolderRecords", "m", otherFolders); err != nil || len(got.([]runFolderRecord)) != 0 {
		t.Errorf("records, wrong folders ticket: %+v, %v", got, err)
	}
	if got, err := apiCall(t, a, "RollbackRunFolderRecords", "m", ticket); err != nil || len(got.([]runFolderRecord)) != 1 {
		t.Errorf("records, good ticket: %+v, %v", got, err)
	}

	// Forget.
	for name, tk := range bad {
		if _, err := apiCall(t, a, "ForgetRollbackRunFolders", "m", r.manifest, tk); !errors.Is(err, errRunFolderTicket) {
			t.Errorf("forget, %s ticket: %v", name, err)
		}
	}
	if recs, _ := runFolderRecordsOf("m"); len(recs) != 1 {
		t.Fatalf("forgotten without a good ticket: %+v", recs)
	}
	if _, err := apiCall(t, a, "ForgetRollbackRunFolders", "m", r.manifest, ticket); err != nil {
		t.Fatalf("forget, good ticket: %v", err)
	}
	if recs, _ := runFolderRecordsOf("m"); len(recs) != 0 {
		t.Errorf("not forgotten: %+v", recs)
	}

	// After its life: refused everywhere.
	*now = now.Add(runFolderTicketLife)
	if _, err := apiCall(t, a, "CheckRunFolderTicket", ticket, "m", folders, false); !errors.Is(err, errRunFolderTicket) {
		t.Errorf("check after its life: %v", err)
	}
	if _, err := apiCall(t, a, "RecordRollbackRunFolders", r.record(), ticket); !errors.Is(err, errRunFolderTicket) {
		t.Errorf("record after its life: %v", err)
	}
}

// An app that works through the service looks at and works on folders
// chosen for a run only with the ticket of step 1's password, which the
// service checks; the start of a guarded run gets a fresh one.
func TestDelegatedAppNeedsRunFolderTicket(t *testing.T) {
	now := stubTickets(t)
	r := newTicketRig(t)
	svc := r.a
	svc.isServiceProcess = true
	tokenPath := filepath.Join(t.TempDir(), "api-token")
	tok, err := api.EnsureToken(tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, tok, "test").Handler())
	t.Cleanup(hs.Close)
	app := &App{config: &Config{}, apiClient: api.NewClientAt(hs.URL, tokenPath)}
	app.serviceSettings.Store(true)
	app.svcConnected.Store(true)
	if !app.delegated() {
		t.Fatal("the app does not work through the service")
	}
	folders := []string{r.run}

	// Step 1: the check says the password is wanted.
	chk, err := app.CheckRunFolders("m", folders)
	if err != nil {
		t.Fatal(err)
	}
	if !chk.Unlock || chk.Unlocked {
		t.Fatalf("check before the password: %+v", chk)
	}
	// Without the ticket: nothing to look at, nothing to start, no records.
	if _, _, err := app.setJobForRun(appActor, "m", folders); !errors.Is(err, errRunFolderTicket) && (err == nil || !strings.Contains(err.Error(), "step 1")) {
		t.Errorf("looked without a ticket: %v", err)
	}
	if _, err := app.undeleteRunFor(appActor, "m", []UndeleteItem{{Path: "a"}}, "", true, RunFolders{Folders: folders}); err == nil || !strings.Contains(err.Error(), "step 1") {
		t.Errorf("undelete started without a ticket: %v", err)
	}
	if _, err := app.rollbackRunFor(appActor, "m", 1, rollbackReplace, false, 0, true, RunFolders{Folders: folders}); err == nil || !strings.Contains(err.Error(), "step 1") {
		t.Errorf("roll back started without a ticket: %v", err)
	}
	if recs := app.runFolderRecords("m"); recs != nil {
		t.Errorf("records without a ticket: %+v", recs)
	}

	// The password in step 1.
	if err := app.UnlockRunFolders("m", folders, ""); !errors.Is(err, errRunFoldersPasswordNeeded) {
		t.Errorf("unlock without the password: %v", err)
	}
	if err := app.UnlockRunFolders("m", folders, "incorrect"); err == nil {
		t.Error("unlocked with an incorrect password")
	}
	if err := app.UnlockRunFolders("m", folders, "right"); err != nil {
		t.Fatal(err)
	}
	if chk, err := app.CheckRunFolders("m", folders); err != nil || !chk.Unlocked {
		t.Errorf("check after the password: %+v, %v", chk, err)
	}
	if _, _, err := app.setJobForRun(appActor, "m", folders); err != nil {
		t.Errorf("look with the ticket: %v", err)
	}
	// Other folders, or another set: not with this ticket.
	if _, _, err := app.setJobForRun(appActor, "m", []string{r.other}); err == nil {
		t.Error("looked at other folders with the ticket")
	}
	if _, _, err := app.setJobForRun(appActor, "n", folders); err == nil {
		t.Error("looked at another set's run with the ticket")
	}
	// The app's own copy of the ticket swapped for other folders: the
	// service refuses it.
	t1, _ := app.runTicketFor("m")
	app.keepRunTicket("m", []string{r.other}, t1.ticket)
	if _, _, err := app.setJobForRun(appActor, "m", []string{r.other}); err == nil {
		t.Error("the service took the ticket for other folders")
	}
	app.keepRunTicket("m", folders, t1.ticket)
	// Ended at the service (the app's clock aside): refused.
	app.runTickets.Store("m", appRunTicket{ticket: t1.ticket, folders: folders, expires: now.Add(time.Hour)})
	*now = now.Add(runFolderTicketLife)
	if _, _, err := app.setJobForRun(appActor, "m", folders); err == nil {
		t.Error("looked with a ticket the service ended")
	}
}
