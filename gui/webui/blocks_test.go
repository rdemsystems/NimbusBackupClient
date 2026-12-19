package webui

import (
	"encoding/json"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeFaillock is pam_faillock with made-up tallies, counting the rig's
// incorrect passwords as PAM would (fakeAuth refuses them).
type fakeFaillock struct {
	cfg    FaillockConfig
	on     bool
	tally  map[string][]time.Time
	unread bool
}

func (f *fakeFaillock) Account(account string, _ time.Time) FaillockState {
	if !f.on || (account == "root" && !f.cfg.EvenDenyRoot) {
		return FaillockState{}
	}
	if f.unread {
		return FaillockState{Active: true, Config: f.cfg}
	}
	times, recorded := f.tally[account]
	return FaillockState{Active: true, Config: f.cfg, Known: true, Recorded: recorded, Times: times}
}

func (f *fakeFaillock) Stack() (FaillockConfig, bool) { return f.cfg, f.on }

// faillockAuth is fakeAuth that also writes pam_faillock's tally: an
// incorrect password of an account the system knows adds a record, a right
// one clears it.
type faillockAuth struct {
	fl  *fakeFaillock
	now func() time.Time
}

func (faillockAuth) Mode() string { return "system" }
func (a faillockAuth) Check(account, password string) (string, error) {
	name, err := fakeAuth{}.Check(account, password)
	if account == "admin" || account == "user" {
		if err != nil && password != "right" {
			a.fl.tally[account] = append(a.fl.tally[account], a.now())
		} else {
			delete(a.fl.tally, account)
		}
	}
	return name, err
}

// newBlockRig is a rig with pam_faillock (when on), automatic blocks kept
// in dir, and the deny and never block lists given.
func newBlockRig(t *testing.T, on bool, dir string, deny, never []string) (*rig, *fakeFaillock) {
	t.Helper()
	r := newRig(t)
	fl := &fakeFaillock{cfg: faillockDefaults(), on: on, tally: map[string][]time.Time{}}
	path := ""
	if dir != "" {
		path = filepath.Join(dir, "web-blocks.json")
	}
	bl, err := LoadBlockList(path, r.clk.now, r.s.o.Log, nil)
	if err != nil {
		t.Fatal(err)
	}
	o := r.s.o
	o.Auth = faillockAuth{fl: fl, now: r.clk.now}
	o.Faillock = fl
	o.Blocks = bl
	o.Deny = listMatch(deny)
	o.NeverBlock = listMatch(never)
	s, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	r.s, r.h = s, s.Handler()
	return r, fl
}

func listMatch(list []string) func(netip.Addr) bool {
	var ps []netip.Prefix
	for _, e := range list {
		ps = append(ps, netip.MustParsePrefix(e))
	}
	return func(ip netip.Addr) bool {
		for _, p := range ps {
			if p.Contains(ip) {
				return true
			}
		}
		return false
	}
}

func (r *rig) loginAccept(b *browser, account, pw string) *http.Response {
	body, _ := json.Marshal(loginRequest{Account: account, Password: pw, AcceptLock: true})
	w := r.do(b, http.MethodPost, "/web/login", string(body), nil)
	if w.Code == http.StatusOK {
		var j struct{ CSRF string }
		_ = json.Unmarshal(w.Body.Bytes(), &j)
		b.csrf = j.CSRF
	}
	return w.Result()
}

// A browser that has never signed in to the account stops at deny-1: the
// third password is never checked, so the web interface never makes
// pam_faillock lock the account, and the address is blocked.
func TestFaillockUnknownBrowserStops(t *testing.T) {
	r, fl := newBlockRig(t, true, t.TempDir(), nil, nil)
	b := &browser{ip: "10.1.0.5"}
	for i := 0; i < 2; i++ {
		if w := r.login(b, "admin", "nope", false); w.Code != http.StatusUnauthorized {
			t.Fatalf("try %d: %d %s", i, w.Code, w.Body)
		}
	}
	w := r.login(b, "admin", "right", false)
	if w.Code != http.StatusTooManyRequests || len(fl.tally["admin"]) != 2 {
		t.Fatalf("third try: %d %s, tally %d", w.Code, w.Body, len(fl.tally["admin"]))
	}
	if !strings.Contains(w.Body.String(), "Too many incorrect passwords") || strings.Contains(w.Body.String(), "faillock") {
		t.Errorf("answer tells more than the account's pause: %s", w.Body)
	}
	if r.logged(EventBlocked) != 1 {
		t.Errorf("not blocked: %v", r.lines)
	}
	// The address can no longer open the sign-in page.
	if w := r.do(&browser{ip: "10.1.0.5"}, http.MethodGet, "/web/login", "", nil); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "blocked") {
		t.Errorf("blocked address: %d %s", w.Code, w.Body)
	}
	// Another new browser elsewhere is stopped too, without the check (the
	// count is the account's), but not blocked: it typed nothing incorrect.
	if w := r.login(&browser{ip: "10.1.0.6"}, "admin", "right", false); w.Code != http.StatusTooManyRequests || r.logged(EventBlocked) != 1 {
		t.Errorf("another new browser: %d, blocks %d", w.Code, r.logged(EventBlocked))
	}
	if len(fl.tally["admin"]) != 2 {
		t.Errorf("tally %d: the web interface made the attempt that locks", len(fl.tally["admin"]))
	}
	// An account the system does not know has no tally: the web
	// interface's own count stops it at the same point, so the answers are
	// alike.
	for i := 0; i < 2; i++ {
		r.login(&browser{ip: "10.1.1." + string(rune('1'+i))}, "nobody", "nope", false)
	}
	if w := r.login(&browser{ip: "10.1.1.9"}, "nobody", "nope", false); w.Code != http.StatusTooManyRequests {
		t.Errorf("unknown account: %d %s", w.Code, w.Body)
	}
	// root is left out of pam_faillock by default: not stopped, but the
	// web interface's own warning comes at two, with its own text.
	for i := 0; i < 2; i++ {
		if w := r.login(&browser{ip: "10.1.2.1"}, "root", "nope", false); w.Code != http.StatusUnauthorized {
			t.Errorf("root try %d: %d", i, w.Code)
		}
	}
	if w := r.login(&browser{ip: "10.1.2.1"}, "root", "nope", false); w.Code != http.StatusPreconditionRequired || strings.Contains(w.Body.String(), "faillock") || strings.Contains(w.Body.String(), "SSH") {
		t.Errorf("root warning: %d %s", w.Code, w.Body)
	}
	// Once the oldest leaves fail_interval, a new browser may try again:
	// the web interface's count still warns first.
	r.clk.add(16 * time.Minute)
	if w := r.login(&browser{ip: "10.1.0.7"}, "admin", "right", false); w.Code != http.StatusPreconditionRequired || strings.Contains(w.Body.String(), "SSH") {
		t.Errorf("after the window: %d %s", w.Code, w.Body)
	}
	if res := r.loginAccept(&browser{ip: "10.1.0.7"}, "admin", "right"); res.StatusCode != http.StatusOK {
		t.Errorf("after the window, accepted: %d", res.StatusCode)
	}
}

