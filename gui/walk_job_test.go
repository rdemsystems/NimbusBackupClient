package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"pbscommon"

	"github.com/salvanza/salvanza_client/gui/api"
)

// A folder set's walk settings are saved with the set under the official
// client's option names and travel with each run, also through the service.
func TestWalkSettingsTravelWithTheRun(t *testing.T) {
	job := ScheduledJob{ID: "w1", BackupType: "directory", WalkChosen: true}
	job.IncludeDev = []string{"/home"}
	job.SkipLostAndFound = true
	raw, err := json.Marshal(job)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"includeDev":["/home"]`, `"skipLostAndFound":true`} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("saved set %s lacks %s", raw, key)
		}
	}
	var back ScheduledJob
	if err := json.Unmarshal(raw, &back); err != nil || !back.SkipLostAndFound || len(back.IncludeDev) != 1 {
		t.Fatalf("set read back as %+v (%v)", back.WalkSettings, err)
	}

	a := &App{}
	if w := a.runWalk(""); w.SkipLostAndFound || w.AllFileSystems {
		t.Errorf("one-off run got %+v", w)
	}
	key := a.registerPendingPostActions(job, "scheduled")
	if w := a.runWalk(key); !w.SkipLostAndFound || len(w.IncludeDev) != 1 {
		t.Errorf("set run got %+v", w)
	}
	mjob := job
	mjob.BackupType = "machine"
	if w := a.runWalk(a.registerPendingPostActions(mjob, "scheduled")); w.SkipLostAndFound {
		t.Errorf("machine run got %+v", w)
	}

	// Through the service: nothing is sent for the defaults, the settings
	// otherwise.
	if walkToAPI(pbscommon.WalkSettings{}) != nil {
		t.Errorf("default settings sent to the service")
	}
	sent := walkToAPI(job.WalkSettings)
	skey := a.RegisterRunOptions("directory", "", false)
	a.SetRunWalk(skey, *sent)
	if w := a.runWalk(skey); !w.SkipLostAndFound || len(w.IncludeDev) != 1 || w.IncludeDev[0] != "/home" {
		t.Errorf("service run got %+v", w)
	}
	var _ api.RunWalkRegistrar = a
}

// A Linux folder set saved before 2.1 keeps backing up every file system:
// its runs do so before the upgrade is written, the upgrade writes it into
// the set (marked so the editor says why), and sets saved by 2.1 and
// machine sets are left alone. Elsewhere nothing changes.
func TestUpgradeJobWalk(t *testing.T) {
	old := ScheduledJob{ID: "o", BackupType: "directory"}
	old.IncludeDev = []string{"/x"}
	if w := jobWalk(old, "linux"); !w.AllFileSystems || w.IncludeDev != nil {
		t.Errorf("old set before the upgrade walks %+v", w)
	}
	if w := jobWalk(old, "windows"); w.AllFileSystems {
		t.Errorf("old set on Windows walks %+v", w)
	}
	req := ScheduledJob{ID: "service-request", BackupType: "directory"}
	if w := jobWalk(req, "linux"); w.AllFileSystems {
		t.Errorf("a request handed to the service walks %+v", w)
	}
	up := old
	if !upgradeJobWalk(&up, "linux") || !up.AllFileSystems || !up.WalkChosen || !up.WalkKeptAll || up.IncludeDev != nil {
		t.Errorf("upgraded set %+v", up)
	}
	if upgradeJobWalk(&up, "linux") {
		t.Errorf("upgraded twice")
	}
	fresh := ScheduledJob{ID: "n", BackupType: "directory", WalkChosen: true}
	if upgradeJobWalk(&fresh, "linux") || fresh.AllFileSystems {
		t.Errorf("a 2.1 set was upgraded: %+v", fresh)
	}
	if w := jobWalk(fresh, "linux"); w.AllFileSystems {
		t.Errorf("a 2.1 set walks %+v", w)
	}
	machine := ScheduledJob{ID: "m", BackupType: "machine"}
	if upgradeJobWalk(&machine, "linux") {
		t.Errorf("a machine set was upgraded")
	}
	other := ScheduledJob{ID: "o2", BackupType: "directory"}
	if upgradeJobWalk(&other, "windows") {
		t.Errorf("a Windows set was upgraded")
	}
}

// The upgrade is written into the sets file once, on Linux.
func TestUpgradeWalkSettingsFile(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the upgrade is for Linux sets")
	}
	deployTestDir(t)
	path, err := getScheduledJobsPath()
	if err != nil {
		t.Fatal(err)
	}
	// As 2.0 wrote them: no walk settings at all.
	pre := `[{"id":"a","name":"Root","backupType":"directory","backupDirs":["/"]},` +
		`{"id":"b","name":"Disk","backupType":"machine","driveLetters":["/dev/sda"]},` +
		`{"id":"c","name":"New","backupType":"directory","backupDirs":["/srv"],"walkChosen":true}]`
	if err := os.WriteFile(path, []byte(pre), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &App{}
	a.upgradeWalkSettings()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var jobs []map[string]interface{}
	if err := json.Unmarshal(raw, &jobs); err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 3 {
		t.Fatalf("%d sets after the upgrade", len(jobs))
	}
	if jobs[0]["allFileSystems"] != true || jobs[0]["walkChosen"] != true || jobs[0]["walkKeptAll"] != true {
		t.Errorf("old folder set after the upgrade: %v", jobs[0])
	}
	if _, ok := jobs[1]["allFileSystems"]; ok {
		t.Errorf("machine set changed: %v", jobs[1])
	}
	if _, ok := jobs[2]["allFileSystems"]; ok {
		t.Errorf("2.1 set changed: %v", jobs[2])
	}
	before := string(raw)
	a.upgradeWalkSettings()
	if after, _ := os.ReadFile(path); string(after) != before {
		t.Errorf("a second start rewrote the sets file")
	}
	got, err := a.GetScheduledJobs()
	if err != nil || !got[0].AllFileSystems || got[2].AllFileSystems {
		t.Errorf("sets as read: %+v (%v)", got, err)
	}
}

// The set editor's dry run walks the folders with the set's settings.
func TestDryRunBackupSet(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"a.txt", "b.tmp", "lost+found/x"} {
		p := filepath.Join(dir, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("12345"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	job := ScheduledJob{ID: "d", BackupType: "directory", BackupDirs: []string{dir}, ExcludeList: []string{"*.tmp"}, WalkChosen: true}
	job.SkipLostAndFound = true
	res, err := (&App{}).DryRunBackupSet(job)
	if err != nil || len(res) != 1 {
		t.Fatalf("dry run: %v %v", res, err)
	}
	if r := res[0]; r.Error != "" || r.Files != 1 || r.Bytes != 5 || len(r.Excluded) != 2 {
		t.Errorf("dry run found %+v", r)
	}
	if _, err := (&App{}).DryRunBackupSet(ScheduledJob{BackupType: "machine"}); err == nil {
		t.Errorf("a machine set had a dry run")
	}
}

func TestValidateScheduledJobWalk(t *testing.T) {
	job := ScheduledJob{BackupType: "directory"}
	job.AllFileSystems = true
	job.IncludeDev = []string{"/home"}
	if err := validateScheduledJob(job); err == nil {
		t.Errorf("all file systems with include-dev accepted")
	}
	job.BackupType = "machine"
	if err := validateScheduledJob(job); err != nil {
		t.Errorf("machine set refused for folder settings: %v", err)
	}
}
