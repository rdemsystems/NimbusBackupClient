//go:build service

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/salvanza/salvanza_client/gui/webui"
)

// webRunRig is the web rig with a machine set "pc" too, whose runs on
// folders chosen for them are recorded instead of started.
type webRunRig struct {
	*webRig
	folder string // an ordinary folder
	sys    string // a system folder
	root   string // the root of a drive
	runs   []RunFolders
}

func newWebRunRig(t *testing.T) *webRunRig {
	t.Helper()
	r := &webRunRig{webRig: newWebRig(t)}
	base, err := filepath.EvalSymlinks(r.dir)
	if err != nil {
		t.Fatal(err)
	}
	r.folder = filepath.Join(base, "Chosen")
	r.sys = filepath.Join(base, "System")
	for _, d := range []string{r.folder, r.sys} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r.root = filepath.VolumeName(base) + string(filepath.Separator)
	places := systemPlaces{system: []string{r.sys}, volumeRoot: func(d string) string { return filepath.VolumeName(d) + string(filepath.Separator) }}
	stubRunFolders(t, base, places, true)
	writeTestJobs(t, r.job, ScheduledJob{ID: "pc", Name: "PC", BackupID: "pc", BackupType: "machine", ImageFolders: []string{filepath.Join(base, "Own")}, ScheduleMode: "manual"})
	oldU, oldR := webStartUndeleteIn, webStartRollbackIn
	webStartUndeleteIn = func(_ *App, who actor, jobID string, _ []UndeleteItem, dest string, _ bool, run RunFolders) (string, error) {
		r.lastWho = who
		r.runs = append(r.runs, run)
		return r.startRun("undelete-in " + jobID + " " + dest)
	}
	webStartRollbackIn = func(_ *App, who actor, jobID string, _ int64, policy string, _ bool, _ int, _ bool, run RunFolders) (string, error) {
		r.lastWho = who
		r.runs = append(r.runs, run)
		return r.startRun("rollback-in " + jobID + " " + policy)
	}
	t.Cleanup(func() { webStartUndeleteIn, webStartRollbackIn = oldU, oldR })
	return r
}