// A browser that has signed in to the account before is warned at deny-1,
// and checked only once the person accepts.
func TestFaillockKnownBrowserWarned(t *testing.T) {
	r, fl := newBlockRig(t, true, "", nil, nil)
	home := &browser{ip: "10.2.0.5"}
	if w := r.login(home, "admin", "right", false); w.Code != http.StatusOK {
		t.Fatalf("first sign-in: %d", w.Code)
	}
	r.do(home, http.MethodPost, "/web/logout", `{}`, nil)
	home.csrf = ""
	for i := 0; i < 2; i++ {
		if w := r.login(home, "admin", "nope", false); w.Code != http.StatusUnauthorized {
			t.Fatalf("try %d: %d", i, w.Code)
		}
	}
	w := r.login(home, "admin", "right", false)
	m := decode(t, w)
	if w.Code != http.StatusPreconditionRequired || m["lockWarning"] != true || len(fl.tally["admin"]) != 2 {
		t.Fatalf("warning: %d %v", w.Code, m)
	}
	if want := "Two incorrect passwords have been entered for this account. If the next password is also incorrect, this computer will lock the account for 10 minutes."; !strings.HasPrefix(m["error"].(string), want) {
		t.Errorf("warning text: %s", m["error"])
	}
	if r.logged(EventBlocked) != 0 {
		t.Error("a known browser's address was blocked")
	}
	// Accepted, an incorrect password is checked (and locks, as faillock
	// would); while locked the known browser is told so.
	if res := r.loginAccept(home, "admin", "nope"); res.StatusCode != http.StatusUnauthorized || len(fl.tally["admin"]) != 3 {
		t.Fatalf("accepted: %d, tally %d", res.StatusCode, len(fl.tally["admin"]))
	}
	// A known browser's own incorrect passwords for its account do not
	// count to its address: three of them block nothing.
	if r.logged(EventBlocked) != 0 || r.s.lock.Count(home.ip) != 0 {
		t.Errorf("known browser's address counted: %d, blocks %v", r.s.lock.Count(home.ip), r.lines)
	}
	w = r.login(home, "admin", "right", false)
	if w.Code != http.StatusTooManyRequests || !strings.Contains(w.Body.String(), "locked this account") {
		t.Errorf("while locked: %d %s", w.Code, w.Body)
	}
	// After the lock, a right password signs in (and clears the counts).
	r.clk.add(11 * time.Minute)
	if res := r.loginAccept(home, "admin", "right"); res.StatusCode != http.StatusOK || len(fl.tally["admin"]) != 0 {
		t.Errorf("after the lock: %d", res.StatusCode)
	}
}

