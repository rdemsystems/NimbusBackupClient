package main

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"
)

// TestRestoreToLive restores one snapshot to a folder with its permissions
// and other recorded details, the way the app does. It lets a snapshot made
// with the command line (for example on macOS, which has no app) be restored
// and compared on any system:
//
//	PBS_LIVE_TEST=1 PBS_LIVE_URL=... PBS_LIVE_AUTHID=... PBS_LIVE_SECRET=...
//	PBS_LIVE_FINGERPRINT=... PBS_LIVE_DATASTORE=... PBS_RESTORE_ID=<backup id>
//	PBS_RESTORE_TIME=<snapshot time, Unix seconds> PBS_RESTORE_DEST=<folder>
//	go test -run TestRestoreToLive -v
func TestRestoreToLive(t *testing.T) {
	if os.Getenv("PBS_LIVE_TEST") == "" {
		t.Skip("set PBS_LIVE_TEST=1 to run this opt-in live integration test")
	}
	liveServer(t)
	id, dest := os.Getenv("PBS_RESTORE_ID"), os.Getenv("PBS_RESTORE_DEST")
	secs, err := strconv.ParseInt(os.Getenv("PBS_RESTORE_TIME"), 10, 64)
	if id == "" || dest == "" || err != nil {
		t.Skip("set PBS_RESTORE_ID, PBS_RESTORE_TIME (Unix seconds) and PBS_RESTORE_DEST")
	}
	err = RestoreSnapshotInline(RestoreOptions{
		Ctx:             context.Background(),
		BaseURL:         e2eBaseURL,
		AuthID:          e2eAuthID,
		Secret:          e2eSecret,
		Datastore:       e2eStore,
		CertFingerprint: e2eFP,
		BackupID:        id,
		SnapshotTime:    time.Unix(secs, 0),
		Mode:            RestoreModeAlternateAbs,
		DestPath:        dest,
		Overwrite:       true,
		RestoreACLs:     true,
	})
	if err != nil {
		t.Fatalf("RestoreSnapshotInline: %v", err)
	}
}
