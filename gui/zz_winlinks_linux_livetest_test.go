//go:build linux && !service

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"pbscommon"
)

// Opt-in (PBS_WINLINKS_ID = the backup ID of a snapshot TestWinLinksLive made
// on Windows, with the PBS_LIVE_ variables): restored on Linux, a Windows
// link with a relative target becomes a symbolic link with forward slashes;
// one to a full Windows path is left out with a reason, and the restore
// still succeeds.
func TestWinLinksOnLinuxLive(t *testing.T) {
	id := os.Getenv("PBS_WINLINKS_ID")
	if id == "" {
		t.Skip("set PBS_WINLINKS_ID")
	}
	liveServer(t)
	snaps, err := ListSnapshotsInline(e2eBaseURL, e2eAuthID, e2eSecret, "", "", e2eStore, "", e2eFP, id)
	if err != nil {
		t.Fatal(err)
	}
	var newest time.Time
	for _, s := range snaps {
		if s.BackupID == id && s.BackupTime.After(newest) {
			newest = s.BackupTime
		}
	}
	if newest.IsZero() {
		t.Fatalf("no snapshot for %s", id)
	}
	for _, parallel := range []bool{false, true} {
		dest := t.TempDir()
		var ex []pbscommon.PXARExtractedFile
		err := RestoreSnapshotInline(RestoreOptions{
			BaseURL: e2eBaseURL, CertFingerprint: e2eFP, AuthID: e2eAuthID, Secret: e2eSecret, Datastore: e2eStore,
			BackupID: id, SnapshotTime: newest, DestPath: dest, Mode: RestoreModeAlternateAbs,
			RestoreACLs: true, ParallelExtraction: parallel,
			OnExtracted: func(e []pbscommon.PXARExtractedFile) { ex = append(ex, e...) },
		})
		if err != nil {
			t.Fatalf("restore: %v", err)
		}
		for _, f := range ex {
			if f.Skipped {
				t.Logf("left out (expected %v): %s: %s", f.Expected, f.Path, f.SkipReason)
				if !f.Expected {
					t.Errorf("not an expected skip: %s", f.Path)
				}
			}
		}
		var root string
		_ = filepath.Walk(dest, func(p string, info os.FileInfo, err error) error {
			if err == nil && info.Name() == "keep.txt" && root == "" {
				root = filepath.Dir(p)
			}
			return nil
		})
		if root == "" {
			t.Fatal("keep.txt not restored")
		}
		_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
			if err == nil && info.Mode()&os.ModeSymlink != 0 {
				tg, _ := os.Readlink(p)
				rel, _ := filepath.Rel(root, p)
				t.Logf("link %s -> %s", rel, tg)
			}
			return nil
		})
		for rel, want := range map[string]string{"sub/file link rel.txt": "../keep.txt", "dir link rel": "sub/deeper", "dangling.txt": "nowhere/gone.txt", "hidden system link": "keep.txt"} {
			got, err := os.Readlink(filepath.Join(root, rel))
			if err != nil || got != want {
				t.Errorf("%s: %q %v, want %q", rel, got, err, want)
			}
		}
		if b, err := os.ReadFile(filepath.Join(root, "sub", "file link rel.txt")); err != nil || string(b) != "kept" {
			t.Errorf("relative link does not reach keep.txt: %q %v", b, err)
		}
		for _, rel := range []string{"junction", "My Music", "dir link", "file link abs.txt", "other volume"} {
			if _, err := os.Lstat(filepath.Join(root, rel)); err == nil {
				t.Errorf("%s (a full Windows path) was made", rel)
			}
		}
	}
}
