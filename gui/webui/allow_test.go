package webui

import (
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"
)

// allowOnly allows loopback and the given ranges (the service's
// api.AllowMatcher does the real work; its tests are in gui/api).
func allowOnly(ranges ...string) func(netip.Addr) bool {
	var ps []netip.Prefix
	for _, r := range ranges {
		ps = append(ps, netip.MustParsePrefix(r))
	}
	return func(a netip.Addr) bool {
		if a.IsLoopback() {
			return true
		}
		for _, p := range ps {
			if p.Contains(a) {
				return true
			}
		}
		return false
	}
}

// An address not on the list is refused before anything else: a plain 403
// page for every path, no sign-in tried (and so no lockout counted), no
// cookie, one line in the access log.
func TestAllowRefusesFirst(t *testing.T) {
	r := newRig(t)
	r.s.o.Allow = allowOnly("192.168.0.0/24", "fd00::/64")
	out := &browser{ip: "192.168.1.9"}
	for _, c := range []struct{ method, path, body string }{
		{http.MethodGet, "/", ""}, {http.MethodGet, "/web/login", ""}, {http.MethodGet, "/web/static/shim.js", ""},
		{http.MethodGet, "/assets/app.js", ""}, {http.MethodGet, "/web/session", ""}, {http.MethodGet, "/web/events", ""},
		{http.MethodPost, "/web/login", `{"account":"admin","password":"right"}`}, {http.MethodPost, "/web/call/Hello", `["x"]`},
		{http.MethodGet, "/nothing-here", ""},
	} {
		w := r.do(out, c.method, c.path, c.body, nil)
		if w.Code != http.StatusForbidden || w.Body.String() != RefusedPage {
			t.Errorf("%s %s: %d %q", c.method, c.path, w.Code, w.Body.String())
		}
		if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
			t.Errorf("%s %s: content type %q", c.method, c.path, ct)
		}
		if len(w.Result().Cookies()) != 0 {
			t.Errorf("%s %s: a cookie", c.method, c.path)
		}
	}
	if out.cookie != "" || r.s.sess.Current() != nil {
		t.Error("signed in from a refused address")
	}
	if r.logged(EventSignIn) != 0 || r.logged(EventSignInFailed) != 0 {
		t.Errorf("a sign-in was tried: %v", r.lines)
	}
	if n := r.logged(EventRefused); n != 1 {
		t.Errorf("refused lines %d, want 1 (one each 10 minutes for one address): %v", n, r.lines)
	}
	if !strings.Contains(r.lines[len(r.lines)-1], `ip="192.168.1.9"`) {
		t.Errorf("line: %s", r.lines[len(r.lines)-1])
	}

	// Allowed: IPv4, IPv6, IPv4 as IPv6, loopback.
	for _, ip := range []string{"192.168.0.20", "[fd00::20]", "[::ffff:192.168.0.21]", "127.0.0.1", "[::1]"} {
		b := &browser{ip: ip}
		if w := r.do(b, http.MethodGet, "/web/login", "", nil); w.Code != http.StatusOK {
			t.Errorf("%s: %d", ip, w.Code)
		}
	}
	for _, ip := range []string{"[fd01::20]", "[::ffff:192.168.1.21]", "10.0.0.1"} {
		b := &browser{ip: ip}
		if w := r.do(b, http.MethodGet, "/web/login", "", nil); w.Code != http.StatusForbidden {
			t.Errorf("%s: %d", ip, w.Code)
		}
	}
}