// Without pam_faillock (Debian's default): two incorrect passwords for a
// name, then the warning; the third locks the name on the web for 10
// minutes and, as the address's third, blocks the address. Another name
// from elsewhere still works; a known browser is not held by the name's
// lock.
func TestNoFaillockThreeTries(t *testing.T) {
	r, _ := newBlockRig(t, false, "", nil, nil)
	home := &browser{ip: "10.3.0.9"}
	if w := r.login(home, "admin", "right", false); w.Code != http.StatusOK {
		t.Fatalf("sign-in: %d", w.Code)
	}
	r.do(home, http.MethodPost, "/web/logout", `{}`, nil)
	home.csrf = ""
	b := &browser{ip: "10.3.0.1"}
	for i := 0; i < lockoutThreshold-1; i++ {
		if w := r.login(b, "admin", "nope", false); w.Code != http.StatusUnauthorized {
			t.Fatalf("try %d: %d %s", i, w.Code, w.Body)
		}
	}
	w := r.login(b, "admin", "nope", false)
	m := decode(t, w)
	if w.Code != http.StatusPreconditionRequired || m["lockWarning"] != true || !strings.Contains(m["error"].(string), "sign-in to this web page will be locked for this account for 10 minutes") {
		t.Fatalf("warning: %d %v", w.Code, m)
	}
	if r.logged(EventBlocked) != 0 {
		t.Fatal("blocked before the third")
	}
	if res := r.loginAccept(b, "admin", "nope"); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("third: %d", res.StatusCode)
	}
	// The third blocked the address, and paused it too (the pause counts
	// an IPv6 address by its /64, and holds requests already past the
	// block's check).
	if r.logged(EventBlocked) != 1 || r.s.BlockTime() != DefaultBlockTime || r.s.lock.Wait(b.ip) != addressPause {
		t.Errorf("block %d, time %s, pause %s", r.logged(EventBlocked), r.s.BlockTime(), r.s.lock.Wait(b.ip))
	}
	if w := r.do(&browser{ip: "10.3.0.1"}, http.MethodGet, "/web/login", "", nil); w.Code != http.StatusForbidden {
		t.Errorf("blocked address: %d", w.Code)
	}
	// Unblocking by hand frees it at once, pause and all.
	if _, err := r.s.o.Blocks.Remove("10.3.0.1", "a test"); err != nil || r.s.lock.Wait(b.ip) != 0 {
		t.Errorf("unblock: %v, pause %s", err, r.s.lock.Wait(b.ip))
	}
	// Another address: the name is locked for 10 minutes.
	if w := r.login(&browser{ip: "10.3.0.2"}, "admin", "right", false); w.Code != http.StatusTooManyRequests || !strings.Contains(w.Body.String(), "10 minutes") {
		t.Errorf("account lock: %d %s", w.Code, w.Body)
	}
	// Another name works.
	if w := r.login(&browser{ip: "10.3.0.3"}, "user", "nope", false); w.Code != http.StatusUnauthorized {
		t.Errorf("another name: %d", w.Code)
	}
	// Three incorrect passwords from one address for different names block
	// it too; no warning, as no name reached two.
	for _, name := range []string{"n1", "n2", "n3"} {
		if w := r.login(&browser{ip: "10.3.0.4"}, name, "nope", false); w.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	if r.logged(EventBlocked) != 2 {
		t.Errorf("address of three names not blocked: %v", r.lines)
	}
	// The known browser is warned, then not held by the name's lock.
	if w := r.login(home, "admin", "right", false); w.Code != http.StatusPreconditionRequired {
		t.Errorf("known browser not warned: %d %s", w.Code, w.Body)
	}
	if res := r.loginAccept(home, "admin", "right"); res.StatusCode != http.StatusOK {
		t.Errorf("known browser held: %d", res.StatusCode)
	}
	r.do(home, http.MethodPost, "/web/logout", `{}`, nil)
	home.csrf = ""
	// The known browser mistypes its own account's password three times
	// (after the warning): the name is locked for others, but its own
	// address is neither counted nor blocked, and it still signs in.
	blocks := r.logged(EventBlocked)
	r.login(home, "admin", "nope", false)
	r.login(home, "admin", "nope", false)
	if w := r.login(home, "admin", "nope", false); w.Code != http.StatusPreconditionRequired {
		t.Fatalf("known browser not warned at two: %d", w.Code)
	}
	if res := r.loginAccept(home, "admin", "nope"); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("known browser third: %d", res.StatusCode)
	}
	if r.logged(EventBlocked) != blocks || r.s.lock.Count(home.ip) != 0 || r.s.acct.Wait(acctKey("admin")) != accountLock {
		t.Errorf("known browser's own mistakes: blocks %d (was %d), address count %d, name lock %s",
			r.logged(EventBlocked), blocks, r.s.lock.Count(home.ip), r.s.acct.Wait(acctKey("admin")))
	}
	if res := r.loginAccept(home, "admin", "right"); res.StatusCode != http.StatusOK {
		t.Errorf("known browser after its own mistakes: %d", res.StatusCode)
	}
	r.do(home, http.MethodPost, "/web/logout", `{}`, nil)
	home.csrf = ""
	// Its incorrect passwords for other names count to the address as
	// usual: three block it.
	for _, name := range []string{"o1", "o2", "o3"} {
		r.login(home, name, "nope", false)
	}
	if r.logged(EventBlocked) != blocks+1 {
		t.Errorf("other names from the known browser did not block its address: %v", r.lines)
	}
}

