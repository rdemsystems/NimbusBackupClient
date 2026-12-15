package main

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

// A run found in time is kept with the set (FoundInTime): after a restart,
// with the scheduler's memory gone, the same due run is not skipped as missed
// (a 01:00 run started at 01:01 and cut off by a restart at 03:00 runs again,
// as before). The record goes when the next run moves, and only a set with a
// schedule that skips missed runs gets one.
func TestMissedRunFoundInTimeSurvivesARestart(t *testing.T) {
	newMissedTest(t)
	a := &App{}

	job := missedSet(t, missedDue, daily("01:00", ifMissedSkip))
	if !a.dueRunGoesAhead(job, missedDue, missedDue.Add(time.Minute)) {
		t.Fatal("a run found a minute late was skipped")
	}
	saved := savedSet(t, a)
	if saved.FoundInTime != job.NextRun {
		t.Fatalf("found in time %q, want %q", saved.FoundInTime, job.NextRun)
	}

	forgetMissedRuns() // the restart
	if !a.dueRunGoesAhead(saved, missedDue, missedDue.Add(2*time.Hour)) {
		t.Fatal("a run found in time before a restart was skipped after it")
	}
	if h := historyOf(t, a); len(h) != 0 {
		t.Errorf("recorded %+v", h)
	}

	// The next run moves on: the record goes with it.
	setNextRun(&saved, missedDue.Add(2*time.Hour))
	if saved.FoundInTime != "" {
		t.Errorf("found in time %q kept after the next run moved", saved.FoundInTime)
	}

	// Not kept for a set that runs its missed runs.
	forgetMissedRuns()
	job = missedSet(t, missedDue, daily("01:00", ifMissedRun))
	a.dueRunGoesAhead(job, missedDue, missedDue.Add(time.Minute))
	if got := savedSet(t, a).FoundInTime; got != "" {
		t.Errorf("a set that runs its missed runs recorded %q", got)
	}

	// Not in the file when empty, for an older app reading it.
	out, _ := json.Marshal(ScheduledJob{ID: "x"})
	if strings.Contains(string(out), "foundInTime") {
		t.Errorf("an empty found in time is written: %s", out)
	}
}

// Through the scheduler's tick (checkAndRunScheduledJobs): a missed run of a
// schedule that skips is skipped and not started; one that runs missed runs
// is started; one found in time before a restart is started.
func TestSchedulerTickSkipsMissedRuns(t *testing.T) {
	newMissedTest(t)
	var mu sync.Mutex
	var started []string
	old := startScheduledRun
	startScheduledRun = func(_ *App, job ScheduledJob) {
		mu.Lock()
		started = append(started, job.ID)
		mu.Unlock()
	}
	t.Cleanup(func() { startScheduledRun = old })

	due := time.Now().Add(-3 * time.Hour).Truncate(time.Minute)
	set := func(id, ifMissed string, found bool) ScheduledJob {
		j := batterySet("", 0, 0)
		j.ID, j.Name = id, id
		j.Schedules = []Schedule{{ID: "s1", Enabled: true, Unit: "days", Every: 1, At: due.Format("15:04"), IfMissed: ifMissed}}
		j.NextRun, j.NextRunBy = due.Format(time.RFC3339), "s1"
		if found {
			j.FoundInTime = j.NextRun
		}
		return j
	}
	if err := writeJobs([]ScheduledJob{set("skips", ifMissedSkip, false), set("runs", ifMissedRun, false), set("found", ifMissedSkip, true)}); err != nil {
		t.Fatal(err)
	}
	a := &App{}
	a.checkAndRunScheduledJobs(false)

	mu.Lock()
	got := strings.Join(started, ",")
	mu.Unlock()
	if got != "runs,found" {
		t.Errorf("started %q, want runs,found", got)
	}
	h := historyOf(t, a)
	if len(h) != 1 || h[0].JobID != "skips" || h[0].Status != "skipped" || h[0].MessageKey != MsgMissedSkipped {
		t.Fatalf("want one skipped entry for skips, got %+v", h)
	}
	jobs, err := a.GetScheduledJobs()
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		next, _ := time.Parse(time.RFC3339, j.NextRun)
		if moved := next.After(time.Now()); moved != (j.ID == "skips") {
			t.Errorf("%s: next run %s, moved %v", j.ID, j.NextRun, moved)
		}
	}
}

