package webui

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"sync"
	"time"
)

// Session is the one live web session.
type Session struct {
	ID        string
	CSRF      string
	Account   string
	IP        string
	UserAgent string
	Started   time.Time
	// LastActive is the last time the person used the page (sign-in, or an
	// activity report from the page): background polling does not count.
	LastActive time.Time
}

// ClosedNote says why a session ended, for the browser that held it.
type ClosedNote struct {
	At time.Time `json:"at"`
	// Reason is "force" (another sign-in took over), "idle", "signout" or
	// "stopped" (the web interface stopped).
	Reason string `json:"reason"`
	// ByIP and ByAccount are the sign-in that took over (Reason "force").
	ByIP      string `json:"ip,omitempty"`
	ByAccount string `json:"account,omitempty"`
}

// closedKeep is how long a closed session's note is kept for its browser.
const closedKeep = 24 * time.Hour

// maxClosedNotes bounds the notes kept.
const maxClosedNotes = 64

type closedEntry struct {
	note    ClosedNote
	expires time.Time
}

// sessions holds the one live session and the notes of the sessions that
// ended. Only one session lives at a time: a second sign-in must take over
// (force), which ends the first.
type sessions struct {
	mu     sync.Mutex
	cur    *Session
	closed map[string]closedEntry
	idle   time.Duration
	now    func() time.Time
}

func newSessions(idle time.Duration, now func() time.Time) *sessions {
	if now == nil {
		now = time.Now
	}
	return &sessions{closed: map[string]closedEntry{}, idle: idle, now: now}
}

func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand does not fail on supported systems
	}
	return hex.EncodeToString(b)
}

func sameToken(a, b string) bool {
	return a != "" && len(a) == len(b) && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// expireLocked ends the live session if it has been idle too long, and
// returns it when it did.
func (s *sessions) expireLocked() *Session {
	if s.cur == nil || s.idle <= 0 || s.now().Sub(s.cur.LastActive) < s.idle {
		return nil
	}
	ended := s.cur
	s.closeLocked(ended, ClosedNote{At: s.now(), Reason: "idle"})
	return ended
}

func (s *sessions) closeLocked(sess *Session, note ClosedNote) {
	if s.cur == sess {
		s.cur = nil
	}
	now := s.now()
	for id, e := range s.closed {
		if now.After(e.expires) {
			delete(s.closed, id)
		}
	}
	if len(s.closed) >= maxClosedNotes {
		var oldest string
		for id, e := range s.closed {
			if oldest == "" || e.expires.Before(s.closed[oldest].expires) {
				oldest = id
			}
		}
		delete(s.closed, oldest)
	}
	s.closed[sess.ID] = closedEntry{note: note, expires: now.Add(closedKeep)}
}

// Expire ends the live session if it has been idle too long, returning it
// (for the access log) when it did.
func (s *sessions) Expire() *Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.expireLocked()
}

// Lookup finds the live session with id. When there is none, it returns the
// note of the session id was, if it ended, and the session that idled out
// just now, if this lookup ended it.
func (s *sessions) Lookup(id string) (cur *Session, note *ClosedNote, idled *Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idled = s.expireLocked()
	if id == "" {
		return nil, nil, idled
	}
	if s.cur != nil && sameToken(s.cur.ID, id) {
		c := *s.cur
		return &c, nil, idled
	}
	if e, ok := s.closed[id]; ok && s.now().Before(e.expires) {
		n := e.note
		return nil, &n, idled
	}
	return nil, nil, idled
}

// Current is a copy of the live session, if any.
func (s *sessions) Current() *Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked()
	if s.cur == nil {
		return nil
	}
	c := *s.cur
	return &c
}

// Begin starts a session for a sign-in that has been checked. While another
// session lives (not the one the browser already holds, ownID), it returns
// that session and starts nothing unless force is set; with force it ends
// that session (returned as replaced) and starts the new one.
func (s *sessions) Begin(ownID, account, ip, ua string, force bool) (started, conflict, replaced *Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked()
	now := s.now()
	if s.cur != nil {
		if !sameToken(s.cur.ID, ownID) && !force {
			c := *s.cur
			return nil, &c, nil
		}
		old := s.cur
		if sameToken(old.ID, ownID) {
			// The same browser signing in again: a fresh session (new ID,
			// no fixation), the old one simply ends.
			s.closeLocked(old, ClosedNote{At: now, Reason: "signout"})
		} else {
			s.closeLocked(old, ClosedNote{At: now, Reason: "force", ByIP: ip, ByAccount: account})
			c := *old
			replaced = &c
		}
	}
	s.cur = &Session{ID: randomToken(), CSRF: randomToken(), Account: account, IP: ip, UserAgent: ua, Started: now, LastActive: now}
	c := *s.cur
	return &c, nil, replaced
}

// Touch records activity on the live session id.
func (s *sessions) Touch(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.expireLocked() != nil || s.cur == nil || !sameToken(s.cur.ID, id) {
		return false
	}
	s.cur.LastActive = s.now()
	return true
}

// End ends the live session id with reason, returning it if it lived.
func (s *sessions) End(id, reason string) *Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur == nil || !sameToken(s.cur.ID, id) {
		return nil
	}
	ended := s.cur
	s.closeLocked(ended, ClosedNote{At: s.now(), Reason: reason})
	return ended
}

// lockout slows down password guessing, per client address: after
// lockoutThreshold wrong passwords in a row each further wrong one starts a
// pause, twice as long as the last, up to lockoutMax.
type lockout struct {
	mu  sync.Mutex
	m   map[string]*ipFails
	now func() time.Time
}

type ipFails struct {
	count int
	until time.Time
	last  time.Time
}

const (
	lockoutThreshold = 5
	lockoutBase      = 30 * time.Second
	lockoutMax       = 15 * time.Minute
	lockoutForget    = 24 * time.Hour
	lockoutMaxIPs    = 4096
)

func newLockout(now func() time.Time) *lockout {
	if now == nil {
		now = time.Now
	}
	return &lockout{m: map[string]*ipFails{}, now: now}
}

// Wait is how long ip must still wait before it may try again (0: now).
func (l *lockout) Wait(ip string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	f := l.m[ip]
	if f == nil {
		return 0
	}
	if d := f.until.Sub(l.now()); d > 0 {
		return d
	}
	return 0
}

// Fail counts a wrong password from ip. It returns the pause it starts, or 0
// while ip is still under the threshold.
func (l *lockout) Fail(ip string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.tidyLocked(now)
	f := l.m[ip]
	if f == nil {
		f = &ipFails{}
		l.m[ip] = f
	}
	f.count++
	f.last = now
	if f.count < lockoutThreshold {
		return 0
	}
	d := lockoutBase
	for i := lockoutThreshold; i < f.count && d < lockoutMax; i++ {
		d *= 2
	}
	if d > lockoutMax {
		d = lockoutMax
	}
	f.until = now.Add(d)
	return d
}

// Succeed clears ip's count after a right password.
func (l *lockout) Succeed(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.m, ip)
}

func (l *lockout) tidyLocked(now time.Time) {
	for ip, f := range l.m {
		if now.Sub(f.last) > lockoutForget && !now.Before(f.until) {
			delete(l.m, ip)
		}
	}
	for len(l.m) >= lockoutMaxIPs {
		var oldest string
		for ip, f := range l.m {
			if oldest == "" || f.last.Before(l.m[oldest].last) {
				oldest = ip
			}
		}
		delete(l.m, oldest)
	}
}