// Blocks are kept in their file across restarts, expired ones dropped; an
// IPv6 address is blocked alone, not its /64; a session signed in from a
// blocked address carries on; unblock lifts one at once.
func TestBlocksPersistAndIPv6(t *testing.T) {
	dir := t.TempDir()
	r, _ := newBlockRig(t, false, dir, nil, nil)
	// In brackets: the rig adds the port.
	in := &browser{ip: "[2001:db8:1:2::10]"}
	if w := r.login(in, "admin", "right", false); w.Code != http.StatusOK {
		t.Fatalf("sign-in: %d", w.Code)
	}
	for _, name := range []string{"user", "n1", "n2"} {
		r.login(&browser{ip: "[2001:db8:1:2::10]"}, name, "nope", false)
	}
	if r.logged(EventBlocked) != 1 {
		t.Fatalf("not blocked: %v", r.lines)
	}
	if w := r.do(&browser{ip: "[2001:db8:1:2::10]"}, http.MethodGet, "/web/login", "", nil); w.Code != http.StatusForbidden {
		t.Errorf("the blocked address: %d", w.Code)
	}
	if w := r.do(&browser{ip: "[2001:db8:1:2:ffff::1]"}, http.MethodGet, "/web/login", "", nil); w.Code != http.StatusOK {
		t.Errorf("another address in the same /64: %d", w.Code)
	}
	// The signed in browser at that address carries on.
	if w := r.do(in, http.MethodPost, "/web/call/Hello", `["x"]`, nil); w.Code != http.StatusOK {
		t.Errorf("signed in session from a blocked address: %d %s", w.Code, w.Body)
	}
	// but signs in to nothing more from there.
	if w := r.login(in, "user", "right", false); w.Code != http.StatusForbidden {
		t.Errorf("sign-in from a signed in browser at a blocked address: %d", w.Code)
	}
	// The file holds it, readable by the owner only.
	path := filepath.Join(dir, "web-blocks.json")
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("file mode %v", fi.Mode().Perm())
	}
	again, err := LoadBlockList(path, r.clk.now, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if l := again.List(); len(l) != 1 || l[0].Addr != "2001:db8:1:2::10" {
		t.Fatalf("after a restart: %+v", l)
	}
	// Expired ones are dropped when read.
	later := func() time.Time { return r.clk.now().Add(DefaultBlockTime + time.Second) }
	if gone, _ := LoadBlockList(path, later, nil, nil); len(gone.List()) != 0 {
		t.Errorf("expired block read back: %+v", gone.List())
	}
	// Another address of the /64 unblocks nothing; the address itself does.
	if _, err := r.s.o.Blocks.Remove("2001:db8:1:2::77", "a test"); err == nil {
		t.Error("another address unblocked it")
	}
	if _, err := r.s.o.Blocks.Remove("2001:db8:1:2::10", "a test"); err != nil {
		t.Fatal(err)
	}
	if r.logged(EventUnblocked) != 1 {
		t.Errorf("unblock not logged: %v", r.lines)
	}
	if _, err := r.s.o.Blocks.Remove("2001:db8:1:2::10", "a test"); err == nil {
		t.Error("unblocking twice worked")
	}
	if w := r.do(&browser{ip: "[2001:db8:1:2::10]"}, http.MethodGet, "/web/login", "", nil); w.Code != http.StatusOK {
		t.Errorf("after unblock: %d", w.Code)
	}
	// Time up: the block ends by itself, with a line in the access log.
	a := netip.MustParseAddr("192.0.2.9")
	r.s.o.Blocks.Add(a, time.Minute, "test")
	r.clk.add(2 * time.Minute)
	r.s.o.Blocks.Prune()
	if _, on := r.s.o.Blocks.Blocked(a); on || r.logged(EventUnblocked) != 2 {
		t.Errorf("block did not end: %v", r.lines)
	}
}

