package main

import (
	"testing"
	"time"
)

// A set saved without an id gets one in the app's form, never one another
// set already has.
func TestNewJobID(t *testing.T) {
	now := time.UnixMilli(1797540911129)
	if got := newJobID(nil, now); got != "1797540911129" {
		t.Errorf("no sets: got %q", got)
	}
	jobs := []ScheduledJob{{ID: "1797540911129"}, {ID: "1797540911130"}, {ID: "other"}}
	if got := newJobID(jobs, now); got != "1797540911131" {
		t.Errorf("ids taken: got %q", got)
	}
}