// Only these folders from the page: an administrator's only, the password
// always, the stronger words for a system folder or a root, a root to roll
// back typed again first; never a password sent with the call.
func TestWebRunFolderCalls(t *testing.T) {
	r := newWebRunRig(t)
	items := []UndeleteItem{{Archive: "drive-sata0.img.fidx", Path: "a.txt", SnapshotUnix: 1766181600}}
	undelete := func(c *webui.Caller, run RunFolders) error {
		_, err := webUndeleteInCall(r.a, c, args(t, "pc", items, "", true, run))
		return err
	}
	rollback := func(c *webui.Caller, run RunFolders) error {
		_, err := webRollbackInCall(r.a, c, args(t, "pc", int64(1766181600), "replace", false, 0, true, run))
		return err
	}

	// An ordinary folder: the password, as for every undelete and roll back.
	plain := RunFolders{Folders: []string{r.folder}, Password: "sent-with-the-call"}
	if err := undelete(r.none, plain); !isConfirm(err, webWhyUndelete) {
		t.Fatalf("undelete without the password: %v", err)
	}
	if err := undelete(r.wrong, plain); !isConfirm(err, webWhyUndelete) {
		t.Fatalf("undelete with an incorrect password: %v", err)
	}
	if len(r.started) != 0 {
		t.Fatalf("started without the password: %v", r.started)
	}
	if err := undelete(r.right, plain); err != nil {
		t.Fatal(err)
	}
	if len(r.runs) != 1 || r.runs[0].Password != "" || r.runs[0].Folders[0] != r.folder || !r.lastWho.Reconfirmed || !r.lastWho.Admin {
		t.Fatalf("started with %+v as %+v", r.runs, r.lastWho)
	}
	l := r.logged(webui.EventUndelete)
	if len(l) != 1 || !strings.Contains(l[0], "only in") || !strings.Contains(l[0], `folders="`) {
		t.Fatalf("undelete log %q", l)
	}
	if err := rollback(r.none, plain); !isConfirm(err, webWhyRollback) {
		t.Fatalf("roll back without the password: %v", err)
	}

	// A system folder: an undelete as ever, a roll back with the stronger words.
	sys := RunFolders{Folders: []string{r.sys}}
	if err := undelete(r.none, sys); !isConfirm(err, webWhyUndelete) {
		t.Errorf("undelete in a system folder: %v", err)
	}
	if err := rollback(r.none, sys); !isConfirm(err, webWhyRollbackSystem) {
		t.Errorf("roll back of a system folder: %v", err)
	}

	// A root: an undelete with the stronger words; a roll back only typed
	// again, refused before the password is asked.
	root := RunFolders{Folders: []string{r.root}}
	if err := undelete(r.none, root); !isConfirm(err, webWhyUndeleteRoot) {
		t.Errorf("undelete in a root: %v", err)
	}
	c := r.checks
	if err := rollback(r.right, root); err == nil || !strings.Contains(err.Error(), "type the folder again") || r.checks != c {
		t.Errorf("roll back of a root not typed: %v (checks %d)", err, r.checks-c)
	}
	root.Confirm = []string{r.folder}
	if err := rollback(r.right, root); err == nil || !strings.Contains(err.Error(), "type the folder again") || r.checks != c {
		t.Errorf("roll back of a root typed incorrectly: %v", err)
	}
	root.Confirm = []string{r.root}
	if err := rollback(r.none, root); !isConfirm(err, webWhyRollbackSystem) {
		t.Errorf("roll back of a root typed, no password: %v", err)
	}
	n := len(r.started)
	if err := rollback(r.right, root); err != nil || len(r.started) != n+1 {
		t.Errorf("roll back of a root typed, with the password: %v", err)
	}

	// Refused before the password: no folders, a folder set, a folder that
	// is not a full path.
	c = r.checks
	for name, bad := range map[string][]any{
		"no folders": {"pc", items, "", true, RunFolders{}},
		"folder set": {"docs", items, "", true, RunFolders{Folders: []string{r.folder}}},
		"relative":   {"pc", items, "", true, RunFolders{Folders: []string{"Chosen"}}},
	} {
		if _, err := webUndeleteInCall(r.a, r.right, args(t, bad...)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if r.checks != c {
		t.Errorf("refused calls asked for the password %d times", r.checks-c)
	}

	// Not an administrator: refused, the looking as well as the starts.
	user := webui.NewCaller("alice", "10.0.0.8", func() (string, error) { r.checks++; return "fake-typed", nil }, webui.NewAccessLog(func(string) {}))
	user.Admin = false
	c, n = r.checks, len(r.started)
	if err := undelete(user, plain); !errors.Is(err, errWebNeedsAdmin) {
		t.Errorf("undelete by a user: %v", err)
	}
	if err := rollback(user, plain); !errors.Is(err, errWebNeedsAdmin) {
		t.Errorf("roll back by a user: %v", err)
	}
	if _, err := r.a.checkRunFoldersFor(webActorOf(user), "pc", []string{r.folder}); !errors.Is(err, errRunFoldersNeedAdmin) || !strings.Contains(err.Error(), "needs an administrator") {
		t.Errorf("check by a user: %v", err)
	}
	if _, err := r.a.scanUndeleteRunFor(webActorOf(user), "pc", 0, []string{r.folder}); !errors.Is(err, errRunFoldersNeedAdmin) {
		t.Errorf("scan by a user: %v", err)
	}
	if _, err := r.a.previewRollbackRunFor(webActorOf(user), "pc", 1766181600, []string{r.folder}); !errors.Is(err, errRunFoldersNeedAdmin) {
		t.Errorf("preview by a user: %v", err)
	}
	if r.checks != c || len(r.started) != n {
		t.Errorf("a user's calls asked for the password or started: %d, %v", r.checks-c, r.started[n:])
	}
	for _, name := range []string{"CheckRunFolders", "ScanUndeleteIn", "ListSetSnapshotsIn", "PreviewRollbackIn", "StartUndeleteIn", "StartRollbackIn"} {
		if webReadCalls[name] {
			t.Errorf("%s is a read call: a user could choose folders", name)
		}
	}
}

// The check from the page says what each folder is and that the page asks
// for its own password.
func TestWebCheckRunFolders(t *testing.T) {
	r := newWebRunRig(t)
	chk, err := r.a.checkRunFoldersFor(webActor("mick"), "pc", []string{r.folder, r.sys, r.root})
	if err != nil {
		t.Fatal(err)
	}
	if chk.Password != "page" || chk.Account != "" || len(chk.Folders) != 3 ||
		chk.Folders[0].Class != folderOrdinary || chk.Folders[1].Class != folderSystem || chk.Folders[2].Class != folderDriveRoot {
		t.Fatalf("check %+v", chk)
	}
}
