package main

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"pbscommon"
)

// A run is stopped only when the context Stop cancels was cancelled, and it
// ended with an error; a failure of its own, or a time limit, is not a stop.
func TestStoppedByUser(t *testing.T) {
	readErr := errors.New("failed to extract archive x.pxar.didx: read header at offset 0: read cancelled")
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	timedOut, cancel2 := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel2()
	<-timedOut.Done()
	for _, c := range []struct {
		name string
		ctx  context.Context
		err  error
		want bool
	}{
		{"stopped", cancelled, readErr, true},
		{"finished before Stop took", cancelled, nil, false},
		{"failed on its own", context.Background(), readErr, false},
		{"time limit", timedOut, readErr, false},
		{"no context", nil, readErr, false},
	} {
		if got := stoppedByUser(c.ctx, c.err); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}

	// Stop (CancelRestore) cancels the context of the run that has its turn.
	run, ctx := newRestoreRun()
	run.start()
	defer run.done()
	if err := (&App{}).CancelRestore(); err != nil {
		t.Fatal(err)
	}
	if !stoppedByUser(ctx, readErr) {
		t.Error("a restore stopped with CancelRestore is not reported as stopped")
	}
}

// A stopped run goes to the Message Log as information and to the Reports
// tab as cancelled (shown as Stopped), a failed one as an error.
func TestStoppedRunOutcome(t *testing.T) {
	for _, c := range []struct {
		success, stopped bool
		level, status    string
	}{
		{true, false, "info", "success"},
		{false, true, "info", "cancelled"},
		{false, false, "error", "failed"},
	} {
		if l, s := stoppedRunOutcome(c.success, c.stopped); l != c.level || s != c.status {
			t.Errorf("success %v stopped %v: %s %s, want %s %s", c.success, c.stopped, l, s, c.level, c.status)
		}
	}
	if got := setOpStoppedMsg("Roll back", "Previous versions kept in /x."); got != "Roll back stopped by the user. Previous versions kept in /x." {
		t.Errorf("roll back message %q", got)
	}
	if got := setOpStoppedMsg("Undelete", ""); got != "Undelete stopped by the user." {
		t.Errorf("undelete message %q", got)
	}
}

// An undelete or roll back stopped with Stop says it was stopped, in its
// result and on the Reports tab, not that it failed with the engine's words;
// one that fails on its own still says it failed.
func TestSetRestoreStoppedByUser(t *testing.T) {
	useTempConfigDir(t)
	run := func(stop bool) (setOpResult, JobHistory) {
		t.Helper()
		a := &App{}
		done := make(chan setOpResult, 1)
		a.cliDone = done
		a.runSetRestore(setRestoreOp{
			Label: "Roll back: Docs", Kind: "rollback", BackupID: "host-docs",
			Prepare: func(ctx context.Context, _ func(float64, string), _ func(string, string)) ([]RestoreOptions, error) {
				if !stop {
					return nil, errors.New("disk full")
				}
				if err := a.CancelRestore(); err != nil {
					return nil, err
				}
				<-ctx.Done()
				return nil, fmt.Errorf("read header at offset 0: read cancelled")
			},
			Finish: func(bool, []pbscommon.PXARExtractedFile, error) string {
				return "Previous versions kept in /x."
			},
		})
		var res setOpResult
		select {
		case res = <-done:
		case <-time.After(30 * time.Second):
			t.Fatal("the run did not end")
		}
		h, err := a.GetJobHistory()
		if err != nil || len(h) == 0 {
			t.Fatalf("history %v %v", h, err)
		}
		return res, h[0]
	}

	res, h := run(true)
	if res.success || res.message != "Roll back stopped by the user. Previous versions kept in /x." {
		t.Errorf("stopped: %+v", res)
	}
	if h.Status != "cancelled" || h.Message != res.message {
		t.Errorf("stopped history: %q %q", h.Status, h.Message)
	}

	res, h = run(false)
	if res.success || res.message != "Roll back failed: disk full. Previous versions kept in /x." {
		t.Errorf("failed: %+v", res)
	}
	if h.Status != "failed" {
		t.Errorf("failed history: %q", h.Status)
	}
}

// A roll back that completed but left files it could not set aside (or
// details out) completes with warnings: amber on Reports, with the count,
// never a plain success.
func TestSetRestoreCompletedWithWarnings(t *testing.T) {
	useTempConfigDir(t)
	a := &App{}
	done := make(chan setOpResult, 1)
	a.cliDone = done
	a.runSetRestore(setRestoreOp{
		Label: "Roll back: Docs", Kind: "rollback", BackupID: "host-docs",
		Prepare: func(context.Context, func(float64, string), func(string, string)) ([]RestoreOptions, error) {
			return nil, nil
		},
		Finish: func(bool, []pbscommon.PXARExtractedFile, error) string {
			return "Previous versions kept in /x."
		},
		Warnings: func() string { return "2 files could not be set aside and were left as they are" },
	})
	var res setOpResult
	select {
	case res = <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the run did not end")
	}
	want := "Roll back completed with warnings: 2 files could not be set aside and were left as they are. See the log. Previous versions kept in /x."
	if !res.success || res.message != want {
		t.Errorf("result: %+v", res)
	}
	h, err := a.GetJobHistory()
	if err != nil || len(h) == 0 || h[0].Status != "warning" || h[0].Message != want {
		t.Fatalf("history %+v %v", h, err)
	}
	w := &RestoreWarnings{DetailsRefused: 2}
	if got := w.Message("Restore"); got != "Restore completed with warnings: details were not put back on 2 entries. See the log." {
		t.Errorf("details message %q", got)
	}
	if restoreWarningsOf(fmt.Errorf("wrapped: %w", w)) != w || restoreWarningsOf(errors.New("x")) != nil {
		t.Error("restoreWarningsOf")
	}
}
