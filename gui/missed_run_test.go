package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// newMissedTest is a battery test (a temporary settings folder, no real
// battery) with the scheduler's memory of runs it let go ahead cleared, as
// after a restart.
func newMissedTest(t *testing.T) *batteryTest {
	t.Helper()
	bt := newBatteryTest(t)
	forgetMissedRuns()
	t.Cleanup(forgetMissedRuns)
	return bt
}

func forgetMissedRuns() {
	missedRuns.Lock()
	missedRuns.letRun = map[string]string{}
	missedRuns.Unlock()
}

// missedSet saves a set with the given schedules whose next run, due, is
// given by the first of them.
func missedSet(t *testing.T, due time.Time, list ...Schedule) ScheduledJob {
	t.Helper()
	job := batterySet("", 0, 0)
	for i := range list {
		if list[i].ID == "" {
			list[i].ID = "s" + string(rune('1'+i))
		}
		list[i].Enabled = true
	}
	job.Schedules = list
	job.NextRun, job.NextRunBy = due.Format(time.RFC3339), list[0].ID
	if err := writeJobs([]ScheduledJob{job}); err != nil {
		t.Fatal(err)
	}
	return job
}

func daily(at, ifMissed string) Schedule {
	return Schedule{Unit: "days", Every: 1, At: at, IfMissed: ifMissed}
}

var missedDue = time.Date(2026, 11, 20, 1, 0, 0, 0, time.Local)

// A run found five minutes late still runs, even on a schedule that skips
// missed runs; three hours late it is skipped, with a Reports entry, and the
// set's next run moves on to the next day. Without the choice it runs.
func TestMissedRunSkippedOnlyWhenLateAndChosen(t *testing.T) {
	newMissedTest(t)
	a := &App{}

	job := missedSet(t, missedDue, daily("01:00", ifMissedSkip))
	if !a.dueRunGoesAhead(job, missedDue, missedDue.Add(5*time.Minute)) {
		t.Fatal("a run 5 minutes late was skipped")
	}
	if h := historyOf(t, a); len(h) != 0 {
		t.Fatalf("a run that goes ahead was recorded: %+v", h)
	}

	forgetMissedRuns()
	now := missedDue.Add(3 * time.Hour)
	job = missedSet(t, missedDue, daily("01:00", ifMissedSkip))
	if a.dueRunGoesAhead(job, missedDue, now) {
		t.Fatal("a run 3 hours late on a schedule that skips missed runs went ahead")
	}
	h := historyOf(t, a)
	if len(h) != 1 || h[0].Status != "skipped" || h[0].MessageKey != MsgMissedSkipped || h[0].Trigger != "scheduled" {
		t.Fatalf("want one skipped entry, got %+v", h)
	}
	if !strings.HasPrefix(h[0].Message, "Skipped: due at ") || h[0].MessageParams["due"] != missedDue.Format(time.RFC3339) {
		t.Errorf("skipped entry says %q, params %v", h[0].Message, h[0].MessageParams)
	}
	saved := savedSet(t, a)
	if want := missedDue.AddDate(0, 0, 1).Format(time.RFC3339); saved.NextRun != want {
		t.Errorf("next run %s, want %s", saved.NextRun, want)
	}
	if saved.LastRun != "" {
		t.Errorf("a skipped run set the last run to %s", saved.LastRun)
	}

	forgetMissedRuns()
	job = missedSet(t, missedDue, daily("01:00", ifMissedRun))
	if !a.dueRunGoesAhead(job, missedDue, now) {
		t.Fatal("a run 3 hours late on a schedule that runs missed runs was skipped")
	}
}

// Several missed times are all skipped: the next run is the first time to
// come, not the next one missed. A time only just gone still runs.
func TestMissedRunSkipsEveryMissedTime(t *testing.T) {
	newMissedTest(t)
	a := &App{}

	// Off for three days.
	now := missedDue.AddDate(0, 0, 3).Add(6*time.Hour + 40*time.Minute)
	job := missedSet(t, missedDue, daily("01:00", ifMissedSkip))
	if a.dueRunGoesAhead(job, missedDue, now) {
		t.Fatal("a run three days late went ahead")
	}
	if want := missedDue.AddDate(0, 0, 4).Format(time.RFC3339); savedSet(t, a).NextRun != want {
		t.Errorf("next run %s, want %s", savedSet(t, a).NextRun, want)
	}

	// Every hour: off from before 01:00 until 03:30, the 03:00 run is missed
	// too, and the next run is 04:00.
	forgetMissedRuns()
	hourly := Schedule{Unit: "hours", Every: 1, IfMissed: ifMissedSkip}
	job = missedSet(t, missedDue, hourly)
	if a.dueRunGoesAhead(job, missedDue, missedDue.Add(150*time.Minute)) {
		t.Fatal("an hourly run 2.5 hours late went ahead")
	}
	if want := missedDue.Add(3 * time.Hour).Format(time.RFC3339); savedSet(t, a).NextRun != want {
		t.Errorf("next run %s, want %s", savedSet(t, a).NextRun, want)
	}

	// Back at 03:05: the 03:00 run is only 5 minutes late, and runs.
	forgetMissedRuns()
	job = missedSet(t, missedDue, hourly)
	if !a.dueRunGoesAhead(job, missedDue, missedDue.Add(125*time.Minute)) {
		t.Fatal("the hourly run at 03:00, found at 03:05, was skipped")
	}
}

