package webui

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// blockingAuth holds every check until release is closed, counting them.
type blockingAuth struct {
	mu      sync.Mutex
	started int
	calls   chan struct{}
	release chan struct{}
}

func (b *blockingAuth) Mode() string { return "system" }
func (b *blockingAuth) Check(account, password string) (string, error) {
	b.mu.Lock()
	b.started++
	b.mu.Unlock()
	b.calls <- struct{}{}
	<-b.release
	return "", ErrBadPassword
}

// At most two password checks run at once; the third is turned away before
// any hashing, and a password over the limit is never checked.
func TestLoginParallelChecksAndLongPassword(t *testing.T) {
	r := newRig(t)
	ba := &blockingAuth{calls: make(chan struct{}, 8), release: make(chan struct{})}
	r.s.o.Auth = ba
	var wg sync.WaitGroup
	for i := 0; i < maxParallelChecks; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r.login(&browser{ip: "10.1.0." + string(rune('1'+i))}, "admin", "x", false)
		}(i)
	}
	for i := 0; i < maxParallelChecks; i++ {
		<-ba.calls
	}
	if w := r.login(&browser{ip: "10.1.0.9"}, "admin", "x", false); w.Code != http.StatusServiceUnavailable {
		t.Errorf("third check at once: %d %s", w.Code, w.Body)
	}
	close(ba.release)
	wg.Wait()
	long := strings.Repeat("p", MaxPasswordBytes+1)
	if w := r.login(&browser{ip: "10.1.0.10"}, "admin", long, false); w.Code != http.StatusBadRequest {
		t.Errorf("long password: %d", w.Code)
	}
	if ba.started != maxParallelChecks {
		t.Errorf("%d checks ran, want %d", ba.started, maxParallelChecks)
	}
}

// One address holds at most one check slot: a second sign-in from it while
// its first is checked is turned away, and another address still gets in.
func TestLoginOneCheckPerAddress(t *testing.T) {
	r := newRig(t)
	ba := &blockingAuth{calls: make(chan struct{}, 8), release: make(chan struct{})}
	r.s.o.Auth = ba
	done := make(chan struct{})
	go func() {
		r.login(&browser{ip: "10.6.0.1"}, "admin", "x", false)
		close(done)
	}()
	<-ba.calls
	if w := r.login(&browser{ip: "10.6.0.1"}, "other", "x", false); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "from this computer") {
		t.Errorf("second check from one address: %d %s", w.Code, w.Body)
	}
	done2 := make(chan struct{})
	go func() {
		r.login(&browser{ip: "10.6.0.2"}, "admin2", "x", false)
		close(done2)
	}()
	<-ba.calls
	close(ba.release)
	<-done
	<-done2
	r.s.ipMu.Lock()
	if r.s.ipChecks[lockKey("10.6.0.1")] != 0 {
		t.Errorf("slot kept: %v", r.s.ipChecks)
	}
	r.s.ipMu.Unlock()
}

// failName types lockoutThreshold incorrect passwords for name from new
// browsers at ips (prefix + a digit); the last answer is returned.
func (r *rig) failName(t *testing.T, name, prefix string) map[string]any {
	t.Helper()
	var m map[string]any
	for i := 0; i < lockoutThreshold; i++ {
		w := r.login(&browser{ip: prefix + string(rune('1'+i))}, name, "x", false)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s attempt %d: %d %s", name, i, w.Code, w.Body)
		}
		m = decode(t, w)
	}
	return m
}

// The notes with incorrect passwords, as the page shows them under the
// error.
const (
	wantNext   = "Two incorrect sign-in attempts have been made for this account. If the next attempt is also incorrect, sign-in to this web page will be locked for this account for 10 minutes."
	wantLocked = "Three incorrect sign-in attempts. Sign-in to this web page is now locked for this account for 10 minutes."
	wantHeld   = "Sign-in to this web page is locked for this account. Try again in 10 minutes."
)

