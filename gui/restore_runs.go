package main

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// Each restore, undelete and roll back is a run with its own id and its own
// cancel, registered before it waits for its turn (operation_queue.go), so
// Stop on its card stops that run, whether it is still waiting or already
// running, and never another. The page learns the id from the call that
// starts the run and from the "run" field of its restore:progress and
// restore:complete events.

type restoreRun struct {
	id      string
	cancel  context.CancelFunc
	mu      sync.Mutex
	started bool // has its turn (no longer waiting)
}

var restoreRuns struct {
	sync.Mutex
	seq  uint64
	runs map[string]*restoreRun
}

// restoreRunPrefix keeps ids from an earlier start of the process apart from
// this one's, for a page that stayed open across a restart.
var restoreRunPrefix = fmt.Sprintf("%x", time.Now().UnixNano())

// newRestoreRun registers a run and returns it with the context its Stop
// cancels. Call done when the run ends, whatever the outcome.
func newRestoreRun() (*restoreRun, context.Context) {
	ctx, cancel := context.WithCancel(context.Background())
	restoreRuns.Lock()
	defer restoreRuns.Unlock()
	restoreRuns.seq++
	r := &restoreRun{id: fmt.Sprintf("%s-%d", restoreRunPrefix, restoreRuns.seq), cancel: cancel}
	if restoreRuns.runs == nil {
		restoreRuns.runs = map[string]*restoreRun{}
	}
	restoreRuns.runs[r.id] = r
	return r, ctx
}

// start marks the run as having its turn.
func (r *restoreRun) start() {
	r.mu.Lock()
	r.started = true
	r.mu.Unlock()
}

func (r *restoreRun) isStarted() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.started
}

// done takes the run off the register; only this run, never another.
func (r *restoreRun) done() {
	restoreRuns.Lock()
	if restoreRuns.runs[r.id] == r {
		delete(restoreRuns.runs, r.id)
	}
	restoreRuns.Unlock()
	r.cancel()
}

// cancelRestoreRun stops the run with id, waiting or running. False when no
// such run is on the register (it has ended).
func cancelRestoreRun(id string) bool {
	restoreRuns.Lock()
	r := restoreRuns.runs[id]
	restoreRuns.Unlock()
	if r == nil {
		return false
	}
	r.cancel()
	return true
}

// cancelStartedRestoreRuns stops every run that has its turn (at most one, as
// restores take turns), not those still waiting: CancelRestore without a run
// id, as before runs had ids.
func cancelStartedRestoreRuns() int {
	restoreRuns.Lock()
	var list []*restoreRun
	for _, r := range restoreRuns.runs {
		list = append(list, r)
	}
	restoreRuns.Unlock()
	n := 0
	for _, r := range list {
		if r.isStarted() {
			r.cancel()
			n++
		}
	}
	return n
}

// CancelRestore requests a graceful stop of the restore, undelete or roll
// back that is running (not those waiting for their turn), and of a roll
// back waiting for the backup it started. Kept for callers that do not know
// the run; the page's Stop uses CancelRestoreRun.
func (a *App) CancelRestore() error {
	if cancelPendingSetOp() {
		writeDebugLog("CancelRestore: cancelled a roll back waiting for its backup")
	}
	if cancelStartedRestoreRuns() > 0 {
		writeDebugLog("CancelRestore: cancellation requested for running restore")
		return nil
	}
	writeDebugLog("CancelRestore: no restore running (or already cancelled)")
	return nil
}

// CancelRestoreRun stops the restore, undelete or roll back with id (from
// the call that started it, or the "run" field of its events), whether it is
// running or still waiting for its turn. A run that has ended already is not
// an error: there is nothing left to stop.
func (a *App) CancelRestoreRun(id string) error {
	if id == "" {
		return a.CancelRestore()
	}
	if cancelRestoreRun(id) {
		writeDebugLog(fmt.Sprintf("CancelRestoreRun: cancellation requested for run %s", id))
	} else {
		writeDebugLog(fmt.Sprintf("CancelRestoreRun: run %s has ended already", id))
	}
	return nil
}
