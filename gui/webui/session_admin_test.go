package webui

import (
	"testing"
	"time"
)

// A session keeps whether its account is an administrator, as the sign-in
// said; the calls take it from there (Caller.Admin).
func TestSessionKeepsAdmin(t *testing.T) {
	s := newSessions(time.Hour, time.Now)
	started, _, _ := s.BeginSID("", "alice", "", false, "10.0.0.8", "ua", false)
	if started == nil || started.Admin {
		t.Fatalf("an account that is not an administrator: %+v", started)
	}
	started, _, _ = s.Begin(started.ID, "admin", "10.0.0.8", "ua", false)
	if started == nil || !started.Admin {
		t.Fatalf("an administrator: %+v", started)
	}
	if c := NewCaller("admin", "10.0.0.8", nil, nil); !c.Admin {
		t.Fatal("NewCaller is not an administrator's")
	}
}
