//go:build service

package main

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/salvanza/salvanza_client/gui/webui"
)

// Every web call that changes files on this computer (or a share login, a
// backup server, a key file) is refused to an account that is not an
// administrator, with the formal message, before the password is asked
// again and before anything starts or is logged. The calls that only look
// still work for it.
func TestWebWritesNeedAdmin(t *testing.T) {
	r := newWebRig(t)
	user := webui.NewCaller("alice", "10.0.0.8", func() (string, error) { r.checks++; return "fake-typed", nil }, webui.NewAccessLog(func(l string) { r.lines = append(r.lines, l) }))
	user.Admin = false
	dest := filepath.Join(r.dir, "Restored")
	req := RestoreRequest{BackupID: "webrestore-docs", SnapshotID: "2026-12-19T22:00:00Z", DestPath: dest, Mode: "alternate_abs"}
	inPlace := RestoreRequest{BackupID: "webrestore-docs", SnapshotID: "2026-12-19T22:00:00Z", Mode: "original"}
	record := filepath.Join(r.safety, "docs", "20261219-220000", "rollback.json")
	calls := map[string]func() error{
		"restore":          func() error { _, err := webRestoreCall(r.a, user, args(t, req)); return err },
		"restore in place": func() error { _, err := webRestoreCall(r.a, user, args(t, inPlace)); return err },
		"undelete": func() error {
			_, err := webUndeleteCall(r.a, user, args(t, r.job.ID, []UndeleteItem{{Archive: "a.pxar.didx", Path: "a.txt", SnapshotUnix: 1}}, "", false))
			return err
		},
		"roll back": func() error {
			_, err := webRollbackCall(r.a, user, args(t, r.job.ID, int64(1), rollbackReplace, false, 0, false))
			return err
		},
		"undo":        func() error { _, err := webUndoCall(r.a, user, args(t, record)); return err },
		"delete kept": func() error { return webDeleteKeptCall(r.a, user, args(t, record)) },
		"new folder":  func() error { _, err := webCreateFolderCall(r.a, user, args(t, r.dir, "x")); return err },
		"share login": func() error {
			return webShareLoginCall(r.a, user, args(t, "nas", "backup", "fake-share-pw", `\\nas\share\x`))
		},
	}
	for name, call := range calls {
		err := call()
		if !errors.Is(err, errWebNeedsAdmin) || err.Error() != "Restoring from the web page needs an administrator sign-in." {
			t.Errorf("%s: %v", name, err)
		}
	}
	if r.checks != 0 || len(r.started) != 0 || len(r.lines) != 0 {
		t.Fatalf("password asked %d times, started %v, logged %q", r.checks, r.started, r.lines)
	}

	// The operations themselves refuse it too, whoever calls them.
	who := webActor("alice")
	who.Admin = false
	if _, err := r.a.restoreFor(who, inPlace); !errors.Is(err, errWebNeedsAdmin) {
		t.Errorf("restoreFor: %v", err)
	}
	if _, err := r.a.undeleteFor(who, r.job.ID, nil, "", false); !errors.Is(err, errWebNeedsAdmin) {
		t.Errorf("undeleteFor: %v", err)
	}
	if _, err := r.a.rollbackFor(who, r.job.ID, 1, rollbackReplace, false, 0, false); !errors.Is(err, errWebNeedsAdmin) {
		t.Errorf("rollbackFor: %v", err)
	}
	if _, err := r.a.undoRollbackFor(who, record); !errors.Is(err, errWebNeedsAdmin) {
		t.Errorf("undoRollbackFor: %v", err)
	}
	if err := r.a.deleteRollbackCopiesFor(who, record); !errors.Is(err, errWebNeedsAdmin) {
		t.Errorf("deleteRollbackCopiesFor: %v", err)
	}
	if _, err := r.a.createFolderFor(who, r.dir, "x"); !errors.Is(err, errWebNeedsAdmin) {
		t.Errorf("createFolderFor: %v", err)
	}
	if err := who.mayWrite(dest); !errors.Is(err, errWebNeedsAdmin) {
		t.Errorf("mayWrite: %v", err)
	}
	if err := who.mayWriteSet(r.job, ""); !errors.Is(err, errWebNeedsAdmin) {
		t.Errorf("mayWriteSet: %v", err)
	}

	// Looking still works: the folder browser, the set's roll backs.
	if _, err := r.a.listDirectoryFor(who, r.dir); err != nil {
		t.Errorf("listing: %v", err)
	}
	if _, err := r.a.listRollbacksFor(who, r.job.ID); err != nil {
		t.Errorf("roll back list: %v", err)
	}

	// An administrator is not held back by it.
	if _, err := webCreateFolderCall(r.a, r.right, args(t, r.dir, "made")); err != nil {
		t.Errorf("new folder as an administrator: %v", err)
	}
}

// The server and key changes are an administrator's too; the paper key (it
// changes nothing) is not held to it here.
func TestWebServerChangesNeedAdmin(t *testing.T) {
	a := &App{config: &Config{}}
	d, err := webui.NewDispatcher(a, webServerKeyCalls, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := webServerCalls(a, d); err != nil {
		t.Fatal(err)
	}
	checks := 0
	user := webui.NewCaller("alice", "10.0.0.8", func() (string, error) { checks++; return "fake-typed", nil }, webui.NewAccessLog(func(string) {}))
	user.Admin = false
	for _, name := range []string{"AddPBSServer", "UpdatePBSServer", "DeletePBSServer", "SetDefaultPBSServer", "PinPBSServerFingerprint", "GenerateEncryptionKeyFile", "RestrictEncryptionKeyFileAccess"} {
		var in []json.RawMessage
		switch name {
		case "AddPBSServer", "UpdatePBSServer":
			in = args(t, map[string]any{"id": "x"})
		case "PinPBSServerFingerprint":
			in = args(t, "x", "AA")
		default:
			in = args(t, "x")
		}
		if _, err := d.CallAs(user, name, in); !errors.Is(err, errWebNeedsAdmin) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if checks != 0 {
		t.Fatalf("password asked %d times", checks)
	}
}
