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
	ID      string
	CSRF    string
	Account string
	// SID is the account's Windows SID from its logon token ("" for other
	// sign-ins).
	SID string
	// Admin: the account signed in is an administrator of this computer (the
	// system's sign-in) or the web password's own account. Only such an
	// account may change files on this computer from the page (restore,
	// undelete, roll back, New folder): Caller.Admin.
	Admin     bool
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
	return s.BeginSID(ownID, account, "", true, ip, ua, force)
}

// BeginSID is Begin for an account with a Windows SID (Session.SID), an
// administrator or not (Session.Admin).
func (s *sessions) BeginSID(ownID, account, sid string, admin bool, ip, ua string, force bool) (started, conflict, replaced *Session) {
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
	s.cur = &Session{ID: randomToken(), CSRF: randomToken(), Account: account, SID: sid, Admin: admin, IP: ip, UserAgent: ua, Started: now, LastActive: now}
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

// lockout counts incorrect passwords in a row, per key: a client address
// (lockKey: the address itself, IPv6 too) or an
// account name (acctKey). After lockoutThreshold of them each further one
// starts a pause of the lockout's pause, never longer: addressPause for an
// address that cannot be blocked (an address that can is blocked instead,
// Server.logPauses), accountLock for an account name. A check counts from
// the moment it starts (Begin), so parallel requests cannot all be checked
// before the first incorrect one is counted: a key gets no more checks at
// once than it has tries left, and one at a time once it has been paused.
// Over every address together, at most globalFailLimit incorrect passwords
// a minute are checked; beyond that every sign-in waits.
type lockout struct {
	mu  sync.Mutex
	m   map[string]*ipFails
	now func() time.Time
	// recent are the times of the last incorrect passwords from any
	// address, oldest first, at most globalFailLimit of them.
	recent []time.Time
	// pause is every pause, unless pauseFor is set: then the pause after
	// count incorrect passwords in a row.
	pause    time.Duration
	pauseFor func(count int) time.Duration
	// key turns what Begin is given into the key counted (lockKey for
	// addresses).
	key func(string) string
}

type ipFails struct {
	count   int
	pending int
	until   time.Time
	last    time.Time
}

const (
	// lockoutThreshold incorrect passwords in a row lock: an account name on
	// the web for accountLock, an address by a block (or addressPause).
	lockoutThreshold = 3
	// addressPause is the pause of an address that is never blocked (this
	// computer's own, the never block list) after lockoutThreshold.
	addressPause  = 10 * time.Minute
	lockoutForget = 24 * time.Hour
	lockoutMaxIPs = 4096
	// globalFailLimit incorrect passwords a minute over every address
	// together.
	globalFailLimit  = 30
	globalFailWindow = time.Minute
	// busyWait is what a refused parallel attempt is told to wait.
	busyWait = 2 * time.Second
	// accountLock is how long an account name is locked on the web after
	// lockoutThreshold incorrect passwords; browsers that have signed in to
	// it before are not held by it.
	accountLock = 10 * time.Minute
	// knownPauseMax is the longest wait of a known browser (knownPause).
	knownPauseMax = 15 * time.Minute
)

func newLockout(now func() time.Time) *lockout {
	if now == nil {
		now = time.Now
	}
	return &lockout{m: map[string]*ipFails{}, now: now, pause: addressPause, key: lockKey}
}

// newAccountLockout is the lockout per account name: the same count, with
// accountLock for its pause.
func newAccountLockout(now func() time.Time) *lockout {
	l := newLockout(now)
	l.pause = accountLock
	l.key = func(s string) string { return s }
	return l
}

// lockKey is the address a lockout counts for: the address itself, IPv6
// too (as a block covers it, blockKey: the page is meant for the local
// network, where one /64 can hold every computer, the administrator's
// included), an IPv4 address in IPv6 form as IPv4, without a zone.
func lockKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	return a.Unmap().WithZone("").String()
}

// Begin starts a password check for ip. It returns 0 when the check may go
// ahead (End must follow), or how long ip must wait first.
func (l *lockout) Begin(ip string) time.Duration {
	return l.BeginHeld(ip, true)
}

// BeginHeld is Begin, held by a pause only when hold (a browser that has
// signed in to an account before is not held by the account's lock; its
// check still counts).
func (l *lockout) BeginHeld(ip string, hold bool) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	key := l.key(ip)
	f := l.m[key]
	if f != nil && hold {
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
	key := l.key(ip)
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
	d := l.pause
	if l.pauseFor != nil {
		d = l.pauseFor(f.count)
	}
	f.until = now.Add(d)
	return d
}

// knownPause is the wait of a browser that has signed in to the account
// before, after count incorrect passwords in a row from it: 1 minute after
// lockoutThreshold, doubling, up to knownPauseMax.
func knownPause(count int) time.Duration {
	d := time.Minute
	for i := lockoutThreshold; i < count && d < knownPauseMax; i++ {
		d *= 2
	}
	if d > knownPauseMax {
		d = knownPauseMax
	}
	return d
}

// newKnownLockout is the lockout per known browser and account
// (knownKey): its own count, apart from the name's, with knownPause.
func newKnownLockout(now func() time.Time) *lockout {
	l := newAccountLockout(now)
	l.pauseFor = knownPause
	return l
}

// EndUncounted ends a check Begin allowed whose password was incorrect,
// without counting it to ip (a browser that has signed in to the account
// before: its own incorrect passwords count to its own count only). It
// still counts towards the limit over every address.
func (l *lockout) EndUncounted(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if f := l.m[l.key(ip)]; f != nil && f.pending > 0 {
		f.pending--
		f.last = now
	}
	l.recent = append(l.recent, now)
	if len(l.recent) > globalFailLimit {
		l.recent = l.recent[len(l.recent)-globalFailLimit:]
	}
}

// Held is how long ip's own pause still lasts (0: none), leaving out the
// limit over every address.
func (l *lockout) Held(ip string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if f := l.m[l.key(ip)]; f != nil {
		if d := f.until.Sub(l.now()); d > 0 {
			return d
		}
	}
	return 0
}

// Count is how many incorrect passwords in a row ip has (0: none, or a
// right one since).
func (l *lockout) Count(ip string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if f := l.m[l.key(ip)]; f != nil {
		return f.count
	}
	return 0
}

// Forget clears ip's count and pause (it is blocked instead, or unblocked).
func (l *lockout) Forget(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	key := l.key(ip)
	if f := l.m[key]; f != nil {
		f.count, f.until = 0, time.Time{}
		if f.pending == 0 {
			delete(l.m, key)
		}
	}
}

// Cancel ends a check Begin allowed that could not be made (sign-in not
// available): it counts neither way.
func (l *lockout) Cancel(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	key := l.key(ip)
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
	if f := l.m[l.key(ip)]; f != nil {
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
