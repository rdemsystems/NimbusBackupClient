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

// Incorrect passwords for one account from many addresses pause that
// account, whatever form its name is typed in, before the system's own
// lockout (pam_faillock) is reached; other accounts are not paused.
func TestLoginAccountThrottle(t *testing.T) {
	r := newRig(t)
	r.s.o.Auth = refusingBadAuth{}
	names := []string{"alice", "ALICE", `PBSTEST\alice`, "alice@pbstest.internal", "Alice"}
	for i := 0; i < lockoutThreshold; i++ {
		if w := r.login(&browser{ip: "10.7.0." + string(rune('1'+i))}, names[i], "x", false); w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d %s", i, w.Code, w.Body)
		}
	}
	if w := r.login(&browser{ip: "10.7.1.1"}, "alice", "x", false); w.Code != http.StatusTooManyRequests {
		t.Errorf("account not paused: %d %s", w.Code, w.Body)
	}
	if w := r.login(&browser{ip: "10.7.1.1"}, "bob", "x", false); w.Code != http.StatusUnauthorized {
		t.Errorf("another account paused too, or the address: %d %s", w.Code, w.Body)
	}
	if acctKey(`CORP\Alice`) != acctKey("alice@x.example") || acctKey("alice") == acctKey("alice2") {
		t.Error("account keys")
	}
}

// refusingBadAuth refuses every password as incorrect, at once.
type refusingBadAuth struct{}

func (refusingBadAuth) Mode() string { return "system" }

func (refusingBadAuth) Check(string, string) (string, error) { return "", ErrBadPassword }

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
			w := r.login(&browser{ip: "10.3.0." + string(rune('1'+i))}, "admin", "x", false)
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
		t.Fatal("a sixth check ran while five were pending")
	}
	var pause time.Duration
	for i := 0; i < lockoutThreshold; i++ {
		pause = l.End(ip, false)
	}
	if pause != lockoutBase || l.Begin(ip) == 0 {
		t.Fatalf("not paused after five: %s", pause)
	}
	clk.add(lockoutBase + time.Second)
	if d := l.Begin(ip); d != 0 {
		t.Fatalf("after the pause: %s", d)
	}
	if d := l.Begin(ip); d == 0 {
		t.Fatal("two checks at once after a pause")
	}
	if d := l.End(ip, false); d != 2*lockoutBase {
		t.Errorf("next pause %s", d)
	}
	// A check that could not be made counts neither way.
	l2 := newLockout(clk.now)
	l2.Begin("10.2.0.2")
	l2.Cancel("10.2.0.2")
	if len(l2.m) != 0 {
		t.Errorf("cancelled check kept: %v", l2.m)
	}
}

// IPv6 addresses count by their /64; an address being paused is never
// forgotten to make room; many wrong passwords from many addresses slow
// every sign-in.
func TestLockoutKeysAndLimits(t *testing.T) {
	if lockKey("2001:db8:1:2::5") != lockKey("2001:db8:1:2:ffff::1") || lockKey("2001:db8:1:2::5") == lockKey("2001:db8:1:3::5") {
		t.Errorf("IPv6 /64 keys: %s %s", lockKey("2001:db8:1:2::5"), lockKey("2001:db8:1:3::5"))
	}
	if lockKey("::ffff:10.0.0.1") != "10.0.0.1" || lockKey("10.0.0.1") != "10.0.0.1" {
		t.Errorf("IPv4 keys: %s", lockKey("::ffff:10.0.0.1"))
	}
	clk := &clock{t: time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)}
	l := newLockout(clk.now)
	for i := 0; i < lockoutThreshold; i++ {
		l.Begin("2001:db8:1:2::1")
		l.End("2001:db8:1:2::"+string(rune('a'+i)), false)
	}
	if l.Wait("2001:db8:1:2::99") == 0 {
		t.Error("another address of the same /64 is not paused")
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
	// Wrong passwords lock the address out, the right one then too.
	for i := 0; i < lockoutThreshold; i++ {
		call("wrong")
	}
	if j := call("right"); j["confirm"] != true || ran != 1 || !strings.Contains(j["error"].(string), "Too many") {
		t.Fatalf("while locked out: %v", j)
	}
	// Without a signed in caller a confirm is always refused.
	var nobody *Caller
	if err := nobody.Confirm(); err == nil {
		t.Error("nil caller confirmed")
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