// Incorrect passwords for one account name from many addresses lock that
// name as typed (any case) on the web for a flat accountLock; the answer to
// the second warns, the third says it is now locked, and every name, made
// up or not, gets the same. The same short name in another domain, and
// other names, are not locked. A browser that signed in to the account
// before (known browser) is not held by the lock, but only for that
// account, and only with an untouched cookie.
func TestLoginAccountThrottle(t *testing.T) {
	r := newRig(t)
	home := &browser{ip: "10.7.9.1"}
	w := r.login(home, "admin", "right", false)
	if w.Code != http.StatusOK || home.known == "" {
		t.Fatalf("sign-in: %d %s, known %q", w.Code, w.Body, home.known)
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == knownCookieName && (!c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.MaxAge <= 0) {
			t.Errorf("known browser cookie %+v", c)
		}
	}
	if !strings.HasPrefix(knownCookieName, "__Host-") {
		t.Errorf("cookie name %q", knownCookieName)
	}
	if w := r.do(home, http.MethodPost, "/web/logout", `{}`, nil); w.Code != http.StatusOK {
		t.Fatalf("sign-out: %d", w.Code)
	}
	var notes []any
	for i, name := range []string{"admin", "ADMIN", "aDmin"} {
		w := r.login(&browser{ip: "10.7.0." + string(rune('1'+i))}, name, "x", false)
		m := decode(t, w)
		if w.Code != http.StatusUnauthorized || m["error"] != signInRefused {
			t.Fatalf("try %d: %d %v", i, w.Code, m)
		}
		notes = append(notes, m["warning"])
	}
	if notes[0] != nil || notes[1] != wantNext || notes[2] != wantLocked {
		t.Fatalf("notes: %v", notes)
	}
	// A name that does not exist gets the same notes at the same points.
	if m := r.failName(t, "nobody", "10.7.5."); m["warning"] != wantLocked {
		t.Errorf("made-up name: %v", m)
	}
	if w := r.login(&browser{ip: "10.7.1.1"}, "admin", "right", false); w.Code != http.StatusTooManyRequests || decode(t, w)["error"] != wantHeld {
		t.Errorf("account not locked: %d %s", w.Code, w.Body)
	}
	if d := r.s.acct.Wait(acctKey("admin")); d != accountLock {
		t.Errorf("account lock %s, want %s", d, accountLock)
	}
	for _, other := range []string{`PBSTEST\admin`, "admin@pbstest.internal", "bob"} {
		if w := r.login(&browser{ip: "10.7.1.2"}, other, "x", false); w.Code != http.StatusUnauthorized {
			t.Errorf("%s locked too: %d %s", other, w.Code, w.Body)
		}
	}
	// Another account's lock: admin's cookie, with root's name put in it
	// or as it is, does not pass it; nor does a broken signature.
	r.failName(t, "root", "10.7.2.")
	rest := home.known[strings.Index(home.known, "."):]
	for _, c := range []string{home.known, base64.RawURLEncoding.EncodeToString([]byte("root")) + rest} {
		if w := r.login(&browser{ip: "10.7.9.2", known: c}, "root", "x", false); w.Code != http.StatusTooManyRequests {
			t.Errorf("a cookie signed for admin passed root's lock: %d", w.Code)
		}
	}
	if w := r.login(&browser{ip: "10.7.9.3", known: home.known + "x"}, "admin", "right", false); w.Code != http.StatusTooManyRequests {
		t.Errorf("a cookie with a broken signature passed: %d", w.Code)
	}
	// The known browser is let past the account's lock, with no step.
	if w := r.login(home, "admin", "right", false); w.Code != http.StatusOK {
		t.Errorf("known browser held by the account's lock: %d %s", w.Code, w.Body)
	}
	r.do(home, http.MethodPost, "/web/logout", `{}`, nil)
	// Locks stay flat: after the lock, the full three again lock it for
	// accountLock, not longer (the right password cleared the count).
	r.clk.add(accountLock + time.Second)
	r.failName(t, "ADMIN", "10.7.3.")
	if d := r.s.acct.Wait(acctKey("admin")); d != accountLock {
		t.Errorf("second account lock %s, want %s", d, accountLock)
	}
	if !r.s.knownBrowser(cookieRequest(home.known), "ADMIN") {
		t.Error("the cookie is not known for the name in another case")
	}
	// Expired: no longer known.
	r.clk.add(knownLife + time.Hour)
	if r.s.knownBrowser(cookieRequest(home.known), "admin") {
		t.Error("an expired cookie is still known")
	}
}