// Loopback, this computer's own addresses and the never block list are
// never blocked (their pauses still apply); the deny list wins over the
// allow list.
func TestNeverBlockAndDenyWins(t *testing.T) {
	r, _ := newBlockRig(t, false, "", []string{"192.168.5.0/24"}, []string{"10.9.0.1/32"})
	allow := listMatch([]string{"192.168.0.0/16", "10.0.0.0/8", "127.0.0.0/8"})
	o := r.s.o
	o.Allow = allow
	s, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	r.s, r.h = s, s.Handler()
	for _, ip := range []string{"127.0.0.1", "10.9.0.1"} {
		for _, name := range []string{"n1", "n2", "n3"} {
			r.login(&browser{ip: ip}, name, "nope", false)
		}
		if w := r.login(&browser{ip: ip}, "n4", "nope", false); w.Code != http.StatusTooManyRequests || !strings.Contains(w.Body.String(), "10 minutes") {
			t.Errorf("%s not paused: %d %s", ip, w.Code, w.Body)
		}
	}
	if r.logged(EventBlocked) != 0 || !strings.Contains(strings.Join(r.lines, ""), "never blocked") {
		t.Errorf("never block: %v", r.lines)
	}
	if w := r.do(&browser{ip: "192.168.5.7"}, http.MethodGet, "/web/login", "", nil); w.Code != http.StatusForbidden || w.Body.String() != DeniedPage {
		t.Errorf("denied though allowed: %d %s", w.Code, w.Body)
	}
	if w := r.do(&browser{ip: "192.168.6.7"}, http.MethodGet, "/web/login", "", nil); w.Code != http.StatusOK {
		t.Errorf("allowed: %d", w.Code)
	}
	if !strings.Contains(strings.Join(r.lines, ""), "on the deny list") {
		t.Errorf("deny not logged: %v", r.lines)
	}
}

