package main

import (
	"fmt"
	"sync"
	"time"
)

// A schedule's "If the computer is off or asleep at the time" choice
// (Schedule.IfMissed, #181). The scheduler runs a set whenever it finds it
// past its next run, however late, so a run missed while the computer was
// off or asleep (or the app was not running) starts as soon as it is back.
// A schedule set to "skip" leaves such a run out instead: it is recorded as
// skipped, and the set's next run moves on to its next time to come, past
// every time it missed. Run now is not affected.
//
// A run counts as missed only when the scheduler first finds it due more
// than ranLateAfter after its time (the limit after which a run says it ran
// late): a few minutes late, it still runs. That is decided once, on the
// first tick that finds the run due. A run found in time and then held back,
// for the battery, for its server, or while the set's earlier run is still
// going, is not skipped later however long it waits; that is kept with the
// set (FoundInTime), so a restart does not change it. The exception is a run
// waiting for the screen of a Modern Standby computer, where the scheduler
// ticks on while the computer sleeps: when the screen comes on long after the
// run's time, it is skipped then (skipAfterScreenWait). Two schedules due
// together: if either runs its missed runs, the run goes ahead.

// missedRuns remembers, by set ID, the next run (NextRun as stored) that was
// found due and let go ahead, so the ticks after it do not decide again.
var missedRuns = struct {
	sync.Mutex
	letRun map[string]string
}{letRun: map[string]string{}}

// missedRunSkipped reports whether the set's run due at due, found due at
// now, is skipped as missed: it was found more than ranLateAfter late, and
// every time any enabled schedule of the set had from due to now is a time
// of a schedule that skips missed runs, more than ranLateAfter ago. A
// schedule that runs its missed runs, or a time only just gone, lets the
// run go ahead; so does a set none of whose schedules had a time then (its
// schedules have changed since).
func missedRunSkipped(job ScheduledJob, due, now time.Time) bool {
	if now.Sub(due) <= ranLateAfter {
		return false
	}
	mode, list := jobSchedules(job)
	if mode == ScheduleModeManual {
		return false
	}
	due = due.In(now.Location())
	recent := now.Add(-ranLateAfter)
	missed := false
	for _, s := range list {
		if !s.Enabled {
			continue
		}
		// The schedule's first time from due on (times are whole minutes).
		t, ok := s.next(due.Add(-time.Second))
		if !ok || t.After(now) {
			continue
		}
		if s.IfMissed != ifMissedSkip {
			return false
		}
		// Its last time up to now, if only just gone, is not missed.
		if last, ok := s.next(recent); ok && !last.After(now) {
			return false
		}
		missed = true
	}
	return missed
}

// dueRunGoesAhead decides, on a tick that finds job past its next run
// (due), whether the run goes ahead. A missed run its schedule skips is
// recorded as skipped and the set's next run moved on, and false returned.
func (a *App) dueRunGoesAhead(job ScheduledJob, due, now time.Time) bool {
	missedRuns.Lock()
	decided := missedRuns.letRun[job.ID] == job.NextRun
	missedRuns.Unlock()
	// Found in time before a restart (FoundInTime is kept with the set).
	if decided || (job.FoundInTime != "" && job.FoundInTime == job.NextRun) {
		return true
	}
	// Already held back for the battery or waiting for its server: the run
	// was found in time on an earlier tick, or before a restart.
	trigger, held := batteryHeld(job.ID)
	if (held && trigger == "scheduled") || job.WaitingForServer != "" || !missedRunSkipped(job, due, now) {
		missedRuns.Lock()
		missedRuns.letRun[job.ID] = job.NextRun
		missedRuns.Unlock()
		if skipsMissedRuns(job) {
			a.setFoundInTime(job.ID, job.NextRun)
		}
		return true
	}
	a.skipMissedRun(job, due, now)
	return false
}

// skipsMissedRuns reports whether any enabled schedule of the set skips
// missed runs: only then is a run found in time kept with the set.
func skipsMissedRuns(job ScheduledJob) bool {
	_, list := jobSchedules(job)
	for _, s := range list {
		if s.Enabled && s.IfMissed == ifMissedSkip {
			return true
		}
	}
	return false
}

