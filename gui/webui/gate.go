package webui

import (
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"sort"
	"sync"
	"time"
)

// failTimes are the times of the incorrect passwords per account name
// (acctKey), newest last: the web interface's own count beside
// pam_faillock's (Server.fails).
type failTimes struct {
	mu sync.Mutex
	m  map[string][]time.Time
}

const (
	// failTimesKeep is how many times are kept per account.
	failTimesKeep = 32
	// failTimesNames is how many accounts are kept; past it the one with
	// the oldest last failure makes room.
	failTimesNames = 4096
)

func (f *failTimes) add(key string, now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.m[key]; !ok && len(f.m) >= failTimesNames {
		oldest := ""
		for k, l := range f.m {
			if oldest == "" || l[len(l)-1].Before(f.m[oldest][len(f.m[oldest])-1]) {
				oldest = k
			}
		}
		delete(f.m, oldest)
	}
	l := append(f.m[key], now)
	if len(l) > failTimesKeep {
		l = l[len(l)-failTimesKeep:]
	}
	f.m[key] = l
}

func (f *failTimes) clear(key string) {
	f.mu.Lock()
	delete(f.m, key)
	f.mu.Unlock()
}

// recent are key's incorrect passwords within interval of now, newest
// first.
func (f *failTimes) recent(key string, now time.Time, interval time.Duration) []time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []time.Time
	for _, t := range f.m[key] {
		if now.Sub(t) < interval {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].After(out[j]) })
	return out
}

// fromKey is the failTimes key of account's incorrect passwords from ip's
// address (its /64 for IPv6, as the lockout counts it).
func fromKey(ip, account string) string {
	return "from:" + lockKey(ip) + " " + acctKey(account)
}

// noteFailure counts an incorrect password for account from ip (failTimes).
// A right password of an account that is not an administrator is not one:
// PAM accepted it, and pam_faillock forgets the account's count then.
func (s *Server) noteFailure(account, ip string, err error) {
	if errors.Is(err, ErrNotAdmin) {
		s.noteSuccess(account, ip)
		return
	}
	now := s.o.Now()
	s.fails.add(acctKey(account), now)
	s.fails.add(fromKey(ip, account), now)
}

// noteSuccess forgets account's incorrect passwords after a right one. From
// a known browser the caller also lifts the name's lock (Server.acct); no
// address block is lifted.
func (s *Server) noteSuccess(account, ip string) {
	s.fails.clear(acctKey(account))
	s.fails.clear(fromKey(ip, account))
}

// inflight counts the password checks running per account (acctKey) while
// pam_faillock is active, so that two at once cannot both be the attempt
// that locks the account.
type inflight struct {
	mu sync.Mutex
	m  map[string]int
}

// take counts a check for key and returns the function that ends it.
func (f *inflight) take(key string) func() {
	f.m[key]++
	var once sync.Once
	return func() {
		once.Do(func() {
			f.mu.Lock()
			if f.m[key] <= 1 {
				delete(f.m, key)
			} else {
				f.m[key]--
			}
			f.mu.Unlock()
		})
	}
}

// noRelease is faillockGate's release when nothing was taken.
func noRelease() {}

// gateAnswer is faillockGate's answer when the check does not go ahead.
type gateAnswer struct {
	status  int
	message string
	detail  string
	wait    time.Duration
	// warn: an incorrect password now would lock the account, and the
	// caller may not make that attempt (a password typed again).
	warn bool
	// block: the address is blocked too (a browser not known for the
	// account, from an address that typed incorrect passwords for it).
	block bool
	// refused: answered as an incorrect password is (signInRefused, after
	// RefusalFloor), as nothing the web interface counted explains a pause.
	refused bool
}

// busyAnswer is faillockGate's answer while another check of the account
// runs and both failing would lock it: the words beginCheck uses when every
// slot is taken, as it says nothing about the account.
func busyAnswer() *gateAnswer {
	return &gateAnswer{status: http.StatusServiceUnavailable, message: "Other sign-ins are being checked. Please try again in a moment.",
		wait: 2 * time.Second, detail: "not checked: another check of this account is running, and both failing would make pam_faillock lock it"}
}