// A password typed again for a change is never the attempt that locks.
func TestFaillockConfirmWaits(t *testing.T) {
	r, fl := newBlockRig(t, true, "", nil, nil)
	b := &browser{ip: "10.4.0.1"}
	if w := r.login(b, "admin", "right", false); w.Code != http.StatusOK {
		t.Fatal(w.Code)
	}
	fl.tally["admin"] = []time.Time{r.clk.now().Add(-time.Minute), r.clk.now()}
	if _, err := r.s.confirmPassword("bm9wZQ==", "admin", b.ip, "", "Change"); err == nil || !strings.Contains(err.Error(), "would make this computer lock") {
		t.Errorf("confirm: %v", err)
	}
	if len(fl.tally["admin"]) != 2 {
		t.Error("the password typed again was checked")
	}
}

func TestBlockListLimitsAndRemove(t *testing.T) {
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	b, _ := LoadBlockList("", func() time.Time { return now }, nil, nil)
	first, added := b.Add(netip.MustParseAddr("::ffff:192.0.2.1"), time.Hour, "x")
	if !added || first.Addr != "192.0.2.1" {
		t.Errorf("mapped IPv4: %+v", first)
	}
	if _, added := b.Add(netip.MustParseAddr("192.0.2.1"), 2*time.Hour, "y"); added {
		t.Error("blocked twice")
	}
	if e, _ := b.Blocked(netip.MustParseAddr("192.0.2.1")); !e.Until.Equal(now.Add(2 * time.Hour)) {
		t.Errorf("the later end is not kept: %+v", e)
	}
	b.Add(netip.MustParseAddr("192.0.2.200"), time.Hour, "z")
	b.Add(netip.MustParseAddr("198.51.100.1"), time.Hour, "z")
	if l, err := b.Remove("192.0.2.0/24", "t"); err != nil || len(l) != 2 {
		t.Errorf("range: %v %v", l, err)
	}
	if _, err := b.Remove("bogus", "t"); err == nil {
		t.Error("bogus address accepted")
	}
	if l, err := b.Remove("all", "t"); err != nil || len(l) != 1 {
		t.Errorf("all: %v %v", l, err)
	}
	for i := 0; i < maxBlocks+5; i++ {
		a := netip.AddrFrom4([4]byte{10, byte(i >> 16), byte(i >> 8), byte(i)})
		b.Add(a, time.Duration(i+1)*time.Second, "many")
	}
	if n := len(b.List()); n != maxBlocks {
		t.Errorf("%d blocks kept", n)
	}
	ll, _ := b.Add(netip.MustParseAddr("fe80::1%eth0"), time.Hour, "link-local")
	if ll.Addr != "fe80::1" {
		t.Errorf("link-local block: %+v", ll)
	}
	if _, on := b.Blocked(netip.MustParseAddr("fe80::2")); on {
		t.Error("a link-local block covers the whole fe80::/64")
	}
}

