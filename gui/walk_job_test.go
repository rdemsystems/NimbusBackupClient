package main

import (
	"encoding/json"
	"strings"
	"testing"

	"pbscommon"

	"github.com/salvanza/salvanza_client/gui/api"
)

// A folder set's walk settings are saved with the set under the official
// client's option names and travel with each run, also through the service.
func TestWalkSettingsTravelWithTheRun(t *testing.T) {
	job := ScheduledJob{ID: "w1", BackupType: "directory"}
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
