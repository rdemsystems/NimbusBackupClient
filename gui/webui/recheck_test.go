package webui

import (
	"errors"
	"testing"
)

// countingAuth accepts one password and counts the checks it is asked for.
type countingAuth struct {
	ok    string
	calls int
	down  bool
}

func (c *countingAuth) Check(account, password string) (string, error) {
	c.calls++
	if c.down {
		return "", &UnavailableError{Reason: "no PAM here"}
	}
	if password == c.ok {
		return account, nil
	}
	return "", ErrBadPassword
}

func (c *countingAuth) Mode() string { return "system" }

// A password typed again in the app is held to the page's limits: after
// incorrect ones in a row the next of that account is not checked at all for
// a while (another account's is), and a computer where no password can be
// checked says so.
func TestRecheckPasswordLimits(t *testing.T) {
	auth := &countingAuth{ok: "right"}
	s := NewRecheck(Options{})
	if err := s.RecheckPassword(auth, "mick", "right", "test"); err != nil {
		t.Fatalf("the right password: %v", err)
	}
	if err := s.RecheckPassword(auth, "mick", "", "test"); err == nil {
		t.Fatal("an empty password was accepted")
	}
	for i := 0; i < lockoutThreshold; i++ {
		err := s.RecheckPassword(auth, "mick", "incorrect", "test")
		var ce *ConfirmError
		if !errors.As(err, &ce) || ce.Unavailable || ce.Message == "" {
			t.Fatalf("incorrect password %d: %v", i+1, err)
		}
	}
	before := auth.calls
	if err := s.RecheckPassword(auth, "mick", "right", "test"); err == nil {
		t.Fatal("a password was accepted straight after incorrect ones in a row")
	}
	if auth.calls != before {
		t.Errorf("a password was checked while the account was paused")
	}
	// Counted per account: another account on this computer is not paused.
	if err := s.RecheckPassword(auth, "alice", "right", "test"); err != nil {
		t.Errorf("another account paused by mick's incorrect passwords: %v", err)
	}

	down := &countingAuth{down: true}
	err := NewRecheck(Options{}).RecheckPassword(down, "mick", "right", "test")
	var ce *ConfirmError
	if !errors.As(err, &ce) || !ce.Unavailable {
		t.Errorf("no check here: %v", err)
	}
}
