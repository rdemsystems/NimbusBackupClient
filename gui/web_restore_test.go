//go:build service

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/salvanza/salvanza_client/gui/webui"
	"pbscommon"
)

// webRig is a service App with one folder Backup Set (its folder in a
// temporary folder), callers for the access log, and the starts of the
// restore calls replaced by recorders, so nothing reaches a PBS server.
type webRig struct {
	a        *App
	job      ScheduledJob
	dir      string // a temporary folder for destinations
	lines    []string
	checks   int
	started  []string
	right    *webui.Caller // confirms with the right password
	wrong    *webui.Caller // the password is refused
	none     *webui.Caller // sent no password
	lastWho  actor
	safety   string
	undoMsg  string
	failNext error
}

func newWebRig(t *testing.T) *webRig {
	t.Helper()
	deployTestDir(t)
	schedulerOn(t, false)
	r := &webRig{a: &App{config: &Config{}}, dir: t.TempDir(), undoMsg: "Undo roll back of Docs: 1 files put back"}
	data := filepath.Join(r.dir, "data")
	if err := os.Mkdir(data, 0o755); err != nil {
		t.Fatal(err)
	}
	r.job = ScheduledJob{ID: "docs", Name: "Docs", BackupID: "webrestore-docs", BackupType: "directory", BackupDirs: []string{data}, ScheduleMode: "manual"}
	if err := r.a.SaveScheduledJob(r.job); err != nil {
		t.Fatal(err)
	}
	r.safety = filepath.Join(r.dir, "vol", pbscommon.RollbackSafetyFolder)
	oldRoot := rollbackSafetyRoot
	rollbackSafetyRoot = func(string) string { return r.safety }
	log := webui.NewAccessLog(func(l string) { r.lines = append(r.lines, l) })
	r.right = webui.NewCaller("mick", "10.0.0.7", func() (string, error) { r.checks++; return "fake-typed", nil }, log)
	r.wrong = webui.NewCaller("mick", "10.0.0.7", func() (string, error) {
		r.checks++
		return "", &webui.ConfirmError{Message: "The password is incorrect."}
	}, log)
	r.none = webui.NewCaller("mick", "10.0.0.7", nil, log)
	saved := []any{webStartRestore, webStartUndelete, webStartRollback, webUndoRollback, webDeleteKept, webCancelRestore, webOriginalPath}
	webStartRestore = func(_ *App, who actor, req RestoreRequest) (string, error) {
		r.lastWho = who
		return r.startRun("restore " + req.Mode + " " + req.DestPath)
	}
	webStartUndelete = func(_ *App, who actor, jobID string, items []UndeleteItem, dest string, _ bool) (string, error) {
		r.lastWho = who
		return r.startRun("undelete " + jobID + " " + dest)
	}
	webStartRollback = func(_ *App, who actor, jobID string, _ int64, policy string, _ bool, _ int, _ bool) (string, error) {
		r.lastWho = who
		return r.startRun("rollback " + jobID + " " + policy)
	}
	webUndoRollback = func(_ *App, who actor, path string) (string, error) {
		r.lastWho = who
		return r.undoMsg, r.start("undo " + path)
	}
	webDeleteKept = func(_ *App, who actor, path string) error {
		r.lastWho = who
		return r.start("delete " + path)
	}
	webCancelRestore = func(_ *App, run string) error { return r.start("stop " + run) }
	// A full path on this system (on Windows "/srv/demo" is not one).
	demo := filepath.Join(r.dir, "demo")
	webOriginalPath = func(*App, string, string, int64) string { return demo }
	t.Cleanup(func() {
		rollbackSafetyRoot = oldRoot
		webStartRestore = saved[0].(func(*App, actor, RestoreRequest) (string, error))
		webStartUndelete = saved[1].(func(*App, actor, string, []UndeleteItem, string, bool) (string, error))
		webStartRollback = saved[2].(func(*App, actor, string, int64, string, bool, int, bool) (string, error))
		webUndoRollback = saved[3].(func(*App, actor, string) (string, error))
		webDeleteKept = saved[4].(func(*App, actor, string) error)
		webCancelRestore = saved[5].(func(*App, string) error)
		webOriginalPath = saved[6].(func(*App, string, string, int64) string)
	})
	return r
}

