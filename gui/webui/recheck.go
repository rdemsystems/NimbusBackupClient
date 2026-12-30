package webui

import (
	"encoding/base64"
	"time"
)

// A password typed again outside the page: the desktop app asks for the
// signed-in account's own password before a run on a system folder or the
// root of a drive (the app's "Only these folders"). It is checked as a
// password typed again on the page is (confirmPassword): the same size
// limit, the same checks at a time, the same pauses after incorrect ones,
// and pam_faillock's count, so a password typed again never makes the
// attempt that locks the account.

// RecheckIP is the address the app's passwords typed again come from, for
// the system's sign-in and the access log: this computer's own. They are
// counted per account (recheckKey).
const RecheckIP = "127.0.0.1"

// NewRecheck is a Server that serves nothing and only checks passwords
// typed again in the app (RecheckPassword), with o's Faillock, RefusalFloor,
// Log, Debug and Now; the rest of o is not used.
func NewRecheck(o Options) *Server {
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Server{
		o:        o,
		sess:     newSessions(DefaultIdle, o.Now),
		lock:     newLockout(o.Now),
		acct:     newAccountLockout(o.Now),
		kb:       newKnownLockout(o.Now),
		fails:    &failTimes{m: map[string][]time.Time{}},
		running:  &inflight{m: map[string]int{}},
		hub:      newHub(),
		checks:   make(chan struct{}, maxParallelChecks),
		ipChecks: map[string]int{},
		stop:     make(chan struct{}),
	}
}

// RecheckPassword checks the password of account typed again in the app,
// by auth (the computer's sign-in with the settings' administrator groups),
// for what (a few words for the access log). A refusal is a *ConfirmError,
// whose Message is the answer for the person (Unavailable when no password
// can be checked on this computer).
func (s *Server) RecheckPassword(auth Authenticator, account, password, what string) error {
	sent := base64.StdEncoding.EncodeToString([]byte(password))
	_, err := s.confirmPasswordWith(auth, sent, account, RecheckIP, recheckKey(account), "app", what)
	return err
}

// recheckKey is what the app's passwords typed again are counted under in
// place of an address: the account, so that one account's incorrect
// passwords pause that account's checks only, not every account's on this
// computer. The account's own lock on the web counts them as well.
func recheckKey(account string) string {
	return "app " + acctKey(account)
}