// standbyReleased makes setID's run wait for the screen and lets it go, as
// the screen coming on (or the wait running out) does.
func standbyReleased(t *testing.T, setID string, since time.Time, expired bool) {
	t.Helper()
	standbyState.Lock()
	if standbyState.waiting == nil {
		standbyState.waiting = map[string]standbyWait{}
	}
	standbyState.waiting[setID] = standbyWait{since: since, set: setID, released: true, expired: expired}
	standbyState.Unlock()
	t.Cleanup(func() {
		standbyState.Lock()
		delete(standbyState.waiting, setID)
		standbyState.Unlock()
	})
}

// Modern Standby: the scheduler keeps ticking while the laptop sleeps, finds
// the 01:00 run in time, and the run waits for the screen. When the lid is
// opened hours later, a schedule that skips missed runs skips it then, with
// the same Reports entry, instead of backing up in the working day.
func TestMissedRunSkippedWhenTheScreenComesOnLate(t *testing.T) {
	newMissedTest(t)
	var sys fakeSystem
	sys.install(t)
	a := appWithServer()
	due := time.Now().Add(-3 * time.Hour).Truncate(time.Minute)
	job := missedSet(t, due, daily(due.Format("15:04"), ifMissedSkip))
	job.BackupID = "docs-laptop"
	if !a.dueRunGoesAhead(job, due, due.Add(time.Minute)) {
		t.Fatal("the run found in time in standby was skipped")
	}
	standbyReleased(t, job.ID, due.Add(time.Minute), false)

	a.executeScheduledJob(job, "scheduled")

	h := historyOf(t, a)
	if len(h) != 1 || h[0].Status != "skipped" || h[0].MessageKey != MsgMissedSkipped {
		t.Fatalf("want one skipped entry, got %+v", h)
	}
	if next, _ := time.Parse(time.RFC3339, savedSet(t, a).NextRun); !next.After(time.Now()) {
		t.Errorf("next run %s was not moved on", savedSet(t, a).NextRun)
	}

	// Let go a few minutes after its time, it is not missed.
	recent := time.Now().Add(-5 * time.Minute).Truncate(time.Minute)
	job = missedSet(t, recent, daily(recent.Format("15:04"), ifMissedSkip))
	if a.skipAfterScreenWait(job, time.Now()) {
		t.Error("a run let go 5 minutes after its time was skipped")
	}
	// A schedule that runs its missed runs still runs.
	job = missedSet(t, due, daily(due.Format("15:04"), ifMissedRun))
	if a.skipAfterScreenWait(job, time.Now()) {
		t.Error("a schedule that runs its missed runs skipped one")
	}
}

// A run let go because it waited standbyWaitMax for a screen that never came
// on is not skipped: a Modern Standby computer without a screen would never
// back up. It goes ahead (here its server is out of reach, so it fails).
func TestMissedRunNotSkippedAfterTheScreenWaitRanOut(t *testing.T) {
	newMissedTest(t)
	var sys fakeSystem
	sys.install(t)
	now := time.Now()
	newFakeNet(t, now, 1000)
	noteResume(now, "after the screen came on")
	a := appWithServer()
	due := now.Add(-13 * time.Hour).Truncate(time.Minute)
	job := missedSet(t, due, daily(due.Format("15:04"), ifMissedSkip))
	job.BackupID = "docs-laptop"
	standbyReleased(t, job.ID, due.Add(time.Minute), true)

	a.executeScheduledJob(job, "scheduled")

	h := historyOf(t, a)
	if len(h) != 1 || h[0].Status != "failed" {
		t.Fatalf("want the run tried (one failed entry), got %+v", h)
	}
}
