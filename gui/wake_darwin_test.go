//go:build darwin

package main

import (
	"strings"
	"testing"
	"time"
)

// pmset -g sched as macOS 15 prints it: only this program's wakes are taken.
func TestOwnWakes(t *testing.T) {
	sched := "Scheduled power events:\n" +
		" [0]  wake at 12/31/2030 03:00:00 by '" + wakeOwner() + "'\n" +
		" [1]  wake at 01/02/2031 04:05:06 by 'SomethingElse'\n" +
		" [2]  wake at 01/03/31 05:06:07 by '" + wakeOwner() + "'\n"
	got := ownWakes(sched)
	if len(got) != 2 {
		t.Fatalf("got %v, want two", got)
	}
	if want := time.Date(2030, 12, 31, 3, 0, 0, 0, time.Local); !got[0].Equal(want) {
		t.Errorf("first = %v, want %v", got[0], want)
	}
	if want := time.Date(2031, 1, 3, 5, 6, 7, 0, time.Local); !got[1].Equal(want) {
		t.Errorf("second = %v, want %v", got[1], want)
	}
}

// The wake is set and cancelled with the same time and owner.
func TestArmWakeTimerCallsPmset(t *testing.T) {
	var calls []string
	old := runPmset
	runPmset = func(args ...string) (string, error) {
		calls = append(calls, strings.Join(args, " "))
		return "", nil
	}
	defer func() { runPmset = old }()
	at := time.Date(2030, 12, 31, 3, 0, 0, 0, time.Local)
	cancel, err := platformArmWakeTimer(at)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	want := []string{"schedule wake 12/31/30 03:00:00 " + wakeOwner(), "schedule cancel wake 12/31/30 03:00:00 " + wakeOwner()}
	// The first arm also reads the list once (pmset -g sched) to clear old wakes.
	if len(calls) == 3 && calls[0] == "-g sched" {
		calls = calls[1:]
	}
	if strings.Join(calls, "|") != strings.Join(want, "|") {
		t.Errorf("pmset calls %q, want %q", calls, want)
	}
}

func TestParseHIDIdle(t *testing.T) {
	d, ok := parseHIDIdle(`    | |     "HIDIdleTime" = 343120032470` + "\n")
	if !ok || d != 343120032470*time.Nanosecond {
		t.Errorf("got %v %v", d, ok)
	}
	if _, ok := parseHIDIdle("nothing"); ok {
		t.Error("no HIDIdleTime must not parse")
	}
}

// On the Mac itself: the console's owner, the idle time and the power
// assertion work without cgo.
func TestDarwinPlatformProbes(t *testing.T) {
	if _, ok := platformSignedInSessions(); !ok {
		t.Error("platformSignedInSessions: /dev/console not readable")
	}
	if _, ok := platformLastUserInput(); !ok {
		t.Error("platformLastUserInput: no HIDIdleTime from ioreg")
	}
	release, err := platformAcquireSleepLock("test")
	if err != nil {
		t.Fatalf("platformAcquireSleepLock: %v", err)
	}
	release()
}
