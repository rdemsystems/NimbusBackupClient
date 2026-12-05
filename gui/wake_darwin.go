//go:build darwin

package main

import (
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// On macOS the power manager wakes the Mac at a time given to it with
// "pmset schedule wake" (root only: the background service runs as root).
// Each wake is named after the program (the owner), so the service cancels
// its own and never another program's. A wake event is kept by the system
// until it comes due or is cancelled, also across a restart of the service:
// the first time the service sets one, it cancels the ones an earlier run of
// the service left behind.
//
// What macOS does at that time depends on the Mac: one asleep wakes; one shut
// down stays off (that needs "pmset repeat poweron", which this does not
// set); a laptop with its lid closed and no external display may only wake
// for a moment in the dark and sleep again, above all on battery. While a
// backup runs, caffeinate keeps the Mac awake (sleep_darwin.go).

// pmsetTime is how pmset reads and writes a date and time.
const pmsetTime = "01/02/06 15:04:05"

// runPmset runs pmset; a variable so the tests can stand in for it.
var runPmset = func(args ...string) (string, error) {
	out, err := exec.Command("/usr/bin/pmset", args...).CombinedOutput() // #nosec G204 -- fixed program, arguments built here
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return string(out), fmt.Errorf("pmset %s: %s", strings.Join(args, " "), msg)
	}
	return string(out), nil
}

// wakeOwner names this program's wake events in pmset's list.
func wakeOwner() string { return product().ShortTitle }

var staleWakesCleared sync.Once

func platformArmWakeTimer(at time.Time) (func(), error) {
	staleWakesCleared.Do(cancelOwnWakes)
	when := at.Local().Format(pmsetTime)
	if _, err := runPmset("schedule", "wake", when, wakeOwner()); err != nil {
		return nil, err
	}
	return func() {
		if _, err := runPmset("schedule", "cancel", "wake", when, wakeOwner()); err != nil {
			// It may have come due (and gone) already.
			writeDebugLog(fmt.Sprintf("[Wake] %v", err))
		}
	}, nil
}

// pmsetSchedRe matches one wake event of "pmset -g sched":
//
//	[0]  wake at 12/06/2026 01:58:00 by 'Salvanza'
var pmsetSchedRe = regexp.MustCompile(`wake at (\d\d/\d\d/\d{2,4}) (\d\d:\d\d:\d\d) by '([^']*)'`)

// ownWakes lists the wake times in pmset's list that are this program's.
func ownWakes(sched string) []time.Time {
	var out []time.Time
	for _, m := range pmsetSchedRe.FindAllStringSubmatch(sched, -1) {
		if m[3] != wakeOwner() {
			continue
		}
		layout := "01/02/2006 15:04:05"
		if len(m[1]) == 8 {
			layout = pmsetTime
		}
		if t, err := time.ParseInLocation(layout, m[1]+" "+m[2], time.Local); err == nil {
			out = append(out, t)
		}
	}
	return out
}

// cancelOwnWakes cancels the wake events an earlier run of the service left.
func cancelOwnWakes() {
	sched, err := runPmset("-g", "sched")
	if err != nil {
		return
	}
	for _, t := range ownWakes(sched) {
		if _, err := runPmset("schedule", "cancel", "wake", t.Format(pmsetTime), wakeOwner()); err == nil {
			writeDebugLog("[Wake] cancelled a wake left from before: " + t.Format(time.RFC3339))
		}
	}
}

// platformSyncWakeAlarm: the wake event stays with the power manager while
// the Mac sleeps; there is nothing to write again.
func platformSyncWakeAlarm() {}

func platformWakeTimerInfo() WakeTimerInfo {
	return WakeTimerInfo{Supported: true, OnMains: true, OnBattery: true,
		Note: "macOS wakes a sleeping Mac with pmset schedule; a Mac that is shut down stays off, and a laptop with its lid closed may not stay awake on battery"}
}

// platformOpenWakePlan: macOS has no setting that stops a scheduled wake.
func platformOpenWakePlan() (wakePlan, wakePlanWriter, error) {
	return nil, nil, fmt.Errorf("there is no power plan setting for wake timers on this system")
}
