//go:build windows && !service

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"pbscommon"
)

// Opt-in (PBS_E2EWIN=1, plus the PBS_LIVE_ variables of the test PBS; run as
// SYSTEM or as an administrator): the start-to-finish Windows check drives the
// app's backup and restore code from here, one action at a time, so a script
// can run each as the account and with the settings it wants and compare the
// folders with its own tools. E2E_ACTION picks the action:
//
//	backup    E2E_SRC (the folder), E2E_ID (backup group), E2E_MODE (legacy or
//	          metadata), E2E_VSS (1 for a shadow copy), E2E_KEY (key file of an
//	          encrypted backup, kdf none, or empty)
//	restore   E2E_ID, E2E_SNAP (snapshot time, Unix seconds), E2E_KEY, then
//	          E2E_DEST (a folder to restore into) or E2E_INPLACE=1 (back to the
//	          folder it came from, replacing what is there), E2E_OFF (a comma
//	          list of acls, streams, attrs, times, owners left unticked)
//	aclcheck  E2E_ID, E2E_SNAP, E2E_KEY: the Restore page's check of the
//	          accounts the snapshot's permissions name
//
// Each action prints one line starting E2E_RESULT with a JSON object.
func TestE2EWin(t *testing.T) {
	if os.Getenv("PBS_E2EWIN") == "" {
		t.Skip("set PBS_E2EWIN=1")
	}
	liveServer(t)
	var crypt *pbscommon.CryptConfig
	keyPath := os.Getenv("E2E_KEY")
	if keyPath != "" {
		c, err := pbscommon.LoadKeyFile(keyPath, nil)
		if err != nil {
			t.Fatalf("key %s: %v", keyPath, err)
		}
		crypt = c
	}
	id := os.Getenv("E2E_ID")
	say := func(v map[string]any) {
		b, _ := json.Marshal(v)
		fmt.Printf("E2E_RESULT %s\n", b)
	}
	switch os.Getenv("E2E_ACTION") {
	case "backup":
		mode := os.Getenv("E2E_MODE")
		if mode == "" {
			mode = pbscommon.ChangeDetectionLegacy
		}
		var rs *BackupStatus
		err := RunBackupInline(BackupOptions{
			BaseURL: e2eBaseURL, AuthID: e2eAuthID, Secret: e2eSecret, Datastore: e2eStore, CertFingerprint: e2eFP,
			BackupObjects: []string{os.Getenv("E2E_SRC")}, BackupID: id, BackupType: "host", Kind: "directory",
			Compression: "fastest", UseVSS: os.Getenv("E2E_VSS") == "1", ChangeDetectionMode: mode, Crypt: crypt,
			OnResult: func(s *BackupStatus) { rs = s },
		})
		if err != nil || rs == nil {
			say(map[string]any{"action": "backup", "id": id, "ok": false, "error": fmt.Sprint(err)})
			t.Fatalf("backup %s: %v %+v", id, err, rs)
		}
		var re []string
		for _, s := range rs.SkippedReadError {
			re = append(re, fmt.Sprintf("%+v", s))
		}
		say(map[string]any{"action": "backup", "id": id, "ok": rs.Success(), "unix": rs.BackupTime, "outcome": rs.Outcome, "message": rs.Message,
			"readErrors": re, "efsFiles": rs.EFSFiles, "reused": rs.ReusedFiles, "mode": mode, "vss": os.Getenv("E2E_VSS") == "1", "encrypted": crypt != nil})
		time.Sleep(1200 * time.Millisecond)
		if !rs.Success() || len(re) > 0 {
			t.Fatalf("backup %s did not succeed cleanly: %s, read errors %v", id, rs.Message, re)
		}
	case "restore":
		var snap int64
		fmt.Sscan(os.Getenv("E2E_SNAP"), &snap)
		o := RestoreOptions{
			BaseURL: e2eBaseURL, AuthID: e2eAuthID, Secret: e2eSecret, Datastore: e2eStore, CertFingerprint: e2eFP,
			BackupID: id, SnapshotTime: time.Unix(snap, 0).UTC(), Crypt: crypt, RestoreACLs: true, Overwrite: true,
		}
		if os.Getenv("E2E_INPLACE") == "1" {
			o.Mode = RestoreModeOriginal
		} else {
			o.Mode = RestoreModeAlternateAbs
			o.DestPath = os.Getenv("E2E_DEST")
			os.MkdirAll(o.DestPath, 0o755)
		}
		ch := pbscommon.RestoreChoices{}
		if os.Getenv("E2E_INPLACE") == "1" {
			ch.Overwrite = pbscommon.OverwriteAll() // in place replaces what is there
		}
		for _, off := range strings.Split(os.Getenv("E2E_OFF"), ",") {
			switch strings.TrimSpace(off) {
			case "acls":
				ch.IgnoreACLs = true
			case "streams":
				ch.IgnoreXattrs = true
			case "attrs":
				ch.IgnorePermissions = true
			case "times":
				ch.NoTimes = true
			case "owners":
				ch.IgnoreOwnership = true
			}
		}
		restoreChoicesInto(&o, &ch)
		verified, verifyFails := -1, []string(nil)
		if os.Getenv("E2E_VERIFY") == "1" {
			o.VerifyAfterRestore = true
			o.OnVerifySummary = func(n int, fails []string) { verified, verifyFails = n, fails }
		}
		var extracted []pbscommon.PXARExtractedFile
		o.OnExtracted = func(x []pbscommon.PXARExtractedFile) { extracted = append(extracted, x...) }
		start := time.Now()
		err := RestoreSnapshotInline(o)
		var failed, kept, files, dirs int
		var firstFail string
		for _, f := range extracted {
			switch {
			case f.Skipped && f.Expected:
				kept++
			case f.Skipped:
				failed++
				if firstFail == "" {
					firstFail = f.Path + ": " + f.SkipReason
				}
			case f.IsDir:
				dirs++
			default:
				files++
			}
		}
		say(map[string]any{"action": "restore", "id": id, "snap": snap, "ok": err == nil && failed == 0, "error": fmt.Sprint(err), "files": files, "folders": dirs,
			"leftOut": kept, "failed": failed, "firstFail": firstFail, "seconds": int(time.Since(start).Seconds()), "off": os.Getenv("E2E_OFF"), "inPlace": os.Getenv("E2E_INPLACE") == "1",
			"verified": verified, "verifyFailed": verifyFails})
		if err != nil || failed > 0 {
			t.Errorf("restore: %v, %d failed, first %s", err, failed, firstFail)
		}
	case "aclcheck":
		// The check the Restore page makes when a snapshot is picked
		// (restore_aclcheck.go), through the app's own method.
		var snap int64
		fmt.Sscan(os.Getenv("E2E_SNAP"), &snap)
		cfg := &Config{BaseURL: e2eBaseURL, AuthID: e2eAuthID, Secret: e2eSecret, Datastore: e2eStore, CertFingerprint: e2eFP, EncryptionKeyFile: keyPath}
		a := &App{config: cfg}
		c, err := a.CheckRestoreACLs("", id, snap)
		if err != nil || c == nil {
			say(map[string]any{"action": "aclcheck", "ok": false, "error": fmt.Sprint(err)})
			t.Fatalf("CheckRestoreACLs: %v", err)
		}
		say(map[string]any{"action": "aclcheck", "ok": true, "different": c.Different, "reason": c.Reason, "unknownCount": c.UnknownCount, "unknown": c.Unknown})
	default:
		t.Fatalf("set E2E_ACTION to backup, restore or aclcheck")
	}
}