// From an allowed address on the network everything works as before:
// sign-in, HSTS, the Host check and the CSRF check.
func TestAllowKeepsTheOtherChecks(t *testing.T) {
	r := newRig(t)
	r.s.o.Allow = allowOnly("192.168.0.0/24")
	r.s.hostOK = hostChecker(true, nil)
	b := &browser{ip: "192.168.0.20"}
	if w := r.login(b, "admin", "right", false); w.Code != http.StatusOK {
		t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	w := r.do(b, http.MethodGet, "/", "", map[string]string{"Host": "192.168.0.2:18766"})
	if w.Code != http.StatusOK || w.Header().Get("Strict-Transport-Security") == "" {
		t.Errorf("page on the network: %d, HSTS %q", w.Code, w.Header().Get("Strict-Transport-Security"))
	}
	if w := r.do(b, http.MethodGet, "/", "", map[string]string{"Host": "evil.example"}); w.Code != http.StatusMisdirectedRequest {
		t.Errorf("unknown host: %d", w.Code)
	}
	csrf := b.csrf
	b.csrf = "wrong"
	if w := r.do(b, http.MethodPost, "/web/call/Hello", `["x"]`, nil); w.Code == http.StatusOK {
		t.Errorf("call with a wrong CSRF token: %d", w.Code)
	}
	b.csrf = csrf
	if w := r.do(b, http.MethodPost, "/web/call/Hello", `["x"]`, map[string]string{"Origin": "https://evil.example"}); w.Code != http.StatusForbidden {
		t.Errorf("call from another origin: %d", w.Code)
	}
	if w := r.do(b, http.MethodPost, "/web/call/Hello", `["x"]`, nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "hello x") {
		t.Errorf("call: %d %s", w.Code, w.Body)
	}
}

// Refused lines are rate limited: one each 10 minutes for one address, 20 a
// minute in all, and the next line says how many were left out.
func TestAllowRefusedLinesLimited(t *testing.T) {
	r := newRig(t)
	r.s.o.Allow = allowOnly()
	for i := 0; i < 30; i++ {
		r.do(&browser{ip: "203.0.113.9"}, http.MethodGet, "/", "", nil)
	}
	if n := r.logged(EventRefused); n != 1 {
		t.Fatalf("one address: %d lines", n)
	}
	for i := 0; i < 40; i++ {
		r.do(&browser{ip: fmt.Sprintf("203.0.113.%d", 100+i)}, http.MethodGet, "/", "", nil)
	}
	if n := r.logged(EventRefused); n != refusedPerMinute {
		t.Fatalf("many addresses: %d lines, want %d", n, refusedPerMinute)
	}
	r.clk.add(time.Minute)
	r.do(&browser{ip: "198.51.100.1"}, http.MethodGet, "/", "", nil)
	last := r.lines[len(r.lines)-1]
	// The 29 of the first address were told on the second line; 21 since.
	if r.logged(EventRefused) != refusedPerMinute+1 || !strings.Contains(last, "(21 more refused requests not logged)") {
		t.Errorf("after a minute: %s", last)
	}
	r.clk.add(refusedEvery)
	r.do(&browser{ip: "203.0.113.9"}, http.MethodGet, "/", "", nil)
	if r.logged(EventRefused) != refusedPerMinute+2 {
		t.Error("the same address 10 minutes later is not logged")
	}
}

// In a container, many different browsers from the gateway of its network
// give one warning (the access log, the service log, NATWarning).
func TestNATWarning(t *testing.T) {
	r := newRig(t)
	var notes []string
	r.s.o.Debug = func(s string) { notes = append(notes, s) }
	r.s.o.Allow = allowOnly("172.17.0.0/16")
	gw := netip.MustParseAddr("172.17.0.1")
	r.s.o.Gateway = func(a netip.Addr) bool { return a == gw }
	get := func(ip, agent string) {
		r.do(&browser{ip: ip}, http.MethodGet, "/web/login", "", map[string]string{"User-Agent": agent})
	}
	get("172.17.0.1", "browser A")
	get("172.17.0.1", "browser A")
	get("172.17.0.9", "browser B")
	get("172.17.0.9", "browser C")
	if r.s.NATWarning() != "" {
		t.Fatal("warned too soon")
	}
	get("172.17.0.1", "browser B")
	get("172.17.0.1", "browser C")
	get("172.17.0.1", "browser D")
	if w := r.s.NATWarning(); !strings.Contains(w, "172.17.0.1") || !strings.Contains(w, "host networking") {
		t.Errorf("warning %q", w)
	}
	if r.logged(EventNATWarning) != 1 || len(notes) != 1 {
		t.Errorf("warned %d times in the access log, %d in the service log", r.logged(EventNATWarning), len(notes))
	}
}