// Incorrect passwords over ssh (in pam_faillock's record, not typed here)
// stop a new browser as an incorrect password would be answered, unchecked
// and without a block; what follows is what any name gets.
func TestFaillockSSHFailures(t *testing.T) {
	r, fl := newBlockRig(t, true, "", nil, nil)
	now := r.clk.now()
	fl.tally["admin"] = []time.Time{now.Add(-2 * time.Minute), now.Add(-time.Minute)}
	b := &browser{ip: "10.5.0.1"}
	for i := 0; i < 2; i++ {
		w := r.login(b, "admin", "right", false)
		if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), signInRefused) || strings.Contains(w.Body.String(), "wait") {
			t.Fatalf("try %d: %d %s", i, w.Code, w.Body)
		}
	}
	if len(fl.tally["admin"]) != 2 || r.logged(EventBlocked) != 0 {
		t.Fatalf("checked or blocked: tally %d, blocks %d", len(fl.tally["admin"]), r.logged(EventBlocked))
	}
	// Two refusals from this address, as for a name the system does not
	// know: now "Too many incorrect passwords", and the address is blocked.
	if w := r.login(b, "admin", "right", false); w.Code != http.StatusTooManyRequests || r.logged(EventBlocked) != 1 {
		t.Errorf("third: %d, blocks %d", w.Code, r.logged(EventBlocked))
	}
	// faillock --reset leaves an empty record: the web interface's own
	// count no longer holds the account.
	// It still has two incorrect passwords here, so it warns first, with
	// the web interface's own text.
	fl.tally["admin"] = []time.Time{}
	if w := r.login(&browser{ip: "10.5.0.2"}, "admin", "right", false); w.Code != http.StatusPreconditionRequired || strings.Contains(w.Body.String(), "SSH") {
		t.Errorf("after faillock --reset: %d %s", w.Code, w.Body)
	}
	if res := r.loginAccept(&browser{ip: "10.5.0.2"}, "admin", "right"); res.StatusCode != http.StatusOK {
		t.Errorf("after faillock --reset, accepted: %d", res.StatusCode)
	}
}

// With pam_faillock's deny above 3 the web interface's own warning and lock
// come first, and the warning names only the web lock; pam_faillock's text
// comes only when one more incorrect password would reach its lock.
func TestFaillockHighDenyWebFirst(t *testing.T) {
	r, fl := newBlockRig(t, true, "", nil, nil)
	fl.cfg.Deny = 5
	b := &browser{ip: "10.6.1.1"}
	for i := 0; i < 2; i++ {
		if w := r.login(b, "admin", "nope", false); w.Code != http.StatusUnauthorized {
			t.Fatalf("try %d: %d %s", i, w.Code, w.Body)
		}
	}
	w := r.login(b, "admin", "nope", false)
	if w.Code != http.StatusPreconditionRequired || strings.Contains(w.Body.String(), "SSH") || !strings.Contains(w.Body.String(), "sign-in to this web page will be locked") {
		t.Fatalf("web warning: %d %s", w.Code, w.Body)
	}
	if res := r.loginAccept(b, "admin", "nope"); res.StatusCode != http.StatusUnauthorized || len(fl.tally["admin"]) != 3 {
		t.Fatalf("third: %d, tally %d", res.StatusCode, len(fl.tally["admin"]))
	}
	// The name is locked here before pam_faillock's lock is near.
	if w := r.login(&browser{ip: "10.6.1.2"}, "admin", "right", false); w.Code != http.StatusTooManyRequests {
		t.Errorf("web lock: %d %s", w.Code, w.Body)
	}
	// At deny-1, a known browser gets pam_faillock's text.
	r.s.acct.Forget(acctKey("admin"))
	home := &browser{ip: "10.6.1.3"}
	fl.tally["admin"] = nil
	if w := r.login(home, "admin", "right", false); w.Code != http.StatusOK {
		t.Fatalf("sign-in: %d", w.Code)
	}
	r.do(home, http.MethodPost, "/web/logout", `{}`, nil)
	home.csrf = ""
	fl.tally["admin"] = []time.Time{r.clk.now(), r.clk.now(), r.clk.now(), r.clk.now()}
	if w := r.login(home, "admin", "right", false); w.Code != http.StatusPreconditionRequired || !strings.Contains(w.Body.String(), "Four incorrect") || !strings.Contains(w.Body.String(), "SSH") {
		t.Errorf("faillock warning: %d %s", w.Code, w.Body)
	}
}