// setFoundInTime records with the set that its run due at nextRun was
// found in time, unless its next run has moved meanwhile.
func (a *App) setFoundInTime(setID, nextRun string) {
	if a.delegated() {
		return
	}
	jobsFileMu.Lock()
	defer jobsFileMu.Unlock()
	jobs, err := a.GetScheduledJobs()
	if err != nil {
		writeDebugLog(fmt.Sprintf("Warning: could not record the run found in time: %v", err))
		return
	}
	for i := range jobs {
		if jobs[i].ID != setID {
			continue
		}
		if jobs[i].NextRun != nextRun || jobs[i].FoundInTime == nextRun {
			return
		}
		jobs[i].FoundInTime = nextRun
		if err := writeJobs(jobs); err != nil {
			writeDebugLog(fmt.Sprintf("Warning: could not record the run found in time: %v", err))
		}
		return
	}
}

// skipAfterScreenWait decides, for a scheduled run let go when the screen of
// a Modern Standby computer came on (standby_defer.go), whether it is now a
// missed run its schedule skips. The scheduler kept ticking in standby and
// found the run in time, but it could not start until someone opened the
// lid, maybe hours later: that is the run #181 asks to leave out. A run let
// go because it waited standbyWaitMax is not skipped, or a computer whose
// screen never comes on would never back up. True when it was skipped (and
// recorded).
func (a *App) skipAfterScreenWait(job ScheduledJob, now time.Time) bool {
	due, err := time.Parse(time.RFC3339, job.NextRun)
	if err != nil || !missedRunSkipped(job, due, now) {
		return false
	}
	writeDebugLog(fmt.Sprintf("[Wake] Backup Set %s: the screen came on at %s, more than %d minutes after the run due at %s", job.Name, clock(now), int(ranLateAfter/time.Minute), due.Format("Mon 15:04")))
	a.skipMissedRun(job, due, now)
	return true
}

// skipMissedRun records a missed run skipped (a Reports entry, a Message Log
// line, the debug log) and moves the set's next run on past now.
func (a *App) skipMissedRun(job ScheduledJob, due, now time.Time) {
	next := a.moveNextRunPast(job, now)
	nextText := "none"
	if t, err := time.Parse(time.RFC3339, next); err == nil {
		nextText = t.Format("Mon 15:04")
	}
	writeDebugLog(fmt.Sprintf("[Scheduler] %s: the run due at %s was missed (found due at %s): its schedule skips missed runs; next run %s",
		job.Name, due.Format("Mon 15:04"), clock(now), nextText))
	entry := JobHistory{
		ID:            fmt.Sprintf("%d", now.Unix()),
		Name:          job.Name,
		JobID:         job.ID,
		Timestamp:     now.Format(time.RFC3339),
		Status:        "skipped",
		BackupDirs:    job.BackupDirs,
		BackupID:      job.BackupID,
		UseVSS:        job.UseVSS,
		BackupType:    job.BackupType,
		Trigger:       "scheduled",
		Message:       fmt.Sprintf("Skipped: due at %s, the computer was off or asleep. This schedule skips missed runs.", due.Format("Mon 15:04")),
		MessageKey:    MsgMissedSkipped,
		MessageParams: msgParams{"due": due.Format(time.RFC3339)},
		logLine: &MessageLogEntry{Level: "info", MessageKey: MsgLogMissedSkipped, MessageParams: msgParams{"due": due.Format(time.RFC3339)},
			Message: fmt.Sprintf("the run due at %s was missed (the computer was off or asleep) and is skipped.", due.Format("Mon 15:04"))},
	}
	if err := a.AddJobHistory(entry); err != nil {
		writeDebugLog(fmt.Sprintf("Warning: Failed to add job history: %v", err))
	}
}

// moveNextRunPast sets the set's next run to its first time after now and
// returns it. Its last run is left as it is: nothing ran. Left alone when
// the set's next run has changed meanwhile (it was edited, or ran).
func (a *App) moveNextRunPast(job ScheduledJob, now time.Time) string {
	if a.delegated() {
		return ""
	}
	jobsFileMu.Lock()
	defer jobsFileMu.Unlock()
	jobs, err := a.GetScheduledJobs()
	if err != nil {
		// Never rewrite the jobs file from a failed read.
		writeDebugLog(fmt.Sprintf("Warning: could not move on the next run of %s: %v", job.Name, err))
		return ""
	}
	for i := range jobs {
		if jobs[i].ID != job.ID {
			continue
		}
		if jobs[i].NextRun != job.NextRun {
			return jobs[i].NextRun
		}
		setNextRun(&jobs[i], now)
		if err := writeJobs(jobs); err != nil {
			writeDebugLog(fmt.Sprintf("Warning: could not move on the next run of %s: %v", job.Name, err))
		}
		return jobs[i].NextRun
	}
	return ""
}