// cookieRequest is a request carrying the known browser cookie v.
func cookieRequest(v string) *http.Request {
	req, _ := http.NewRequest(http.MethodGet, "https://127.0.0.1/", nil)
	req.AddCookie(&http.Cookie{Name: knownCookieName, Value: v})
	return req
}

// panickingAuth panics in every check.
type panickingAuth struct{}

func (panickingAuth) Mode() string { return "system" }

func (panickingAuth) Check(string, string) (string, error) { panic("check failed badly") }

// A check that panics gives its slots back (net/http recovers the panic;
// the slots must not stay taken).
func TestLoginPanicFreesSlots(t *testing.T) {
	r := newRig(t)
	r.s.o.Auth = panickingAuth{}
	for i := 0; i < maxParallelChecks+1; i++ {
		func() {
			defer func() { _ = recover() }()
			r.login(&browser{ip: "10.9.0.1"}, "admin", "x", false)
		}()
	}
	r.s.ipMu.Lock()
	n := len(r.s.ipChecks)
	r.s.ipMu.Unlock()
	if n != 0 || len(r.s.checks) != 0 {
		t.Fatalf("slots kept after a panic: %d addresses, %d checks", n, len(r.s.checks))
	}
	r.s.o.Auth = fakeAuth{}
	if w := r.login(&browser{ip: "10.9.0.1"}, "admin", "right", false); w.Code != http.StatusOK {
		t.Errorf("after the panics: %d %s", w.Code, w.Body)
	}
}

// refusingAuth refuses at once, a right password of a non-administrator.
type refusingAuth struct{}

func (refusingAuth) Mode() string { return "system" }

func (refusingAuth) Check(string, string) (string, error) { return "", ErrNotAdmin }

// A refusal takes at least RefusalFloor, waited after the check's slot is
// given back: other sign-ins are checked meanwhile.
func TestLoginRefusalFloor(t *testing.T) {
	r := newRig(t)
	r.s.o.Auth = refusingAuth{}
	r.s.o.RefusalFloor = 300 * time.Millisecond
	var wg sync.WaitGroup
	for i := 0; i < maxParallelChecks+2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			start := time.Now()
			w := r.login(&browser{ip: "10.3.0." + string(rune('1'+i))}, "admin"+string(rune('1'+i)), "x", false)
			if w.Code != http.StatusUnauthorized {
				t.Errorf("refusal %d: %d %s", i, w.Code, w.Body)
			}
			if d := time.Since(start); d < r.s.o.RefusalFloor {
				t.Errorf("refusal %d took %s, under the floor", i, d)
			}
		}(i)
		time.Sleep(20 * time.Millisecond)
	}
	wg.Wait()
}

// Parallel attempts count from the start: an address gets no more checks
// at once than it has tries left, and one at a time after a pause.
func TestLockoutCountsPendingChecks(t *testing.T) {
	clk := &clock{t: time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)}
	l := newLockout(clk.now)
	ip := "10.2.0.1"
	for i := 0; i < lockoutThreshold; i++ {
		if d := l.Begin(ip); d != 0 {
			t.Fatalf("check %d refused: %s", i, d)
		}
	}
	if d := l.Begin(ip); d == 0 {
		t.Fatal("a fourth check ran while three were pending")
	}
	var pause time.Duration
	for i := 0; i < lockoutThreshold; i++ {
		pause = l.End(ip, false)
	}
	if pause != addressPause || l.Begin(ip) == 0 || l.Count(ip) != lockoutThreshold {
		t.Fatalf("not paused after three: %s", pause)
	}
	// Not held: a check that is not held by the pause still counts.
	if d := l.BeginHeld(ip, false); d != 0 {
		t.Fatalf("not held, yet refused: %s", d)
	}
	l.Cancel(ip)
	if l.Held(ip) != addressPause {
		t.Errorf("held %s", l.Held(ip))
	}
	clk.add(addressPause + time.Second)
	if d := l.Begin(ip); d != 0 {
		t.Fatalf("after the pause: %s", d)
	}
	if d := l.Begin(ip); d == 0 {
		t.Fatal("two checks at once after a pause")
	}
	if d := l.End(ip, false); d != addressPause {
		t.Errorf("next pause %s, want the same, flat", d)
	}
	l.Forget(ip)
	if l.Count(ip) != 0 || l.Wait(ip) != 0 {
		t.Error("Forget kept the count or pause")
	}
	if a := newAccountLockout(clk.now); a.pause != accountLock {
		t.Errorf("account lock %s", a.pause)
	}
	// A check that could not be made counts neither way.
	l2 := newLockout(clk.now)
	l2.Begin("10.2.0.2")
	l2.Cancel("10.2.0.2")
	if len(l2.m) != 0 {
		t.Errorf("cancelled check kept: %v", l2.m)
	}
}

