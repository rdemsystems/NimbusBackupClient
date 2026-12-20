package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"pbscommon"
)

// Each run has its own Stop: stopping one, or ending one, leaves the others
// alone; CancelRestore without an id stops only the run that has its turn.
func TestRestoreRunsOwnStop(t *testing.T) {
	r1, ctx1 := newRestoreRun()
	r2, ctx2 := newRestoreRun()
	if r1.id == r2.id {
		t.Fatalf("two runs with id %s", r1.id)
	}
	r1.start()

	// Without an id: the running one, not the one waiting.
	if err := (&App{}).CancelRestore(); err != nil {
		t.Fatal(err)
	}
	if ctx1.Err() == nil || ctx2.Err() != nil {
		t.Fatalf("CancelRestore: running %v, waiting %v", ctx1.Err(), ctx2.Err())
	}

	// The second run ending does not take the first off the register.
	r3, ctx3 := newRestoreRun()
	r2.done()
	if !cancelRestoreRun(r3.id) || ctx3.Err() == nil {
		t.Fatal("a run ending took another off the register")
	}
	if cancelRestoreRun(r2.id) {
		t.Fatal("a run that ended is still on the register")
	}
	if err := (&App{}).CancelRestoreRun(r2.id); err != nil {
		t.Fatalf("Stop of a run that has ended: %v", err)
	}
	r1.done()
	r3.done()
}

// holdExclusive takes the operation slot as a roll back would, so the next
// set operation has to wait; release it with the returned func.
func holdExclusive(t *testing.T) func() {
	t.Helper()
	h, err := acquireOperation(context.Background(), opRequest{name: "Other roll back", kind: opExclusive}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return h.Release
}

// setOpRig runs an undelete through runSetRestore with the CLI's channels and
// tells when it is queued.
type setOpRig struct {
	a      *App
	done   chan setOpResult
	queued chan struct{}
}

func newSetOpRig() *setOpRig {
	r := &setOpRig{a: &App{}, done: make(chan setOpResult, 1), queued: make(chan struct{}, 1)}
	r.a.cliDone = r.done
	r.a.cliProgress = func(_ float64, msg string) {
		if strings.HasPrefix(msg, "Queued: ") {
			select {
			case r.queued <- struct{}{}:
			default:
			}
		}
	}
	return r
}

func (r *setOpRig) wait(t *testing.T, what string, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(30 * time.Second):
		t.Fatalf("%s did not happen", what)
	}
}

func (r *setOpRig) result(t *testing.T) setOpResult {
	t.Helper()
	select {
	case res := <-r.done:
		return res
	case <-time.After(30 * time.Second):
		t.Fatal("the run did not end")
	}
	return setOpResult{}
}

// Stop on a run still waiting for its turn stops that run and not the one
// running (review item: it used to stop the running one and leave the
// waiting one to start later).
func TestStopWaitingRun(t *testing.T) {
	useTempConfigDir(t)
	running, runningCtx := newRestoreRun()
	running.start()
	defer running.done()
	release := holdExclusive(t)
	defer release()

	r := newSetOpRig()
	prepared := false
	id := r.a.runSetRestore(setRestoreOp{
		Label: "Undelete: Docs (1 files)", Kind: "undelete", BackupID: "host-docs",
		Prepare: func(context.Context, func(float64, string), func(string, string)) ([]RestoreOptions, error) {
			prepared = true
			return nil, nil
		},
	})
	r.wait(t, "queueing", r.queued)
	if err := r.a.CancelRestoreRun(id); err != nil {
		t.Fatal(err)
	}
	res := r.result(t)
	if res.success || res.message != "Undelete stopped by the user." || prepared {
		t.Fatalf("waiting run after its Stop: %+v, prepared %v", res, prepared)
	}
	if runningCtx.Err() != nil {
		t.Fatal("Stop of a waiting run stopped the running one")
	}
	if !cancelRestoreRun(running.id) {
		t.Fatal("the running run was taken off the register")
	}
}

// CancelRestore without an id while a run waits stops the running one only:
// the waiting one starts when the slot is free.
func TestCancelRestoreLeavesWaitingRun(t *testing.T) {
	useTempConfigDir(t)
	running, runningCtx := newRestoreRun()
	running.start()
	defer running.done()
	release := holdExclusive(t)

	r := newSetOpRig()
	r.a.runSetRestore(setRestoreOp{
		Label: "Undelete: Docs (1 files)", Kind: "undelete", BackupID: "host-docs",
		Prepare: func(context.Context, func(float64, string), func(string, string)) ([]RestoreOptions, error) {
			return nil, nil
		},
	})
	r.wait(t, "queueing", r.queued)
	if err := r.a.CancelRestore(); err != nil {
		t.Fatal(err)
	}
	if runningCtx.Err() == nil {
		t.Fatal("CancelRestore did not stop the running run")
	}
	select {
	case res := <-r.done:
		t.Fatalf("the waiting run ended: %+v", res)
	case <-time.After(200 * time.Millisecond):
	}
	release()
	if res := r.result(t); !res.success {
		t.Fatalf("the waiting run, once it had its turn: %+v", res)
	}
}

// A roll back whose backup before it fails never takes the slot, and leaves
// a restore running beside it alone: not stopped, still on the register
// (review item: it cancelled the running restore, which then said it was
// stopped by the user, and cleared its Stop).
func TestRollbackBackupFailedLeavesOtherRun(t *testing.T) {
	useTempConfigDir(t)
	running, runningCtx := newRestoreRun()
	running.start()
	defer running.done()

	r := newSetOpRig()
	r.a.runSetRestore(setRestoreOp{
		Label: "Roll back: Docs", Kind: "rollback", BackupID: "host-docs",
		BeforeSlot: func(context.Context, func(float64, string), func(string, string)) error {
			return errors.New("the backup failed")
		},
		Prepare: func(context.Context, func(float64, string), func(string, string)) ([]RestoreOptions, error) {
			t.Error("prepared after the backup failed")
			return nil, nil
		},
		Finish: func(bool, []pbscommon.PXARExtractedFile, error) string { return "" },
	})
	res := r.result(t)
	if res.success || !strings.HasPrefix(res.message, "Roll back failed: the backup failed") {
		t.Fatalf("roll back: %+v", res)
	}
	if runningCtx.Err() != nil {
		t.Fatal("the failed roll back stopped the running restore")
	}
	if !cancelRestoreRun(running.id) || runningCtx.Err() == nil {
		t.Fatal("the failed roll back took the running restore's Stop away")
	}
}