// Incorrect passwords typed again warn before the third, then pause the
// address without blocking it.
func TestConfirmPausesNoBlock(t *testing.T) {
	r, _ := newBlockRig(t, false, "", nil, nil)
	b := &browser{ip: "10.6.3.1"}
	if w := r.login(b, "admin", "right", false); w.Code != http.StatusOK {
		t.Fatal(w.Code)
	}
	var msgs []string
	for i := 0; i < 4; i++ {
		_, err := r.s.confirmPassword("bm9wZQ==", "admin", b.ip, "", "Change")
		if err == nil {
			t.Fatal("an incorrect password passed")
		}
		msgs = append(msgs, err.Error())
	}
	if !strings.Contains(msgs[1], "If the next password is also incorrect") || !strings.Contains(msgs[2], "not checked from this computer for 10 minutes") ||
		!strings.Contains(msgs[3], "Too many incorrect passwords") {
		t.Errorf("messages: %q", msgs)
	}
	if r.logged(EventBlocked) != 0 {
		t.Error("a password typed again blocked the address")
	}
}

// A blocked address's signed in session checks no password typed again.
func TestConfirmFromBlockedAddress(t *testing.T) {
	r, _ := newBlockRig(t, false, "", nil, nil)
	b := &browser{ip: "10.6.2.1"}
	if w := r.login(b, "admin", "right", false); w.Code != http.StatusOK {
		t.Fatal(w.Code)
	}
	r.s.o.Blocks.Add(netip.MustParseAddr("10.6.2.1"), time.Hour, "a test")
	if _, err := r.s.confirmPassword("cmlnaHQ=", "admin", b.ip, "", "Change"); err == nil || !strings.Contains(err.Error(), "Too many") {
		t.Errorf("confirm from a blocked address: %v", err)
	}
}

// Two checks at once cannot both be the attempt that locks the account.
func TestFaillockOneCheckAtTheEdge(t *testing.T) {
	r, fl := newBlockRig(t, true, "", nil, nil)
	fl.tally["admin"] = []time.Time{r.clk.now()}
	g, release := r.s.faillockGate("admin", "10.6.0.1", false, false)
	if g != nil {
		t.Fatalf("first: %+v", g)
	}
	if g, _ := r.s.faillockGate("admin", "10.6.0.2", false, false); g == nil || g.status != http.StatusServiceUnavailable {
		t.Errorf("second while the first runs: %+v", g)
	}
	release()
	release()
	g, release = r.s.faillockGate("admin", "10.6.0.2", false, false)
	if g != nil {
		t.Errorf("after the first ended: %+v", g)
	}
	release()
	if len(r.s.running.m) != 0 {
		t.Errorf("checks left counted: %v", r.s.running.m)
	}
	// With one count left, the known browser that accepted waits too.
	fl.tally["admin"] = []time.Time{r.clk.now(), r.clk.now()}
	r.s.running.mu.Lock()
	release = r.s.running.take(acctKey("admin"))
	r.s.running.mu.Unlock()
	if g, _ := r.s.faillockGate("admin", "10.6.0.3", true, true); g == nil || g.status != http.StatusServiceUnavailable {
		t.Errorf("accepted while another runs: %+v", g)
	}
	release()
}

func TestRootUnlockTime(t *testing.T) {
	c := faillockDefaults()
	c.parseFaillockConf([]byte("even_deny_root\nroot_unlock_time = 60\n"))
	if !c.EvenDenyRoot || !c.RootUnlockSet || c.RootUnlockTime != time.Minute {
		t.Errorf("root_unlock_time: %+v", c)
	}
	c.applyFaillockArgs([]string{"root_unlock_time=never"})
	if !c.RootUnlockSet || c.RootUnlockTime != 0 {
		t.Errorf("root_unlock_time=never: %+v", c)
	}
}