// faillockGate decides, before a password is checked, whether pam_faillock
// would lock the account if it were incorrect. The count is pam_faillock's
// for the account when it has a record, so that faillock --reset and the
// end of a lock count at once; without one (a name the system does not
// know, whose answers must look the same, or a record that cannot be read)
// the web interface's own count stands in. A check that goes ahead is
// counted until release is called (after noteFailure or noteSuccess), so
// that two at once cannot both be the attempt that locks the account; a
// second one that could be waits (busyAnswer).
//
// A browser not known for the account (knownBrowser) never makes that
// attempt. When the web interface's own count explains it, it is answered
// as a name locked on the web is, and its address is blocked if it typed
// incorrect passwords for the account itself; otherwise (incorrect
// passwords over ssh or at the console) it is answered as an incorrect
// password, so the answer tells nothing about the account. A known browser
// may make it (accepted: it was warned with the incorrect password before,
// failureNote); a password typed again may not (accepted false: warn).
// While the account is locked a known browser is told so.
//
// With deny 1 every incorrect password locks: nothing is stopped then, as
// no browser could ever sign in.
func (s *Server) faillockGate(account, ip string, known, accepted bool) (g *gateAnswer, release func()) {
	if s.o.Faillock == nil {
		return nil, noRelease
	}
	now := s.o.Now()
	st := s.o.Faillock.Account(account, now)
	c := st.Config
	if !st.Active || c.Deny < 2 {
		return nil, noRelease
	}
	o := c.outlook(st.Times, now)
	counted, times := o.counted, o.times
	web := s.fails.recent(acctKey(account), now, c.FailInterval)
	if !st.Recorded && len(web) > counted {
		counted, times = len(web), web
	}
	key := acctKey(account)
	s.running.mu.Lock()
	defer s.running.mu.Unlock()
	busy := s.running.m[key]
	edge := o.locked || counted+1 >= c.Deny
	switch {
	case !edge && counted+busy+1 < c.Deny:
		return nil, s.running.take(key)
	case !edge:
		return busyAnswer(), noRelease
	case known && accepted && !o.locked:
		if busy > 0 {
			return busyAnswer(), noRelease
		}
		return nil, s.running.take(key)
	}
	// The wait until one more incorrect password no longer locks: until
	// the count falls below deny-1, or the lock runs out.
	wait := countWait(times, c.Deny-1, c.FailInterval, now)
	if o.locked {
		left := o.lockLeft
		if left <= 0 {
			left = c.FailInterval
		}
		if left > wait {
			wait = left
		}
	}
	window := c.FailInterval.String()
	if known {
		if o.locked {
			return &gateAnswer{status: http.StatusTooManyRequests, message: faillockLockedMessage(o.lockLeft), wait: o.lockLeft,
				detail: "refused before PAM: pam_faillock has locked this account"}, noRelease
		}
		return &gateAnswer{status: http.StatusPreconditionRequired, message: faillockWarning(counted, c), wait: wait, warn: true,
			detail: fmt.Sprintf("not checked: %d incorrect passwords within %s, pam_faillock locks at %d; the page was asked to warn first", counted, window, c.Deny)}, noRelease
	}
	detail := fmt.Sprintf("refused before PAM: %d incorrect passwords within %s, and pam_faillock locks at %d; a browser that has not signed in to this account here before does not make the attempt that would lock it", counted, window, c.Deny)
	if o.locked {
		detail = "refused before PAM: pam_faillock has locked this account"
	}
	if len(web)+1 < c.Deny {
		// Not explained by what the web interface counted: as an
		// incorrect password, and no block.
		return &gateAnswer{status: http.StatusUnauthorized, message: signInRefused, refused: true,
			detail: detail + " (the web interface did not count those incorrect passwords: they were typed over ssh or at the console, or before the service started)"}, noRelease
	}
	wait = countWait(web, c.Deny-1, c.FailInterval, now)
	if o.locked && o.lockLeft > wait {
		wait = o.lockLeft
	}
	own := len(s.fails.recent(fromKey(ip, account), now, c.FailInterval)) > 0
	return &gateAnswer{status: http.StatusTooManyRequests, message: pauseMessage(wait), wait: wait, detail: detail, block: own}, noRelease
}

