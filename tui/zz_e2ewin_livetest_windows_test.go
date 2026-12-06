//go:build windows

package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"pbscommon"
)

// Opt-in (PBS_E2EWIN=1 and the PBS_LIVE_ variables of the test PBS; run as
// SYSTEM or as an administrator): the text window's restore from the start-to-
// finish Windows check. The same actions and variables as the app's side
// (gui/zz_e2ewin_livetest_windows_test.go): E2E_ACTION restore or aclcheck,
// E2E_ID, E2E_SNAP, E2E_KEY, E2E_DEST or E2E_INPLACE=1, E2E_OFF. It calls
// restoreFilesWith, the function the Restore screen runs, and the same
// download and check the screen's ACL question makes.
func TestE2EWinTUI(t *testing.T) {
	if os.Getenv("PBS_E2EWIN") == "" {
		t.Skip("set PBS_E2EWIN=1")
	}
	acc := Access{BaseURL: os.Getenv("PBS_LIVE_URL"), Fingerprint: os.Getenv("PBS_LIVE_FINGERPRINT"), Datastore: os.Getenv("PBS_LIVE_DATASTORE"),
		AuthID: os.Getenv("PBS_LIVE_AUTHID"), Secret: os.Getenv("PBS_LIVE_SECRET")}
	if acc.BaseURL == "" || acc.Secret == "" {
		t.Skip("set the PBS_LIVE_ variables")
	}
	if kp := os.Getenv("E2E_KEY"); kp != "" {
		b, err := os.ReadFile(kp)
		if err != nil {
			t.Fatal(err)
		}
		acc.KeyData = b
	}
	say := func(v map[string]any) {
		b, _ := json.Marshal(v)
		fmt.Printf("E2E_RESULT %s\n", b)
	}
	id := os.Getenv("E2E_ID")
	var snap int64
	fmt.Sscan(os.Getenv("E2E_SNAP"), &snap)
	snaps, err := listSnapshotsOf(acc, "host", id)
	if err != nil {
		t.Fatalf("snapshots of %s: %v", id, err)
	}
	var s SnapshotInfo
	found := false
	for _, x := range snaps {
		if x.Time.Unix() == snap {
			s, found = x, true
		}
	}
	if !found {
		t.Fatalf("no snapshot of %s at %d among %d", id, snap, len(snaps))
	}
	switch os.Getenv("E2E_ACTION") {
	case "restore":
		job := RestoreJob{Verify: true}
		if os.Getenv("E2E_INPLACE") == "1" {
			job.InPlace = true
		} else {
			job.Dest = os.Getenv("E2E_DEST")
		}
		for _, off := range strings.Split(os.Getenv("E2E_OFF"), ",") {
			switch strings.TrimSpace(off) {
			case "acls":
				job.Choices.IgnoreACLs = true
			case "streams":
				job.Choices.IgnoreXattrs = true
			case "attrs":
				job.Choices.IgnorePermissions = true
			case "times":
				job.Choices.NoTimes = true
			case "owners":
				job.Choices.IgnoreOwnership = true
			}
		}
		start := time.Now()
		res, err := restoreFilesWith(acc, s, job, nil)
		say(map[string]any{"action": "restore", "id": id, "snap": snap, "ok": err == nil, "error": fmt.Sprint(err), "files": res.Files, "folders": res.Folders,
			"verified": res.Verified, "verifyFailed": res.VerifyFailed, "note": res.Note, "seconds": int(time.Since(start).Seconds()), "off": os.Getenv("E2E_OFF"),
			"inPlace": job.InPlace})
		if err != nil {
			t.Errorf("restore: %v", err)
		}
	case "aclcheck":
		// What serviceBackend.CheckRestoreACLs does (ui_restore_aclcheck.go),
		// without the service in between.
		c, err := acc.clientFor(s, "")
		if err != nil {
			t.Fatal(err)
		}
		c.Connect(true, s.Type)
		defer c.Close()
		meta, _ := c.DownloadFileMeta()
		chk := pbscommon.CheckACLAccounts(meta)
		say(map[string]any{"action": "aclcheck", "ok": true, "different": chk.Different, "reason": chk.Reason, "unknownCount": chk.UnknownCount, "unknown": chk.Unknown,
			"question": aclQuestion(chk)})
	default:
		t.Fatalf("set E2E_ACTION to restore or aclcheck")
	}
}
