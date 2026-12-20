package main

import (
	"context"
	"errors"
)

// A restore, undelete or roll back the user stopped with Stop did not fail:
// it is reported as stopped (in the status line, the Message Log, the Reports
// tab and the notification), never as an error with the engine's own words
// for it ("read cancelled").

// restoreStoppedMsg is the message of a restore the user stopped.
const restoreStoppedMsg = "Restore stopped by the user."

// stoppedByUser reports whether a run that ended with err was stopped: the
// context Stop cancels (newRestoreContext, cancelPendingSetOp) was cancelled.
// A run that failed on its own, before or without Stop, is not.
func stoppedByUser(ctx context.Context, err error) bool {
	return err != nil && ctx != nil && errors.Is(ctx.Err(), context.Canceled)
}

// setOpStoppedMsg is the message of an undelete or a roll back (what) the
// user stopped, with what the run adds (extra: for a roll back, where the
// versions it replaced were kept).
func setOpStoppedMsg(what, extra string) string {
	msg := what + " stopped by the user."
	if extra != "" {
		msg += " " + extra
	}
	return msg
}

// stoppedRunOutcome is how a finished run is recorded: the Message Log's
// level and the Reports tab's status ("cancelled" shows there as Stopped).
func stoppedRunOutcome(success, stopped bool) (level, status string) {
	switch {
	case success:
		return "info", "success"
	case stopped:
		return "info", "cancelled"
	default:
		return "error", "failed"
	}
}