// Each address counts on its own, IPv6 too (not by its /64); an address
// being paused is never forgotten to make room; many wrong passwords from
// many addresses slow every sign-in.
func TestLockoutKeysAndLimits(t *testing.T) {
	if lockKey("2001:db8:1:2::5") == lockKey("2001:db8:1:2:ffff::1") || lockKey("2001:db8:1:2::5") != lockKey("2001:DB8:1:2:0::5") {
		t.Errorf("IPv6 keys: %s %s", lockKey("2001:db8:1:2::5"), lockKey("2001:db8:1:2:ffff::1"))
	}
	if lockKey("fe80::1%eth0") != "fe80::1" {
		t.Errorf("zone kept: %s", lockKey("fe80::1%eth0"))
	}
	if lockKey("::ffff:10.0.0.1") != "10.0.0.1" || lockKey("10.0.0.1") != "10.0.0.1" {
		t.Errorf("IPv4 keys: %s", lockKey("::ffff:10.0.0.1"))
	}
	clk := &clock{t: time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)}
	l := newLockout(clk.now)
	for i := 0; i < lockoutThreshold; i++ {
		l.Begin("2001:db8:1:2::1")
		l.End("2001:db8:1:2::1", false)
	}
	if l.Wait("2001:db8:1:2::1") == 0 {
		t.Error("the address is not paused")
	}
	if l.Wait("2001:db8:1:2::99") != 0 {
		t.Error("another address of the same /64 is paused")
	}

	// Full of paused addresses: a new one is refused, none is forgotten.
	l = newLockout(clk.now)
	for i := 0; i < lockoutMaxIPs; i++ {
		l.m["k"+string(rune(i))] = &ipFails{count: lockoutThreshold, until: clk.now().Add(time.Hour), last: clk.now()}
	}
	if d := l.Begin("10.3.0.1"); d == 0 || len(l.m) != lockoutMaxIPs {
		t.Fatalf("a paused address was forgotten: %s %d", d, len(l.m))
	}
	l.m["k"+string(rune(0))].until = time.Time{}
	if d := l.Begin("10.3.0.1"); d != 0 {
		t.Fatalf("no room made from an address not paused: %s", d)
	}

	// Over every address together.
	l = newLockout(clk.now)
	for i := 0; i < globalFailLimit; i++ {
		ip := "10.4." + string(rune('0'+i/10)) + "." + string(rune('0'+i%10))
		if d := l.Begin(ip); d != 0 {
			t.Fatalf("check %d refused: %s", i, d)
		}
		l.End(ip, false)
	}
	if d := l.Begin("10.5.0.1"); d == 0 {
		t.Fatal("no overall slowdown")
	}
	clk.add(globalFailWindow + time.Second)
	if d := l.Begin("10.5.0.1"); d != 0 {
		t.Fatalf("still slowed after a minute: %s", d)
	}
}

