//go:build !service && (linux || windows)

package main

import (
	"crypto/tls"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"pbscommon"
)

// Opt-in end-to-end test (PBS_E2E=1 and the PBS_LIVE_ server): the Restore
// page's finer options (RestoreSnapshotWith's choices) against a real
// backup, each checked on disk: ACLs, extended attributes (streams on
// Windows), permissions (file attributes on Windows), owners, times, the
// overwrite choice by kind, and ticking by pattern. The system's own tree
// and checks are in the _linux and _windows files, so the test is built on
// those two systems only.
func TestRestoreChoicesLive(t *testing.T) {
	if os.Getenv("PBS_E2E") == "" {
		t.Skip("set PBS_E2E=1")
	}
	liveServer(t)
	base := t.TempDir()
	src := filepath.Join(base, "src")
	choicesTree(t, src)
	backupID := fmt.Sprintf("pr-gui-choices-%d", time.Now().UnixNano())
	var rs *BackupStatus
	err := RunBackupInline(BackupOptions{
		BaseURL: e2eBaseURL, AuthID: e2eAuthID, Secret: e2eSecret, Datastore: e2eStore, CertFingerprint: e2eFP,
		BackupObjects: []string{src}, BackupID: backupID, BackupType: "host", Kind: "directory",
		Compression: "fastest", OnResult: func(s *BackupStatus) { rs = s },
	})
	if err != nil || rs == nil || !rs.Success() {
		t.Fatalf("backup: %v %+v", err, rs)
	}
	t.Cleanup(func() { forgetLiveGroup(t, backupID) })
	t.Logf("backed up host/%s", backupID)

	opts := func(dest string, includes []string, c pbscommon.RestoreChoices) RestoreOptions {
		o := RestoreOptions{
			BaseURL: e2eBaseURL, AuthID: e2eAuthID, Secret: e2eSecret, Datastore: e2eStore, CertFingerprint: e2eFP,
			BackupID: backupID, SnapshotTime: time.Unix(rs.BackupTime, 0).UTC(), DestPath: dest,
			Mode: RestoreModeAlternateAbs, IncludePaths: includes, VerifyAfterRestore: true,
		}
		restoreChoicesInto(&o, &c)
		return o
	}
	n := 0
	restore := func(label string, c pbscommon.RestoreChoices, includes []string, prep func(root string)) string {
		t.Helper()
		n++
		dest := filepath.Join(base, fmt.Sprintf("r%02d", n))
		root := filepath.Join(dest, "src")
		if prep != nil {
			if err := os.MkdirAll(root, 0o755); err != nil {
				t.Fatal(err)
			}
			prep(root)
		}
		if err := RestoreSnapshotInline(opts(dest, includes, c)); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		return root
	}

	// Each detail on its own.
	for _, c := range []struct {
		label string
		c     pbscommon.RestoreChoices
	}{
		{"everything", pbscommon.RestoreChoices{}},
		{"no ACLs", pbscommon.RestoreChoices{IgnoreACLs: true}},
		{"no extended attributes", pbscommon.RestoreChoices{IgnoreXattrs: true}},
		{"no permissions", pbscommon.RestoreChoices{IgnorePermissions: true}},
		{"no owners", pbscommon.RestoreChoices{IgnoreOwnership: true}},
		{"no times", pbscommon.RestoreChoices{NoTimes: true}},
	} {
		root := restore(c.label, c.c, []string{"src"}, nil)
		choicesCheck(t, c.label, root, c.c)
		t.Logf("PASS %s", c.label)
	}

	// If a file already exists: keep it, replace it, replace only some kinds.
	old := func(root string) {
		for _, name := range []string{"a.txt", "lnk"} {
			if err := os.WriteFile(filepath.Join(root, name), []byte("old"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	content := func(p string) string { b, _ := os.ReadFile(p); return string(b) }
	root := restore("keep", pbscommon.RestoreChoices{}, []string{"src"}, old)
	if content(filepath.Join(root, "a.txt")) != "old" || isLinkForTest(filepath.Join(root, "lnk")) {
		t.Fatal("keep: something already there was replaced")
	}
	root = restore("replace files only", pbscommon.RestoreChoices{Overwrite: pbscommon.OverwriteKinds{Files: true}}, []string{"src"}, old)
	if content(filepath.Join(root, "a.txt")) != "alpha\n" || isLinkForTest(filepath.Join(root, "lnk")) {
		t.Fatal("files only: wrong result")
	}
	if haveLinkForTest {
		root = restore("replace links only", pbscommon.RestoreChoices{Overwrite: pbscommon.OverwriteKinds{Symlinks: true}}, []string{"src"}, old)
		if content(filepath.Join(root, "a.txt")) != "old" || !isLinkForTest(filepath.Join(root, "lnk")) {
			t.Fatal("links only: wrong result")
		}
	}
	root = restore("replace everything", pbscommon.RestoreChoices{Overwrite: pbscommon.OverwriteAll()}, []string{"src"}, old)
	if content(filepath.Join(root, "a.txt")) != "alpha\n" || haveLinkForTest && !isLinkForTest(filepath.Join(root, "lnk")) {
		t.Fatal("everything: wrong result")
	}
	t.Log("PASS overwrite choices")

	// Tick by pattern, then restore the ticks.
	idx, err := snapshotIndexFor(opts("", nil, pbscommon.RestoreChoices{}), true)
	if err != nil {
		t.Fatal(err)
	}
	picked := pbscommon.SelectInArchives(idx.eachEntry, []string{"*.conf"})
	if want := []string{"src/sub/b.conf"}; !reflect.DeepEqual(picked, want) {
		t.Fatalf("pattern picked %q, want %q", picked, want)
	}
	root = restore("pattern", pbscommon.RestoreChoices{}, picked, nil)
	if content(filepath.Join(root, "sub", "b.conf")) != "beta\n" {
		t.Fatal("pattern: b.conf not restored")
	}
	if _, err := os.Stat(filepath.Join(root, "a.txt")); err == nil {
		t.Fatal("pattern: a.txt restored although it does not match")
	}
	t.Log("PASS pattern")
}

// forgetLiveGroup removes a test group from the live server.
func forgetLiveGroup(t *testing.T, id string) {
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, Timeout: 60 * time.Second}
	req, _ := http.NewRequest("DELETE", e2eBaseURL+"/api2/json/admin/datastore/"+e2eStore+"/groups?"+url.Values{"backup-type": {"host"}, "backup-id": {id}}.Encode(), nil)
	req.Header.Set("Authorization", "PBSAPIToken="+e2eAuthID+":"+e2eSecret)
	resp, err := client.Do(req)
	if err != nil {
		t.Logf("cleanup of %s: %v", id, err)
		return
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 300 {
		t.Logf("cleanup of %s: HTTP %d (delete it by hand)", id, resp.StatusCode)
	} else {
		t.Logf("removed host/%s", id)
	}
}

func isLinkForTest(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.Mode()&os.ModeSymlink != 0
}

// choicesTime is the recorded time of the test files.
var choicesTime = time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)

func checkTime(t *testing.T, label, p string, noTimes bool) {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	recorded := fi.ModTime().Unix() == choicesTime.Unix()
	if noTimes == recorded {
		t.Errorf("%s: %s has time %v (times left out: %v)", label, p, fi.ModTime(), noTimes)
	}
}
