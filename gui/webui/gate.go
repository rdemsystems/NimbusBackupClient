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

// noteFailure counts an incorrect password for account (failTimes). A right
// password of an account that is not an administrator is not one: PAM
// accepted it, and pam_faillock forgets the account's count then.
func (s *Server) noteFailure(account string, err error) {
	if errors.Is(err, ErrNotAdmin) {
		s.fails.clear(acctKey(account))
		return
	}
	s.fails.add(acctKey(account), s.o.Now())
}

// gateAnswer is faillockGate's answer when the check does not go ahead.
type gateAnswer struct {
	status  int
	message string
	detail  string
	wait    time.Duration
	// warn: a known browser is told that an incorrect password now locks
	// the account, and may go on (loginRequest.AcceptLock).
	warn bool
	// block: the address is blocked too (a browser not known for the
	// account).
	block bool
}

// faillockGate decides, before a password is checked, whether pam_faillock
// would lock the account if it were incorrect (nil: go ahead). The count is
// pam_faillock's for the account, or the web interface's own when that is
// higher (an account the system does not know has none, and its answers
// must look the same).
//
// A browser not known for the account (knownBrowser) never makes that
// attempt: it is answered as the account's pause is, and its address is
// blocked. A known browser is warned first, and goes ahead only when the
// person accepts (accepted); while the account is locked it is told so.
//
// With deny 1 every incorrect password locks: nothing is stopped then, as
// no browser could ever sign in.
func (s *Server) faillockGate(account string, known, accepted bool) *gateAnswer {
	if s.o.Faillock == nil {
		return nil
	}
	now := s.o.Now()
	st := s.o.Faillock.Account(account, now)
	c := st.Config
	if !st.Active || c.Deny < 2 {
		return nil
	}
	o := c.outlook(st.Times, now)
	counted, times := o.counted, o.times
	if web := s.fails.recent(acctKey(account), now, c.FailInterval); len(web) > counted {
		counted, times = len(web), web
	}
	if !o.locked && counted+1 < c.Deny {
		return nil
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
				detail: "refused before PAM: pam_faillock has locked this account"}
		}
		if accepted {
			return nil
		}
		return &gateAnswer{status: http.StatusPreconditionRequired, message: faillockWarning(counted, c), wait: wait, warn: true,
			detail: fmt.Sprintf("not checked: %d incorrect passwords within %s, pam_faillock locks at %d; the page was asked to warn first", counted, window, c.Deny)}
	}
	detail := fmt.Sprintf("refused before PAM: %d incorrect passwords within %s, and pam_faillock locks at %d; a browser that has not signed in to this account here before does not make the attempt that would lock it", counted, window, c.Deny)
	if o.locked {
		detail = "refused before PAM: pam_faillock has locked this account"
	}
	return &gateAnswer{status: http.StatusTooManyRequests, message: pauseMessage(wait), wait: wait, detail: detail, block: true}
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
			return 2 * c.UnlockTime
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