// failureNote is what the answer to an incorrect password for account
// (acct its acctKey) says under "incorrect": that pam_faillock has now
// locked the account, or the name is now locked on the web, or what one
// more incorrect password will do. For a browser not known for the account
// only the web interface's own count of it is used, so the note is the same
// for every name, made up or not, whatever was typed over SSH; a known
// browser (known) has signed in to the account, and is told of
// pam_faillock's own record too.
func (s *Server) failureNote(account, acct string, known bool, p pauses) string {
	n := s.acct.Count(acct)
	fl, counted, c := s.faillockAfter(account, known)
	switch {
	case fl == faillockLocked:
		return faillockLockedNow(counted, c)
	case p.account > 0:
		return webLockedNow(n)
	case fl == faillockOneLeft:
		return faillockNext(counted, c)
	case n == lockoutThreshold-1:
		return webLockNext(n)
	}
	return ""
}

// knownNote is failureNote for a browser that has signed in to account
// before (key its knownKey, p the pauses of its check): pam_faillock's
// notes first, then its own count's (knownPause).
func (s *Server) knownNote(account, key string, p pauses) string {
	n := s.kb.Count(key)
	fl, counted, c := s.faillockAfter(account, true)
	switch {
	case fl == faillockLocked:
		return faillockLockedNow(counted, c)
	case fl == faillockOneLeft:
		return faillockNext(counted, c)
	case p.account > 0:
		return knownWaitNow(n, p.account)
	case n == lockoutThreshold-1:
		return knownWaitNext(n)
	}
	return ""
}

// Where pam_faillock stands for an account after an incorrect password.
const (
	faillockFar = iota
	faillockOneLeft
	faillockLocked
)

// faillockAfter is where pam_faillock stands for account (faillockFar when
// it is not used for it), counted as failureNote says.
func (s *Server) faillockAfter(account string, known bool) (state, counted int, c FaillockConfig) {
	if s.o.Faillock == nil {
		return faillockFar, 0, FaillockConfig{}
	}
	now := s.o.Now()
	st := s.o.Faillock.Account(account, now)
	c = st.Config
	if !st.Active || c.Deny < 2 {
		return faillockFar, 0, c
	}
	web := len(s.fails.recent(acctKey(account), now, c.FailInterval))
	counted = web
	locked := web >= c.Deny
	if known {
		o := c.outlook(st.Times, now)
		counted, locked = o.counted, o.locked
		if !st.Recorded && web > counted {
			counted, locked = web, web >= c.Deny
		}
	}
	switch {
	case locked:
		return faillockLocked, counted, c
	case counted+1 >= c.Deny:
		return faillockOneLeft, counted, c
	}
	return faillockFar, counted, c
}

// pauseMessage is the page's message for a pause of d.
func pauseMessage(d time.Duration) string {
	if d < 2*time.Minute {
		return fmt.Sprintf("Too many incorrect passwords. Please try again in %d seconds.", int(d.Seconds())+1)
	}
	return "Too many incorrect passwords. Please try again in " + minutesText(d) + "."
}

// BlockTime is how long an automatic block lasts now (Options.BlockTime).
func (s *Server) BlockTime() time.Duration {
	if s.o.BlockTime > 0 {
		return s.o.BlockTime
	}
	if s.o.Faillock != nil {
		if c, on := s.o.Faillock.Stack(); on && c.UnlockTime > 0 {
			return min(2*c.UnlockTime, MaxBlockTime)
		}
	}
	return DefaultBlockTime
}

// autoBlock blocks the address ip after it reached a limit (reason), unless
// it is loopback or never blocked (Options.NeverBlock). It returns how long
// the block has left (0: none).
func (s *Server) autoBlock(ip, account, ua, reason string) time.Duration {
	if s.o.Blocks == nil {
		return 0
	}
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return 0
	}
	a = a.Unmap().WithZone("")
	if a.IsLoopback() || (s.o.NeverBlock != nil && s.o.NeverBlock(a)) {
		s.o.Log.Log(EventLockout, account, ip, ua, "not blocked, as this address is never blocked (this computer, or the never block list): "+reason)
		return 0
	}
	b, added := s.o.Blocks.Add(a, s.BlockTime(), reason)
	if added {
		s.o.Log.Log(EventBlocked, account, ip, ua, fmt.Sprintf("%s blocked from signing in until %s: %s", b.Addr, b.Until.Format(time.RFC3339), reason))
	}
	return b.Until.Sub(s.o.Now())
}