// startRun is start for a call that starts a run: its id is "run-" and
// the number of runs started.
func (r *webRig) startRun(what string) (string, error) {
	if err := r.start(what); err != nil {
		return "", err
	}
	return fmt.Sprintf("run-%d", len(r.started)), nil
}

func (r *webRig) start(what string) error {
	if err := r.failNext; err != nil {
		r.failNext = nil
		return err
	}
	r.started = append(r.started, what)
	return nil
}

// args makes a call's JSON arguments.
func args(t *testing.T, vals ...any) []json.RawMessage {
	t.Helper()
	out := make([]json.RawMessage, len(vals))
	for i, v := range vals {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		out[i] = b
	}
	return out
}

// logged is the access log lines of event.
func (r *webRig) logged(event string) []string {
	var out []string
	for _, l := range r.lines {
		if strings.Contains(l, " event="+event+" ") {
			out = append(out, l)
		}
	}
	return out
}

// isConfirm reports whether err asks for the password with why.
func isConfirm(err error, why string) bool {
	var ce *webui.ConfirmError
	return errors.As(err, &ce) && ce.Why == why
}

// A restore from the page: to another folder that replaces nothing it
// starts at once; in place, or with overwrite, only with the password typed
// again. Each start is logged with who, from where, which backup and
// snapshot, what and where to; a refused one starts and logs nothing.
func TestWebRestoreCall(t *testing.T) {
	r := newWebRig(t)
	dest := filepath.Join(r.dir, "Restored")
	req := RestoreRequest{PBSID: "", BackupID: "webrestore-docs", SnapshotID: "2026-12-19T22:00:00Z", DestPath: dest,
		Mode: "alternate_abs", IncludePaths: []string{"data/a.txt", "data/sub"}}

	// To another folder, replacing nothing: still the password (the service
	// writes with its own rights), with why.
	if _, err := webRestoreCall(r.a, r.none, args(t, req)); !isConfirm(err, webWhyRestore) {
		t.Fatalf("to another folder without the password: %v", err)
	}
	if _, err := webRestoreCall(r.a, r.wrong, args(t, req)); !isConfirm(err, webWhyRestore) {
		t.Fatalf("to another folder with a wrong password: %v", err)
	}
	if len(r.started) != 0 || len(r.logged(webui.EventRestore)) != 0 {
		t.Fatalf("started without the password: %v", r.started)
	}
	if run, err := webRestoreCall(r.a, r.right, args(t, req)); err != nil || run != "run-1" {
		t.Fatalf("to another folder: run %q, %v", run, err)
	}
	if len(r.started) != 1 || r.lastWho != webActor("mick") {
		t.Fatalf("started %v as %+v, checks %d", r.started, r.lastWho, r.checks)
	}
	l := r.logged(webui.EventRestore)
	if len(l) != 1 {
		t.Fatalf("log %q", r.lines)
	}
	for _, want := range []string{`account="mick"`, `ip="10.0.0.7"`, `backup="webrestore-docs"`, `snapshot="2026-12-19T22:00:00Z"`,
		`from="data/a.txt, data/sub"`, `to="` + strings.ReplaceAll(dest, `\`, `\\`) + `"`, `overwrite="nothing"`, `mode="alternate_abs"`, `server="the default server"`,
		`run="run-1"`} {
		if !strings.Contains(l[0], want) {
			t.Errorf("restore line lacks %s: %s", want, l[0])
		}
	}

	// Overwrite chosen: the password, with why.
	over := req
	over.Choices.Overwrite.Files = true
	if _, err := webRestoreCall(r.a, r.none, args(t, over)); !isConfirm(err, webWhyOverwrite) {
		t.Fatalf("overwrite without the password: %v", err)
	}
	if _, err := webRestoreCall(r.a, r.wrong, args(t, over)); !isConfirm(err, webWhyOverwrite) {
		t.Fatalf("overwrite with a wrong password: %v", err)
	}
	if len(r.started) != 1 || len(r.logged(webui.EventRestore)) != 1 {
		t.Fatalf("started without the password: %v", r.started)
	}
	if _, err := webRestoreCall(r.a, r.right, args(t, over)); err != nil {
		t.Fatal(err)
	}
	if l := r.logged(webui.EventRestore); len(l) != 2 || !strings.Contains(l[1], `overwrite="files"`) {
		t.Fatalf("overwrite log %q", l)
	}

	// In place: the password, and the log names the original place.
	inPlace := req
	inPlace.Mode, inPlace.DestPath = "original", ""
	if _, err := webRestoreCall(r.a, r.none, args(t, inPlace)); !isConfirm(err, webWhyInPlace) {
		t.Fatalf("in place without the password: %v", err)
	}
	if _, err := webRestoreCall(r.a, r.right, args(t, inPlace)); err != nil {
		t.Fatal(err)
	}
	if l := r.logged(webui.EventRestore); len(l) != 3 || !strings.Contains(l[2], `to="the original place: `) || !strings.Contains(l[2], `demo"`) || !strings.Contains(l[2], `mode="original"`) {
		t.Fatalf("in place log %q", l)
	}

	// Refused before the password is asked: a destination that is not a
	// plain full path, an unknown mode, no snapshot, the wrong arguments.
	n, c := len(r.started), r.checks
	for name, bad := range map[string]RestoreRequest{
		"relative":    {BackupID: "b", SnapshotID: "2026-12-19T22:00:00Z", DestPath: "Restored", Mode: "alternate_abs"},
		"dotdot":      {BackupID: "b", SnapshotID: "2026-12-19T22:00:00Z", DestPath: r.dir + string(filepath.Separator) + ".." + string(filepath.Separator) + "y", Mode: "alternate_flat"},
		"empty":       {BackupID: "b", SnapshotID: "2026-12-19T22:00:00Z", Mode: ""},
		"mode":        {BackupID: "b", SnapshotID: "2026-12-19T22:00:00Z", DestPath: dest, Mode: "sideways"},
		"no snapshot": {BackupID: "b", DestPath: dest, Mode: "alternate_abs"},
	} {
		bad.Choices.Overwrite.Files = true
		if _, err := webRestoreCall(r.a, r.right, args(t, bad)); err == nil || isConfirm(err, webWhyOverwrite) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := webRestoreCall(r.a, r.right, args(t, req, "extra")); err == nil {
		t.Error("two arguments accepted")
	}
	if len(r.started) != n || r.checks != c {
		t.Errorf("refused calls started %v or checked passwords (%d)", r.started[n:], r.checks-c)
	}

	// A start that fails is not logged.
	r.failNext = errors.New("no such snapshot")
	if _, err := webRestoreCall(r.a, r.right, args(t, req)); err == nil || len(r.logged(webui.EventRestore)) != 3 {
		t.Errorf("failed start: %v, %d lines", err, len(r.logged(webui.EventRestore)))
	}
}

// Undelete from the page: always the password (also to where the files
// were: a file deleted on purpose could be put back); logged with the set,
// the snapshots, the files and where to.
func TestWebUndeleteCall(t *testing.T) {
	r := newWebRig(t)
	items := []UndeleteItem{
		{Archive: "data.pxar.didx", Path: "a.txt", SnapshotUnix: 1766181600},
		{Archive: "data.pxar.didx", Path: "sub/b.txt", SnapshotUnix: 1766095200},
	}
	if _, err := webUndeleteCall(r.a, r.none, args(t, "docs", items, "", true)); !isConfirm(err, webWhyUndelete) {
		t.Fatalf("undelete to where they were without the password: %v", err)
	}
	if _, err := webUndeleteCall(r.a, r.wrong, args(t, "docs", items, "", true)); !isConfirm(err, webWhyUndelete) {
		t.Fatalf("undelete to where they were with a wrong password: %v", err)
	}
	if len(r.started) != 0 || len(r.logged(webui.EventUndelete)) != 0 {
		t.Fatalf("undeleted without the password: %v", r.started)
	}
	if _, err := webUndeleteCall(r.a, r.right, args(t, "docs", items, "", true)); err != nil {
		t.Fatal(err)
	}
	if len(r.started) != 1 || r.started[0] != "undelete docs " || r.lastWho != webActor("mick") {
		t.Fatalf("started %v as %+v", r.started, r.lastWho)
	}
	l := r.logged(webui.EventUndelete)
	if len(l) != 1 {
		t.Fatalf("log %q", r.lines)
	}
	for _, want := range []string{`Backup Set Docs (docs)`, `backup="webrestore-docs"`, `snapshot="2025-12-18T22:00:00Z, 2025-12-19T22:00:00Z"`,
		`from="data: a.txt, data: sub/b.txt"`, `to="where they were: `} {
		if !strings.Contains(l[0], want) {
			t.Errorf("undelete line lacks %s: %s", want, l[0])
		}
	}
	dest := filepath.Join(r.dir, "Recovered")
	if _, err := webUndeleteCall(r.a, r.none, args(t, "docs", items, dest, false)); !isConfirm(err, webWhyUndelete) || len(r.started) != 1 {
		t.Fatalf("undelete to a folder without the password: %v, started %v", err, r.started)
	}
	if _, err := webUndeleteCall(r.a, r.right, args(t, "docs", items, dest, false)); err != nil {
		t.Fatal(err)
	}
	if l := r.logged(webui.EventUndelete); len(l) != 2 || !strings.Contains(l[1], `to="`+strings.ReplaceAll(dest, `\`, `\\`)+`"`) {
		t.Fatalf("undelete to a folder: %q", l)
	}
	c := r.checks
	for _, bad := range [][]json.RawMessage{
		args(t, "docs", items, "Recovered", false),
		args(t, "nope", items, "", false),
		args(t, "docs", items, ""),
	} {
		// With a wrong password: a call that got as far as asking says so.
		if _, err := webUndeleteCall(r.a, r.wrong, bad); err == nil || isConfirm(err, webWhyUndelete) {
			t.Errorf("accepted %s: %v", bad, err)
		}
	}
	// Refused before the password is asked.
	if len(r.started) != 2 || r.checks != c {
		t.Errorf("started %v, checks %d (want %d)", r.started, r.checks, c)
	}
}

// A roll back from the page needs the password typed again; an unknown set
// or policy is refused before it is asked.
func TestWebRollbackCall(t *testing.T) {
	r := newWebRig(t)
	call := func(c *webui.Caller, job, policy string) error {
		_, err := webRollbackCall(r.a, c, args(t, job, int64(1766181600), policy, true, 0, true))
		return err
	}
	if err := call(r.none, "docs", "replace"); !isConfirm(err, webWhyRollback) {
		t.Fatalf("no password: %v", err)
	}
	if err := call(r.wrong, "docs", "replace"); !isConfirm(err, webWhyRollback) {
		t.Fatalf("wrong password: %v", err)
	}
	if len(r.started) != 0 || len(r.logged(webui.EventRollback)) != 0 {
		t.Fatal("rolled back without the password")
	}
	c := r.checks
	if err := call(r.right, "docs", "sideways"); err == nil || r.checks != c {
		t.Errorf("unknown policy: %v", err)
	}
	if err := call(r.right, "nope", "replace"); err == nil || r.checks != c {
		t.Errorf("unknown set: %v", err)
	}
	if err := call(r.right, "docs", "exact"); err != nil {
		t.Fatal(err)
	}
	l := r.logged(webui.EventRollback)
	if len(r.started) != 1 || len(l) != 1 || r.lastWho != webActor("mick") {
		t.Fatalf("started %v, log %q", r.started, r.lines)
	}
	for _, want := range []string{`Backup Set Docs (docs)`, `snapshot="2025-12-19T22:00:00Z"`, `policy="exact"`, `backup_first="true"`, `account="mick"`} {
		if !strings.Contains(l[0], want) {
			t.Errorf("roll back line lacks %s: %s", want, l[0])
		}
	}
}

// writeRecord makes a roll back record of the rig's set where its roll
// backs are kept, and returns its path.
func (r *webRig) writeRecord(t *testing.T, stamp string) string {
	t.Helper()
	root := filepath.Join(r.safety, safetyName(r.job.Name), stamp)
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(root, "rollback.json")
	m := &rollbackManifest{JobID: r.job.ID, SetName: r.job.Name, SnapshotID: "2026-12-19T22:00:00Z", Policy: "replace",
		Created: time.Now(), Status: "done", SafetyRoots: []string{root},
		Restored: []string{filepath.Join(r.job.BackupDirs[0], "a.txt")}}
	if err := writeRollbackManifest(p, m); err != nil {
		t.Fatal(err)
	}
	return p
}

// Undo of a roll back and deleting what it kept, from the page: only a
// record the set's list of roll backs has, and only with the password typed
// again; logged with the set, the snapshot and the record.
func TestWebUndoAndDeleteKept(t *testing.T) {
	r := newWebRig(t)
	rec := r.writeRecord(t, "20261219-230000")

	res, err := webUndoCall(r.a, r.none, args(t, rec))
	if !isConfirm(err, webWhyUndo) || res != "" {
		t.Fatalf("undo without the password: %q %v", res, err)
	}
	if err := webDeleteKeptCall(r.a, r.wrong, args(t, rec)); !isConfirm(err, webWhyDeleteKept) {
		t.Fatalf("delete with a wrong password: %v", err)
	}
	if len(r.started) != 0 {
		t.Fatalf("done without the password: %v", r.started)
	}
	if res, err := webUndoCall(r.a, r.right, args(t, rec)); err != nil || res != r.undoMsg {
		t.Fatalf("undo: %q %v", res, err)
	}
	l := r.logged(webui.EventRollbackUndo)
	if len(l) != 1 || !strings.Contains(l[0], `snapshot="2026-12-19T22:00:00Z"`) || !strings.Contains(l[0], `result="Undo roll back of Docs`) || !strings.Contains(l[0], "Backup Set Docs (docs)") {
		t.Fatalf("undo log %q", r.lines)
	}
	if err := webDeleteKeptCall(r.a, r.right, args(t, rec)); err != nil {
		t.Fatal(err)
	}
	if l := r.logged(webui.EventRollbackDeleted); len(l) != 1 || !strings.Contains(l[0], `deleted="`) {
		t.Fatalf("delete log %q", r.lines)
	}
	if len(r.started) != 2 || r.lastWho != webActor("mick") {
		t.Fatalf("started %v as %+v", r.started, r.lastWho)
	}

	// Not a record of a roll back, or one of another set, or not where the
	// set's roll backs are: refused before the password is asked.
	c := r.checks
	other := filepath.Join(r.dir, "elsewhere", pbscommon.RollbackSafetyFolder, "Docs", "x", "rollback.json")
	if err := os.MkdirAll(filepath.Dir(other), 0o700); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(rec)
	if err := os.WriteFile(other, data, 0o600); err != nil {
		t.Fatal(err)
	}
	notes := filepath.Join(r.job.BackupDirs[0], "notes.txt")
	sep := string(filepath.Separator)
	dotdot := filepath.Dir(rec) + sep + ".." + sep + filepath.Base(filepath.Dir(rec)) + sep + "rollback.json"
	for _, bad := range []string{other, notes, "rollback.json", dotdot} {
		if _, err := webUndoCall(r.a, r.right, args(t, bad)); err == nil {
			t.Errorf("undo of %s accepted", bad)
		}
		if err := webDeleteKeptCall(r.a, r.right, args(t, bad)); err == nil {
			t.Errorf("delete of %s accepted", bad)
		}
	}
	if r.checks != c || len(r.started) != 2 {
		t.Errorf("refused records asked for the password (%d) or started %v", r.checks-c, r.started[2:])
	}
}

// New folder and Stop from the page are logged; the folder browser lists
// only full paths.
func TestWebFolderAndStopCalls(t *testing.T) {
	r := newWebRig(t)
	e, err := webCreateFolderCall(r.a, r.none, args(t, r.dir, "From the web"))
	if err != nil || e.Path != filepath.Join(r.dir, "From the web") {
		t.Fatalf("new folder %+v %v", e, err)
	}
	if l := r.logged(webui.EventFolderCreated); len(l) != 1 || !strings.Contains(l[0], "From the web") || !strings.Contains(l[0], `account="mick"`) {
		t.Fatalf("log %q", r.lines)
	}
	if _, err := webCreateFolderCall(r.a, r.none, args(t, r.dir, "../escape")); err == nil {
		t.Error("a name with a path accepted")
	}
	if _, err := webCreateFolderCall(r.a, r.none, args(t, "relative", "x")); err == nil {
		t.Error("a relative folder accepted")
	}
	if len(r.logged(webui.EventFolderCreated)) != 1 {
		t.Error("a refused folder was logged")
	}

	w := &webService{app: r.a, runs: nil}
	d, err := w.dispatcher()
	if err != nil {
		t.Fatal(err)
	}
	// Stop without a run would reach whichever run is going (perhaps another
	// person's): refused. Stop of one run (its card's) stops that one.
	if _, err := d.CallAs(r.none, "CancelRestore", args(t)); !errors.Is(err, errWebStopNeedsRun) || len(r.started) != 0 {
		t.Fatalf("stop: %v %v", err, r.started)
	}
	if _, err := d.CallAs(r.none, "CancelRestoreRun", args(t, "")); !errors.Is(err, errWebStopNeedsRun) || len(r.started) != 0 {
		t.Fatalf("stop of an empty run: %v %v", err, r.started)
	}
	if _, err := d.CallAs(r.none, "CancelRestoreRun", args(t, "abc-7")); err != nil || len(r.started) != 1 || r.started[0] != "stop abc-7" {
		t.Fatalf("stop of a run: %v %v", err, r.started)
	}
	if _, err := d.CallAs(r.none, "CancelRestoreRun", args(t)); err == nil || len(r.started) != 1 {
		t.Fatalf("stop of a run without its id: %v %v", err, r.started)
	}
	if l := r.logged(webui.EventRestoreStop); len(l) != 1 || !strings.Contains(l[0], `run="abc-7"`) {
		t.Fatalf("stop log %q", r.lines)
	}
	if _, err := d.CallAs(r.none, "ListDirectory", args(t, "relative")); err == nil {
		t.Error("a relative folder listed")
	}
	if res, err := d.CallAs(r.none, "ListDirectory", args(t, r.dir)); err != nil || len(res.([]DirEntry)) == 0 {
		t.Errorf("listing: %v %v", res, err)
	}
	// Through the dispatcher a restore to another folder asks and starts as above.
	req := RestoreRequest{BackupID: "b", SnapshotID: "2026-12-19T22:00:00Z", DestPath: filepath.Join(r.dir, "R"), Mode: "alternate_abs"}
	if _, err := d.CallAs(r.none, "RestoreSnapshotWith", args(t, req)); !isConfirm(err, webWhyRestore) {
		t.Fatalf("to another folder without the password: %v", err)
	}
	if res, err := d.CallAs(r.right, "RestoreSnapshotWith", args(t, req)); err != nil || res != "run-2" {
		t.Fatalf("restore: %v, %v", res, err)
	}
	req.Mode = "original"
	// Nobody signed in is no administrator: refused before the password.
	if _, err := d.CallAs(nil, "RestoreSnapshotWith", args(t, req)); !errors.Is(err, errWebNeedsAdmin) {
		t.Errorf("in place with nobody: %v", err)
	}
	if _, err := d.CallAs(r.none, "RestoreSnapshotWith", args(t, req)); !isConfirm(err, webWhyInPlace) {
		t.Errorf("in place without the password: %v", err)
	}
}

// The restore calls are on the web page's list, the older RestoreSnapshot
// and the app's own folder dialog are not.
func TestWebRestoreCallNames(t *testing.T) {
	a := &App{config: &Config{}}
	d, err := (&webService{app: a}).dispatcher()
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"RestoreSnapshotWith", "CancelRestore", "CancelRestoreRun", "StartUndelete", "StartRollback", "UndoRollback",
		"DeleteRollbackCopies", "ListFolderPlaces", "CreateFolder", "ListSnapshots", "OpenSnapshotTree", "ListSnapshotChildren",
		"SnapshotSelectionBytes", "GetSnapshotMeta", "CheckRestoreACLs", "SelectSnapshotByPatterns", "SearchFiles", "CancelSearch"} {
		if !d.Allowed(n) {
			t.Errorf("%s is missing from the web page's list", n)
		}
	}
	// SetRestoreOwnerMap: one value for the whole service; the page sends
	// the owner fields inside its RestoreRequest.
	for _, n := range []string{"RestoreSnapshot", "OpenRestoreDestDialog", "ListSnapshotContents", "SetRestoreOwnerMap"} {
		if d.Allowed(n) {
			t.Errorf("%s is on the web page's list", n)
		}
	}
}