// The session cookie works only from the browser that signed in.
func TestSessionBoundToBrowser(t *testing.T) {
	r := newRig(t)
	b := &browser{ip: "127.0.0.1"}
	if w := r.login(b, "admin", "right", false); w.Code != http.StatusOK {
		t.Fatalf("login %d", w.Code)
	}
	if !strings.HasPrefix(cookieName, "__Host-") {
		t.Errorf("cookie name %q", cookieName)
	}
	thief := &browser{ip: "127.0.0.2", cookie: b.cookie, csrf: b.csrf}
	if w := r.do(thief, http.MethodPost, "/web/call/Hello", `["x"]`, nil); w.Code != http.StatusUnauthorized {
		t.Errorf("cookie from another address: %d", w.Code)
	}
	if w := r.do(thief, http.MethodGet, "/", "", nil); w.Code != http.StatusSeeOther {
		t.Errorf("page from another address: %d", w.Code)
	}
	if w := r.do(b, http.MethodPost, "/web/call/Hello", `["x"]`, map[string]string{"User-Agent": "other-browser"}); w.Code != http.StatusUnauthorized {
		t.Errorf("cookie from another browser: %d", w.Code)
	}
	if w := r.do(b, http.MethodPost, "/web/call/Hello", `["x"]`, nil); w.Code != http.StatusOK {
		t.Errorf("own browser: %d", w.Code)
	}
}

// HSTS only for names other than localhost; extra names are served in
// local mode too.
func TestHSTSAndExtraHosts(t *testing.T) {
	for h, want := range map[string]bool{"localhost:18766": true, "127.0.0.1": true, "[::1]:1": true,
		"app.localhost": true, "backup.example.lan:18766": false, "192.168.0.5:18766": false} {
		if loopbackHost(h) != want {
			t.Errorf("loopbackHost(%q) = %v", h, !want)
		}
	}
	local := hostChecker(false, []string{"Proxy.Example."})
	if !local("proxy.example:443") || local("other.example:443") {
		t.Error("extra name in local mode")
	}
	r := newRig(t)
	w := r.do(&browser{ip: "127.0.0.1"}, http.MethodGet, "/web/login", "", nil)
	if w.Header().Get("Strict-Transport-Security") != "" {
		t.Error("HSTS for 127.0.0.1")
	}
}

// A refusal before any real check is timed against a hash of the
// computer's own kind; shadow ageing and expiry are kept.
func TestUnixRefusalTimingAndAgeing(t *testing.T) {
	yes := shadowHash(shadowYescrypt)
	sha := shadowHash(shadowSHA512)
	sh := [][]string{{"root", "!" + yes}, {"bob", sha}}
	if got := dummyHash(sh, ""); got != yes {
		t.Errorf("root's locked yescrypt not used: %q", got)
	}
	if got := dummyHash([][]string{{"root", "*"}, {"bob", sha}}, ""); got != sha {
		t.Errorf("first usable hash not used: %q", got)
	}
	defs := t.TempDir() + "/login.defs"
	if err := os.WriteFile(defs, []byte("# x\nENCRYPT_METHOD YESCRYPT\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := dummyHash([][]string{{"root", "!"}}, defs); got != dummyYescrypt {
		t.Errorf("login.defs method not used: %q", got)
	}
	if got := dummyHash(nil, ""); got != dummySHA512 {
		t.Errorf("default: %q", got)
	}
	for _, h := range []string{dummySHA512, dummySHA256, dummyYescrypt} {
		if _, err := VerifyShadowHash("x", h); err != nil {
			t.Errorf("dummy %q does not parse: %v", h[:4], err)
		}
	}

	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC) // day 20804
	for line, want := range map[string]string{
		"a:h:20804:0:99999:7:::":      "",
		"a:h:20700:0:90:7:::":         "password expired",
		"a:h:20700:0:90:7:5::":        "account inactive",
		"a:h:20700:0:200:7:5::":       "",
		"a:h:0:0:99999:7:::":          "must be changed",
		"a:h:20804:0:99999:7::20804:": "account expired",
		"a:h:20804:0:99999:7::20900:": "",
		"a:h::::::":                   "",
	} {
		if got := shadowRefused(strings.Split(line, ":"), now); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%s: %q, want %q", line, got, want)
		}
	}

	// Locked and aged accounts give ErrBadPassword with the reason for the
	// access log.
	aged := strings.Replace(shadowSHA512, ":20804:0:99999:7:::", ":20700:0:90:7:::", 1)
	u := writeAccountFiles(t, shadowYescrypt+"\n"+aged+"\n")
	_, err := u.Check("bob", "Bob-test-pw2")
	var rf *Refusal
	if !errors.Is(err, ErrBadPassword) || !errors.As(err, &rf) || !strings.Contains(rf.Detail, "expired") {
		t.Errorf("aged password: %v", err)
	}
	u = writeAccountFiles(t, shadowYescrypt+"\nbob:!"+sha+":20804:0:99999:7:::\n")
	if _, err := u.Check("bob", "Bob-test-pw2"); !errors.As(err, &rf) || !strings.Contains(rf.Detail, "locked") {
		t.Errorf("locked: %v", err)
	}
}

