package webui

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/netip"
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

// lockout slows down password guessing. Per client address (an IPv6
// address by its /64, which one computer usually holds whole): after
// lockoutThreshold wrong passwords in a row each further wrong one starts a
// pause, twice as long as the last, up to lockoutMax. A check counts from
// the moment it starts (Begin), so parallel requests cannot all be checked
// before the first wrong one is counted: an address gets no more checks at
// once than it has tries left, and one at a time once it has been paused.
// Over every address together, at most globalFailLimit wrong passwords a
// minute are checked; beyond that every sign-in waits.
type lockout struct {
	mu  sync.Mutex
	m   map[string]*ipFails
	now func() time.Time
	// recent are the times of the last wrong passwords from any address,
	// oldest first, at most globalFailLimit of them.
	recent []time.Time
	// base is the first pause; each further one doubles, up to lockoutMax,
	// unless flat (every pause is base).
	base time.Duration
	flat bool
}

type ipFails struct {
	count   int
	pending int
	until   time.Time
	last    time.Time
}

const (
	lockoutThreshold = 5
	lockoutBase      = 30 * time.Second
	lockoutMax       = 15 * time.Minute
	lockoutForget    = 24 * time.Hour
	lockoutMaxIPs    = 4096
	// globalFailLimit wrong passwords a minute over every address together.
	globalFailLimit  = 30
	globalFailWindow = time.Minute
	// busyWait is what a refused parallel attempt is told to wait.
	busyWait = 2 * time.Second
	// accountPause is every pause of an account (newAccountLockout): short
	// and flat, so guesses aimed at an account cannot keep its own
	// administrator out for long.
	accountPause = time.Minute
)

func newLockout(now func() time.Time) *lockout {
	if now == nil {
		now = time.Now
	}
	return &lockout{m: map[string]*ipFails{}, now: now, base: lockoutBase}
}

// newAccountLockout is the lockout per account name: the same count, but
// each pause is accountPause, never longer.
func newAccountLockout(now func() time.Time) *lockout {
	l := newLockout(now)
	l.base, l.flat = accountPause, true
	return l
}

// lockKey is the address a lockout counts for: an IPv4 address itself, an
// IPv6 address by its /64 (a computer can pick any address in its /64).
func lockKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	a = a.Unmap()
	if a.Is4() {
		return a.String()
	}
	p, err := a.Prefix(64)
	if err != nil {
		return ip
	}
	return p.String()
}

// Begin starts a password check for ip. It returns 0 when the check may go
// ahead (End must follow), or how long ip must wait first.
func (l *lockout) Begin(ip string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	key := lockKey(ip)
	f := l.m[key]
	if f != nil {
		if d := f.until.Sub(now); d > 0 {
			return d
		}
	}
	if d := l.globalWaitLocked(now); d > 0 {
		return d
	}
	if f != nil {
		allowed := lockoutThreshold - f.count
		if allowed < 1 {
			allowed = 1 // paused before: one try at a time after the pause
		}
		if f.pending >= allowed {
			return busyWait
		}
	} else {
		if !l.tidyLocked(now) {
			return busyWait // every address kept is locked out: nothing is forgotten early
		}
		f = &ipFails{last: now}
		l.m[key] = f
	}
	f.pending++
	return 0
}

// End ends a check Begin allowed: ok for a right password, which clears
// ip's count. For a wrong one it returns the pause it starts, or 0 while ip
// is still under the threshold.
func (l *lockout) End(ip string, ok bool) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	key := lockKey(ip)
	f := l.m[key]
	if f == nil {
		f = &ipFails{}
		l.m[key] = f
	}
	if f.pending > 0 {
		f.pending--
	}
	if ok {
		f.count = 0
		f.until = time.Time{}
		if f.pending == 0 {
			delete(l.m, key)
		}
		return 0
	}
	f.count++
	f.last = now
	l.recent = append(l.recent, now)
	if len(l.recent) > globalFailLimit {
		l.recent = l.recent[len(l.recent)-globalFailLimit:]
	}
	if f.count < lockoutThreshold {
		return 0
	}
	d := l.base
	for i := lockoutThreshold; !l.flat && i < f.count && d < lockoutMax; i++ {
		d *= 2
	}
	if d > lockoutMax {
		d = lockoutMax
	}
	f.until = now.Add(d)
	return d
}

// Cancel ends a check Begin allowed that could not be made (sign-in not
// available): it counts neither way.
func (l *lockout) Cancel(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	key := lockKey(ip)
	if f := l.m[key]; f != nil && f.pending > 0 {
		f.pending--
		if f.pending == 0 && f.count == 0 && f.until.IsZero() {
			delete(l.m, key)
		}
	}
}

// Wait is how long ip must still wait before it may try again (0: now).
func (l *lockout) Wait(ip string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if f := l.m[lockKey(ip)]; f != nil {
		if d := f.until.Sub(now); d > 0 {
			return d
		}
	}
	return l.globalWaitLocked(now)
}

// globalWaitLocked is how long until fewer than globalFailLimit wrong
// passwords fall in the last minute.
func (l *lockout) globalWaitLocked(now time.Time) time.Duration {
	if len(l.recent) < globalFailLimit {
		return 0
	}
	if d := l.recent[0].Add(globalFailWindow).Sub(now); d > 0 {
		return d
	}
	return 0
}

// tidyLocked forgets addresses not seen for a day, then makes room for a new
// one by forgetting the longest unseen address that is neither paused nor
// being checked. It reports false when there is no room.
func (l *lockout) tidyLocked(now time.Time) bool {
	for key, f := range l.m {
		if now.Sub(f.last) > lockoutForget && !now.Before(f.until) && f.pending == 0 {
			delete(l.m, key)
		}
	}
	for len(l.m) >= lockoutMaxIPs {
		oldest := ""
		for key, f := range l.m {
			if now.Before(f.until) || f.pending > 0 {
				continue
			}
			if oldest == "" || f.last.Before(l.m[oldest].last) {
				oldest = key
			}
		}
		if oldest == "" {
			return false
		}
		delete(l.m, oldest)
	}
	return true
}