// Two schedules: if either one runs its missed runs, the run goes ahead.
func TestMissedRunTwoSchedules(t *testing.T) {
	newMissedTest(t)
	a := &App{}
	now := missedDue.Add(3 * time.Hour)

	cases := []struct {
		name string
		list []Schedule
		runs bool
	}{
		{"due together, one runs", []Schedule{daily("01:00", ifMissedSkip), daily("01:00", ifMissedRun)}, true},
		{"due together, both skip", []Schedule{daily("01:00", ifMissedSkip), daily("01:00", ifMissedSkip)}, false},
		{"a later missed time that runs", []Schedule{daily("01:00", ifMissedSkip), daily("02:30", ifMissedRun)}, true},
		{"a later time not yet come", []Schedule{daily("01:00", ifMissedSkip), daily("05:00", ifMissedRun)}, false},
		{"the one that runs is off", []Schedule{daily("01:00", ifMissedSkip), {Unit: "days", Every: 1, At: "01:00"}}, false},
	}
	for _, c := range cases {
		forgetMissedRuns()
		job := missedSet(t, missedDue, c.list...)
		if c.name == "the one that runs is off" {
			job.Schedules[1].Enabled = false
		}
		if got := a.dueRunGoesAhead(job, missedDue, now); got != c.runs {
			t.Errorf("%s: goes ahead %v, want %v", c.name, got, c.runs)
		}
	}
}

// The choice is made on the first tick that finds the run due: a run found
// in time and held back (the set's earlier run still going) is not skipped
// on a later tick. After a restart, a run held for the battery or waiting for
// its server is not skipped either.
func TestMissedRunNotSkippedOnceFoundInTime(t *testing.T) {
	bt := newMissedTest(t)
	a := &App{}
	late := missedDue.Add(3 * time.Hour)

	job := missedSet(t, missedDue, daily("01:00", ifMissedSkip))
	if !a.dueRunGoesAhead(job, missedDue, missedDue.Add(time.Minute)) {
		t.Fatal("a run found a minute late was skipped")
	}
	if !a.dueRunGoesAhead(job, missedDue, late) {
		t.Fatal("a run found in time was skipped on a later tick")
	}

	// Held for the battery at its time, then a restart.
	forgetMissedRuns()
	job = batterySet("plugged", 0, 0)
	job.Schedules = []Schedule{{ID: "s1", Enabled: true, Unit: "days", Every: 1, At: "01:00", IfMissed: ifMissedSkip}}
	job.NextRun, job.NextRunBy = missedDue.Format(time.RFC3339), "s1"
	if err := writeJobs([]ScheduledJob{job}); err != nil {
		t.Fatal(err)
	}
	bt.now = onBatteryAt(50)
	if _, ok := a.batteryGate(job, "scheduled", missedDue.Add(30*time.Second)); ok {
		t.Fatal("the run on battery was not held")
	}
	restartBatteryHolds()
	if !a.dueRunGoesAhead(job, missedDue, late) {
		t.Fatal("a run held for the battery was skipped as missed")
	}

	// Waiting for its server.
	forgetMissedRuns()
	job = missedSet(t, missedDue, Schedule{Unit: "days", Every: 1, At: "01:00", IfMissed: ifMissedSkip, IfUnreachable: ifUnreachableWait, WaitHours: 12})
	job.WaitingForServer = missedDue.Add(time.Minute).Format(time.RFC3339)
	if !a.dueRunGoesAhead(job, missedDue, late) {
		t.Fatal("a run waiting for its server was skipped as missed")
	}
}