// Windows refusals name their reason for the access log.
func TestWindowsLogonDetail(t *testing.T) {
	if d := windowsLogonDetail(errLogonTypeNotGranted); !strings.Contains(d, "network sign-in") {
		t.Errorf("1385: %s", d)
	}
	if d := windowsLogonDetail(errLogonFailure); d != "incorrect account name or password" {
		t.Errorf("1326: %s", d)
	}
	if d := windowsLogonDetail(4242); !strings.Contains(d, "4242") {
		t.Errorf("other: %s", d)
	}
}

// A call that needs the password again: refused without it (the page is
// told to ask), refused with a wrong one (which counts toward the lockout),
// done with the right one, for that call only.
func TestCallConfirmPassword(t *testing.T) {
	r := newRig(t)
	ran := 0
	if err := r.s.o.Calls.SetCallerFunc("Pair", func(c *Caller, _ []json.RawMessage) (any, error) {
		if err := c.Confirm(); err != nil {
			return nil, err
		}
		if err := c.Confirm(); err != nil { // asked twice in one call: one check
			return nil, err
		}
		ran++
		// The password just typed again, in the command: left out of the log.
		c.Log(EventCommands, "changed", "before", "unlock right")
		return "done", nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.s.o.Calls.SetCallerFunc("Nope", nil); err == nil {
		t.Error("a name not on the list was accepted")
	}
	b := &browser{ip: "127.0.0.1"}
	if w := r.login(b, "admin", "right", false); w.Code != http.StatusOK {
		t.Fatalf("login %d", w.Code)
	}
	call := func(pw string) map[string]any {
		h := map[string]string{}
		if pw != "" {
			h[headerConfirm] = base64.StdEncoding.EncodeToString([]byte(pw))
		}
		return decode(t, r.do(b, http.MethodPost, "/web/call/Pair", `[]`, h))
	}
	if j := call(""); j["confirm"] != true || ran != 0 {
		t.Fatalf("no password: %v", j)
	}
	if j := call("wrong"); j["confirm"] != true || ran != 0 || r.logged(EventConfirmFailed) != 1 {
		t.Fatalf("wrong password: %v", j)
	}
	if j := call("right"); j["result"] != "done" || ran != 1 || r.logged(EventConfirm) != 1 || r.logged(EventCommands) != 1 {
		t.Fatalf("right password: %v, ran %d", j, ran)
	}
	r.mu.Lock()
	for _, l := range r.lines {
		if strings.Contains(l, "event="+EventCommands+" ") && (strings.Contains(l, "right") || !strings.Contains(l, `before="unlock [password removed]"`)) {
			t.Errorf("the typed password is not left out of the commands line")
		}
	}
	r.mu.Unlock()
	// Not kept for the next call.
	if j := call(""); j["confirm"] != true || ran != 1 {
		t.Fatalf("next call without: %v", j)
	}
	// Guesses at the account from elsewhere lock it on the web, but never
	// the signed in session's password typed again.
	r.failName(t, "admin", "10.8.0.")
	if r.s.acct.Wait(acctKey("admin")) == 0 {
		t.Fatal("account not paused by the guesses")
	}
	if j := call("right"); j["result"] != "done" || ran != 2 {
		t.Fatalf("password typed again while the account is paused: %v", j)
	}
	// Wrong passwords lock the address out, the right one then too.
	for i := 0; i < lockoutThreshold; i++ {
		call("wrong")
	}
	if j := call("right"); j["confirm"] != true || ran != 2 || !strings.Contains(j["error"].(string), "Too many") {
		t.Fatalf("while locked out: %v", j)
	}
	// Without a signed in caller a confirm is always refused.
	var nobody *Caller
	if err := nobody.Confirm(); err == nil {
		t.Error("nil caller confirmed")
	}
}

// A call that asks for the password again for something other than a Backup
// Set's commands says why, and the page gets it with the question; a wrong
// password keeps the why, so the box says it again.
func TestCallConfirmWhy(t *testing.T) {
	r := newRig(t)
	ran := 0
	if err := r.s.o.Calls.SetCallerFunc("Extra", func(c *Caller, _ []json.RawMessage) (any, error) {
		if err := c.ConfirmFor("It replaces files."); err != nil {
			return nil, err
		}
		ran++
		return "done", nil
	}); err != nil {
		t.Fatal(err)
	}
	b := &browser{ip: "127.0.0.1"}
	if w := r.login(b, "admin", "right", false); w.Code != http.StatusOK {
		t.Fatalf("login %d", w.Code)
	}
	call := func(pw string) map[string]any {
		h := map[string]string{}
		if pw != "" {
			h[headerConfirm] = base64.StdEncoding.EncodeToString([]byte(pw))
		}
		return decode(t, r.do(b, http.MethodPost, "/web/call/Extra", `[]`, h))
	}
	if j := call(""); j["confirm"] != true || j["why"] != "It replaces files." || ran != 0 {
		t.Fatalf("no password: %v", j)
	}
	if j := call("wrong"); j["confirm"] != true || j["why"] != "It replaces files." || ran != 0 {
		t.Fatalf("wrong password: %v", j)
	}
	if j := call("right"); j["result"] != "done" || j["why"] != nil || ran != 1 {
		t.Fatalf("right password: %v", j)
	}
	// A caller that cannot confirm (nil) is refused with the why too.
	var nobody *Caller
	var ce *ConfirmError
	if err := nobody.ConfirmFor("x"); !errors.As(err, &ce) || ce.Why != "x" {
		t.Errorf("nil caller: %v", err)
	}
}

// The password typed again must be the signed in account's own.
func TestConfirmOtherAccount(t *testing.T) {
	r := newRig(t)
	r.s.o.Auth = otherAuth{}
	_, err := r.s.confirmPassword(base64.StdEncoding.EncodeToString([]byte("right")), "admin", "10.9.0.1", "ua", "Pair")
	var ce *ConfirmError
	if !errors.As(err, &ce) {
		t.Fatalf("another account's password accepted: %v", err)
	}
	if _, err := r.s.confirmPassword("%%%", "admin", "10.9.0.1", "ua", "Pair"); !errors.As(err, &ce) {
		t.Fatalf("bad base64: %v", err)
	}
	long := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", MaxPasswordBytes+1)))
	if _, err := r.s.confirmPassword(long, "admin", "10.9.0.1", "ua", "Pair"); !errors.As(err, &ce) {
		t.Fatalf("long: %v", err)
	}
}

// otherAuth accepts any password as another account.
type otherAuth struct{}

func (otherAuth) Mode() string { return "system" }
func (otherAuth) Check(string, string) (string, error) {
	return "someone-else", nil
}

// web:closed reaches a browser whose buffer is full: older events give way.
func TestClosedNoticeWhenBufferFull(t *testing.T) {
	h := newHub()
	c := h.add("s1")
	for i := 0; i < cap(c.ch)+10; i++ {
		h.broadcast([]byte(`{"name":"backup:progress"}`))
	}
	h.closeSession("s1", ClosedNote{Reason: "force"})
	var last []byte
	for m := range c.ch {
		last = m
	}
	var ev struct{ Name string }
	if err := json.Unmarshal(last, &ev); err != nil || ev.Name != "web:closed" {
		t.Errorf("last event %s", last)
	}
}
