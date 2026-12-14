package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"pbscommon"
)

// TestRestoreOptionsLive backs a folder up to the test PBS with salvanza-cli
// (TUI_LIVE_PBS and TUI_CLI, as TestRestoreLive) and restores it with the
// Restore screen's options: ticked by pattern, flat, in place, verify, keep
// or replace, and times left out, each checked on disk.
func TestRestoreOptionsLive(t *testing.T) {
	cfgPath, cli := os.Getenv("TUI_LIVE_PBS"), os.Getenv("TUI_CLI")
	if cfgPath == "" || cli == "" {
		t.Skip("TUI_LIVE_PBS and TUI_CLI not set")
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Host        string
		Port        int
		Datastore   string
		Fingerprint string
		Backup      struct {
			AuthID string `json:"auth_id"`
			Secret string
		}
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	base := fmt.Sprintf("https://%s:%d", cfg.Host, cfg.Port)
	acc := Access{BaseURL: base, Fingerprint: cfg.Fingerprint, Datastore: cfg.Datastore, AuthID: cfg.Backup.AuthID, Secret: cfg.Backup.Secret}

	src := t.TempDir()
	files := map[string]string{"a.txt": "alpha\n", "docs/b.conf": "beta\n", "docs/deep/c.conf": "gamma\n", "docs/d.txt": "delta\n"}
	old := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	for name, data := range files {
		p := filepath.Join(src, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	id := fmt.Sprintf("pr-tui-options-%d", time.Now().Unix())
	cmd := exec.Command(cli, "backup-folder", "-baseurl", base, "-certfingerprint", cfg.Fingerprint, "-authid", cfg.Backup.AuthID,
		"-datastore", cfg.Datastore, "-backupdir", src, "-backup-id", id, "-novss")
	cmd.Env = append(os.Environ(), "PBS_PASSWORD="+cfg.Backup.Secret)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("backup: %v\n%s", err, tail(string(out), 1500))
	}
	t.Cleanup(func() { deleteGroup(t, base, cfg.Datastore, cfg.Backup.AuthID, cfg.Backup.Secret, id) })
	snaps, err := listSnapshotsOf(acc, "host", id)
	if err != nil || len(snaps) != 1 {
		t.Fatalf("snapshots: %v %v", snaps, err)
	}
	s := snaps[0]
	arch := s.Archives[0]
	read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }

	// Ticked by pattern, as the p key does.
	cat, err := readCatalog(acc, s, "")
	if err != nil {
		t.Fatal(err)
	}
	children := map[string][]CatalogItem{}
	for _, c := range cat {
		children[parentOf(c.Path)] = append(children[parentOf(c.Path)], c)
	}
	picked := pbscommon.SelectInArchives(func(add func(string, bool)) { eachItem(children, add) }, []string{"*.conf", "!**/deep/**"})
	if want := []string{arch + "/docs/b.conf"}; !reflect.DeepEqual(picked, want) {
		t.Fatalf("pattern picked %q, want %q", picked, want)
	}

	// Flat: the ticked file straight into the folder, verified.
	dest := t.TempDir()
	res, err := restoreFilesWith(acc, s, RestoreJob{Includes: picked, Dest: dest, Flat: true, Verify: true}, nil)
	if err != nil || res.Files != 1 || res.Verified != 1 {
		t.Fatalf("flat: %+v %v", res, err)
	}
	if read(filepath.Join(dest, "b.conf")) != "beta\n" {
		t.Fatal("flat: b.conf not at the top of the folder")
	}
	t.Log("PASS pattern, flat, verify")

	// Keep, then replace, what is there; times left out.
	dest = t.TempDir()
	if err := os.WriteFile(filepath.Join(dest, "a.txt"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = restoreFilesWith(acc, s, RestoreJob{Dest: dest, Choices: pbscommon.RestoreChoices{NoTimes: true}}, nil)
	if err != nil || res.Kept != 1 || read(filepath.Join(dest, "a.txt")) != "old" {
		t.Fatalf("keep: %+v %v", res, err)
	}
	if fi, _ := os.Stat(filepath.Join(dest, "docs", "d.txt")); fi == nil || fi.ModTime().Unix() == old.Unix() {
		t.Fatal("no times: d.txt has the recorded time")
	}
	res, err = restoreFilesWith(acc, s, RestoreJob{Dest: dest, Choices: pbscommon.RestoreChoices{Overwrite: pbscommon.OverwriteKinds{Files: true}}}, nil)
	if err != nil || res.Kept != 0 || read(filepath.Join(dest, "a.txt")) != "alpha\n" {
		t.Fatalf("replace: %+v %v", res, err)
	}
	if fi, _ := os.Stat(filepath.Join(dest, "a.txt")); fi.ModTime().Unix() != old.Unix() {
		t.Fatalf("times: a.txt has %v", fi.ModTime())
	}
	t.Log("PASS keep, replace, times")

	// In place: back to the backed-up folder, replacing what changed there.
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(src, "docs", "d.txt")); err != nil {
		t.Fatal(err)
	}
	res, err = restoreFilesWith(acc, s, RestoreJob{InPlace: true}, nil)
	if err != nil {
		t.Fatalf("in place: %v", err)
	}
	if read(filepath.Join(src, "a.txt")) != "alpha\n" || read(filepath.Join(src, "docs", "d.txt")) != "delta\n" {
		t.Fatal("in place: the files did not come back")
	}
	if len(res.Targets) != 1 || res.Targets[0] != filepath.Clean(src) {
		t.Fatalf("in place went to %q, want %s", res.Targets, src)
	}
	t.Log("PASS in place")
}