// A run at startup held for the battery is not the scheduled run: the
// scheduled run the computer missed is still skipped.
func TestMissedRunStartupHoldDoesNotKeepIt(t *testing.T) {
	bt := newMissedTest(t)
	a := &App{}
	job := batterySet("plugged", 0, 0)
	job.Schedules = []Schedule{{ID: "s1", Enabled: true, Unit: "days", Every: 1, At: "01:00", IfMissed: ifMissedSkip}}
	job.NextRun, job.NextRunBy = missedDue.Format(time.RFC3339), "s1"
	if err := writeJobs([]ScheduledJob{job}); err != nil {
		t.Fatal(err)
	}
	started := missedDue.Add(6*time.Hour + 40*time.Minute)
	bt.now = onBatteryAt(50)
	if _, ok := a.batteryGate(job, "startup", started); ok {
		t.Fatal("the startup run on battery was not held")
	}
	if a.dueRunGoesAhead(job, missedDue, started.Add(time.Minute)) {
		t.Fatal("the missed scheduled run went ahead because a startup run was held")
	}
	if tr, held := batteryHeld(job.ID); !held || tr != "startup" {
		t.Errorf("the startup run is no longer held (%q, %v)", tr, held)
	}
}

// A set disabled and enabled again works out its next run from now
// (TestSetScheduledJobEnabled), so there is no missed run to skip or run.
// A run let go ahead before the set was disabled is not remembered for the
// new next run: it is decided afresh.
func TestMissedRunSetEnabledAgain(t *testing.T) {
	newMissedTest(t)
	a := &App{}
	job := missedSet(t, missedDue, daily("01:00", ifMissedSkip))
	if !a.dueRunGoesAhead(job, missedDue, missedDue.Add(time.Minute)) {
		t.Fatal("a run found a minute late was skipped")
	}
	// Disabled, and enabled again with a next run the next day; that run is
	// then missed too.
	next := missedDue.AddDate(0, 0, 1)
	job = missedSet(t, next, daily("01:00", ifMissedSkip))
	if a.dueRunGoesAhead(job, next, next.Add(3*time.Hour)) {
		t.Fatal("a missed run after the set was enabled again went ahead")
	}
}

// A schedule saved before the choice existed, and a set saved before
// schedules existed, run their missed runs as before.
func TestMissedRunOlderSetsRunAsBefore(t *testing.T) {
	newMissedTest(t)
	a := &App{}
	now := missedDue.Add(3 * time.Hour)

	var job ScheduledJob
	saved := `{"id":"docs","name":"Documents","enabled":true,"scheduleMode":"scheduled",
		"schedules":[{"id":"s1","enabled":true,"unit":"days","every":1,"at":"01:00"}],
		"nextRun":"` + missedDue.Format(time.RFC3339) + `","nextRunBy":"s1"}`
	if err := json.Unmarshal([]byte(saved), &job); err != nil {
		t.Fatal(err)
	}
	if job.Schedules[0].IfMissed != ifMissedRun {
		t.Fatalf("a schedule saved without the choice reads %q", job.Schedules[0].IfMissed)
	}
	if missedRunSkipped(job, missedDue, now) {
		t.Error("a schedule saved without the choice skipped its missed run")
	}

	legacy := ScheduledJob{ID: "old", Name: "Old", Enabled: true, TriggerMode: "daily", ScheduleTime: "01:00"}
	if missedRunSkipped(legacy, missedDue, now) {
		t.Error("a set saved before schedules existed skipped its missed run")
	}
	if !a.dueRunGoesAhead(legacy, missedDue, now) {
		t.Error("a set saved before schedules existed did not run")
	}
}

// The choice is kept through a save from the window or the service's API
// (both go through JSON), is left out of the file when it is the default,
// and an unknown value is refused.
func TestMissedRunChoiceSavedAndChecked(t *testing.T) {
	in := map[string]interface{}{
		"id": "docs", "name": "Documents", "enabled": true, "scheduleMode": "scheduled",
		"schedules": []interface{}{map[string]interface{}{"id": "s1", "enabled": true, "unit": "days", "every": 1, "at": "01:00", "ifMissed": "skip"}},
	}
	var job ScheduledJob
	if err := remarshal(in, &job); err != nil {
		t.Fatal(err)
	}
	if job.Schedules[0].IfMissed != ifMissedSkip {
		t.Fatalf("ifMissed read as %q", job.Schedules[0].IfMissed)
	}
	out, _ := json.Marshal(job)
	if !strings.Contains(string(out), `"ifMissed":"skip"`) {
		t.Errorf("ifMissed lost on the way back: %s", out)
	}
	job.Schedules[0].IfMissed = ""
	out, _ = json.Marshal(job)
	if strings.Contains(string(out), "ifMissed") {
		t.Errorf("the default is written to the file: %s", out)
	}

	if err := validateSchedules(job); err != nil {
		t.Errorf("a valid set was refused: %v", err)
	}
	job.Schedules[0].IfMissed = "later"
	if err := validateSchedules(job); err == nil || !strings.Contains(err.Error(), "missed run") {
		t.Errorf("an unknown choice was accepted (%v)", err)
	}
}
