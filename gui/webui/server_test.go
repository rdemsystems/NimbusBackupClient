package webui

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

type fakeAuth struct{}

func (fakeAuth) Mode() string { return "system" }
func (fakeAuth) Check(account, password string) (string, error) {
	switch {
	case account == "admin" && password == "right":
		return "admin", nil
	case account == "user" && password == "right":
		return "", ErrNotAdmin
	}
	return "", ErrBadPassword
}

type target struct{}

func (target) Hello(name string) string           { return "hello " + name }
func (target) Fails() error                       { return errors.New("it failed") }
func (target) Sum(a, b int) (int, error)          { return a + b, nil }
func (target) Secret() string                     { return "not on the list" }
func (target) Panics() string                     { panic("boom") }
func (target) Pair(a string, b []string) []string { return append([]string{a}, b...) }

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type rig struct {
	t     *testing.T
	s     *Server
	h     http.Handler
	clk   *clock
	lines []string
	mu    sync.Mutex
}

func newRig(t *testing.T) *rig {
	t.Helper()
	d, err := NewDispatcher(target{}, []string{"Hello", "Fails", "Sum", "Panics", "Pair", "Extra"},
		map[string]CallFunc{"Extra": func([]json.RawMessage) (any, error) { return "special", nil }})
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, clk: &clock{t: time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)}}
	al := NewAccessLog(func(l string) { r.mu.Lock(); r.lines = append(r.lines, l); r.mu.Unlock() })
	al.now = r.clk.now
	s, err := New(Options{Auth: fakeAuth{}, Calls: d, Log: al, Now: r.clk.now, Title: "Salvanza",
		Assets: fstest.MapFS{"index.html": {Data: []byte("<html><head><title>x</title></head><body></body></html>")},
			"assets/app.js": {Data: []byte("app")}}})
	if err != nil {
		t.Fatal(err)
	}
	r.s, r.h = s, s.Handler()
	return r
}

func (r *rig) logged(event string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, l := range r.lines {
		if strings.Contains(l, "event="+event+" ") {
			n++
		}
	}
	return n
}

type browser struct {
	ip, cookie, csrf string
	// known is the known browser cookie (knownCookieName).
	known string
}

func (r *rig) do(b *browser, method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "https://127.0.0.1:18766"+path, strings.NewReader(body))
	req.RemoteAddr = b.ip + ":40000"
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Requested-With", "salvanza")
		if b.csrf != "" {
			req.Header.Set(headerCSRF, b.csrf)
		}
	}
	if b.cookie != "" {
		req.AddCookie(&http.Cookie{Name: cookieName, Value: b.cookie})
	}
	if b.known != "" {
		req.AddCookie(&http.Cookie{Name: knownCookieName, Value: b.known})
	}
	for k, v := range hdr {
		if k == "Host" {
			req.Host = v
			continue
		}
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	for _, c := range w.Result().Cookies() {
		switch c.Name {
		case cookieName:
			b.cookie = c.Value
		case knownCookieName:
			b.known = c.Value
		}
	}
	return w
}

func (r *rig) login(b *browser, account, pw string, force bool) *httptest.ResponseRecorder {
	body, _ := json.Marshal(loginRequest{Account: account, Password: pw, Force: force})
	w := r.do(b, http.MethodPost, "/web/login", string(body), nil)
	if w.Code == http.StatusOK {
		var j struct{ CSRF string }
		_ = json.Unmarshal(w.Body.Bytes(), &j)
		b.csrf = j.CSRF
	}
	return w
}

func decode(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("answer %d %q: %v", w.Code, w.Body.String(), err)
	}
	return m
}

func TestCookieFlagsAndPage(t *testing.T) {
	r := newRig(t)
	b := &browser{ip: "127.0.0.1"}
	if w := r.do(b, http.MethodGet, "/", "", nil); w.Code != http.StatusSeeOther {
		t.Fatalf("page before sign-in: %d", w.Code)
	}
	if w := r.do(b, http.MethodGet, "/assets/app.js", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("asset before sign-in: %d", w.Code)
	}
	w := r.login(b, "admin", "right", false)
	if w.Code != http.StatusOK {
		t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	var ck *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == cookieName {
			ck = c
		}
	}
	if ck == nil || !ck.HttpOnly || !ck.Secure || ck.SameSite != http.SameSiteStrictMode || ck.Path != "/" {
		t.Fatalf("cookie %+v", ck)
	}
	page := r.do(b, http.MethodGet, "/", "", nil)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `name="salvanza-web"`) || !strings.Contains(page.Body.String(), "/web/static/shim.js") {
		t.Fatalf("page: %d %s", page.Code, page.Body)
	}
	if csp := page.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") {
		t.Errorf("CSP %q", csp)
	}
	if r.logged(EventSignIn) != 1 {
		t.Errorf("sign-in not logged: %v", r.lines)
	}
}

func TestCallAllowListAndCSRF(t *testing.T) {
	r := newRig(t)
	b := &browser{ip: "127.0.0.1"}
	if w := r.do(b, http.MethodPost, "/web/call/Hello", `["x"]`, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("call without session: %d", w.Code)
	}
	r.login(b, "admin", "right", false)
	cases := []struct {
		method, body string
		code         int
		want         string
	}{
		{"Hello", `["web"]`, 200, `"result":"hello web"`},
		{"Sum", `[2,3]`, 200, `"result":5`},
		{"Fails", `[]`, 200, `"error":"it failed"`},
		{"Extra", `[]`, 200, `"result":"special"`},
		{"Pair", `["a",["b","c"]]`, 200, `"result":["a","b","c"]`},
		{"Secret", `[]`, 404, "not available"},
		{"Panics", `[]`, 200, "internal error"},
		{"Sum", `[1]`, 200, "takes 2 arguments"},
		{"Sum", `["x","y"]`, 200, "argument 1"},
	}
	for _, c := range cases {
		w := r.do(b, http.MethodPost, "/web/call/"+c.method, c.body, nil)
		if w.Code != c.code || !strings.Contains(w.Body.String(), c.want) {
			t.Errorf("%s %s: %d %s", c.method, c.body, w.Code, w.Body)
		}
	}
	// CSRF: wrong or missing token, missing X-Requested-With, another origin.
	for name, hdr := range map[string]map[string]string{
		"no token":     {headerCSRF: ""},
		"wrong token":  {headerCSRF: "0123"},
		"no xrw":       {"X-Requested-With": ""},
		"cross origin": {"Origin": "https://evil.example"},
		"form post":    {"Content-Type": "application/x-www-form-urlencoded"},
	} {
		w := r.do(b, http.MethodPost, "/web/call/Hello", `["x"]`, hdr)
		if w.Code == http.StatusOK {
			t.Errorf("%s: accepted", name)
		}
	}
	if w := r.do(b, http.MethodPost, "/web/call/Hello", `["x"]`, map[string]string{"Origin": "https://127.0.0.1:18766"}); w.Code != http.StatusOK {
		t.Errorf("same origin refused: %d", w.Code)
	}
}

func TestHostCheck(t *testing.T) {
	local := hostChecker(false, nil)
	for h, want := range map[string]bool{
		"127.0.0.1:18766": true, "localhost:18766": true, "[::1]:18766": true,
		"192.168.0.5:18766": false, "evil.example:18766": false, "127.0.0.1:1@x": false,
	} {
		if local(h) != want {
			t.Errorf("local %q: %v", h, !want)
		}
	}
	net := hostChecker(true, []string{"backup.example.lan"})
	for h, want := range map[string]bool{
		"192.168.0.5:18766": true, "[fe80::1]:18766": true, "backup.example.lan:18766": true,
		"evil.example:18766": false, "localhost": true,
	} {
		if net(h) != want {
			t.Errorf("network %q: %v", h, !want)
		}
	}
	r := newRig(t)
	req := httptest.NewRequest(http.MethodGet, "https://evil.example/web/login", nil)
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	if w.Code != http.StatusMisdirectedRequest {
		t.Errorf("rebinding host served: %d", w.Code)
	}
	if body := w.Body.String(); !strings.Contains(body, "salvanza-cli webui on -hosts evil.example\n") {
		t.Errorf("the page does not name the -hosts command: %q", body)
	}
}

// The page for an unlisted name shows the name only when it is a plain host
// name, and never the names already listed.
func TestUnlistedHostMessage(t *testing.T) {
	for host, want := range map[string]string{
		"NAS.example.lan:18766": "-hosts nas.example.lan\n",
		"nas.example.lan":       "under the name nas.example.lan.",
		"bad<script>:18766":     "-hosts <name>\n",
		"":                      "under this name.",
	} {
		if got := unlistedHostMessage(host); !strings.Contains(got, want) {
			t.Errorf("%q: %q has no %q", host, got, want)
		}
	}
	// An address is refused only on a local only page: -network, not -hosts.
	for _, host := range []string{"192.168.1.5:18766", "[fe80::1]:18766", "10.0.0.1"} {
		if got := unlistedHostMessage(host); !strings.Contains(got, "webui on -network") || strings.Contains(got, "-hosts") {
			t.Errorf("%q: %q", host, got)
		}
	}
	if strings.Contains(unlistedHostMessage("bad<script>"), "script") {
		t.Error("a name that is not a host name is shown")
	}
}

func TestOneSessionForceClose(t *testing.T) {
	r := newRig(t)
	first := &browser{ip: "127.0.0.1"}
	second := &browser{ip: "127.0.0.2"}
	r.login(first, "admin", "right", false)
	firstCookie := first.cookie

	// A wrong password learns nothing about the open session.
	if w := r.login(second, "admin", "wrong", false); w.Code != http.StatusUnauthorized || strings.Contains(w.Body.String(), "127.0.0.1") {
		t.Fatalf("wrong password: %d %s", w.Code, w.Body)
	}
	w := r.login(second, "admin", "right", false)
	if w.Code != http.StatusConflict {
		t.Fatalf("second sign-in: %d %s", w.Code, w.Body)
	}
	open := decode(t, w)["open"].(map[string]any)
	if open["ip"] != "127.0.0.1" || open["account"] != "admin" {
		t.Fatalf("conflict %v", open)
	}
	// The first session still works; the second has none.
	if w := r.do(first, http.MethodPost, "/web/call/Hello", `["a"]`, nil); w.Code != 200 {
		t.Fatalf("first after conflict: %d", w.Code)
	}
	// Continuing needs the password again: force with a wrong one fails.
	if w := r.login(second, "admin", "wrong", true); w.Code != http.StatusUnauthorized {
		t.Fatalf("force with wrong password: %d", w.Code)
	}
	// The first browser follows the events, and is told when it is closed.
	c := r.s.hub.add(firstCookie)
	r.clk.add(time.Minute)
	if w := r.login(second, "admin", "right", true); w.Code != http.StatusOK {
		t.Fatalf("force: %d %s", w.Code, w.Body)
	}
	msg := <-c.ch
	if !strings.Contains(string(msg), `"web:closed"`) || !strings.Contains(string(msg), `"reason":"force"`) || !strings.Contains(string(msg), `"ip":"127.0.0.2"`) {
		t.Errorf("closed event %s", msg)
	}
	if _, open := <-c.ch; open {
		t.Error("the closed session's stream stays open")
	}
	w = r.do(first, http.MethodPost, "/web/call/Hello", `["a"]`, nil)
	j := decode(t, w)
	closed, _ := j["closed"].(map[string]any)
	if w.Code != http.StatusUnauthorized || closed["reason"] != "force" || closed["ip"] != "127.0.0.2" || closed["account"] != "admin" {
		t.Fatalf("first after force: %d %v", w.Code, j)
	}
	st := decode(t, r.do(first, http.MethodGet, "/web/session", "", nil))
	if st["signedIn"] != false || st["closed"] == nil {
		t.Errorf("first session state %v", st)
	}
	if r.logged(EventForceClose) != 1 {
		t.Errorf("force-close not logged: %v", r.lines)
	}
	if w := r.do(second, http.MethodPost, "/web/call/Hello", `["b"]`, nil); w.Code != 200 {
		t.Errorf("second after force: %d", w.Code)
	}
	// Signing in again from the same browser makes a new session ID.
	old := second.cookie
	r.login(second, "admin", "right", false)
	if second.cookie == old {
		t.Error("session ID not renewed at sign-in")
	}
}

func TestIdleTimeout(t *testing.T) {
	r := newRig(t)
	b := &browser{ip: "127.0.0.1"}
	r.login(b, "admin", "right", false)
	// Background calls do not keep the session alive; activity does.
	r.clk.add(20 * time.Minute)
	r.do(b, http.MethodPost, "/web/call/Hello", `["a"]`, nil)
	r.do(b, http.MethodPost, "/web/activity", `{}`, nil)
	r.clk.add(20 * time.Minute)
	if w := r.do(b, http.MethodPost, "/web/call/Hello", `["a"]`, nil); w.Code != 200 {
		t.Fatalf("after activity: %d", w.Code)
	}
	r.clk.add(11 * time.Minute)
	w := r.do(b, http.MethodPost, "/web/call/Hello", `["a"]`, nil)
	closed, _ := decode(t, w)["closed"].(map[string]any)
	if w.Code != http.StatusUnauthorized || closed["reason"] != "idle" {
		t.Fatalf("idle: %d %s", w.Code, w.Body)
	}
	if r.logged(EventIdleTimeout) != 1 {
		t.Errorf("idle timeout logged %d times: %v", r.logged(EventIdleTimeout), r.lines)
	}
	// The slot is free: another browser signs in without a conflict.
	if w := r.login(&browser{ip: "127.0.0.3"}, "admin", "right", false); w.Code != 200 {
		t.Errorf("after idle: %d", w.Code)
	}
	// The ticker path ends an idle session with nobody asking.
	r.clk.add(31 * time.Minute)
	r.s.checkIdle()
	if r.s.sess.Current() != nil || r.logged(EventIdleTimeout) != 2 {
		t.Errorf("ticker idle: %v", r.lines)
	}
}

func TestLockout(t *testing.T) {
	r := newRig(t)
	b := &browser{ip: "10.0.0.9"}
	for i := 0; i < lockoutThreshold-1; i++ {
		if w := r.login(b, "admin", "nope", false); w.Code != http.StatusUnauthorized {
			t.Fatalf("try %d: %d", i, w.Code)
		}
	}
	// The warning before the attempt that locks the name; then that
	// attempt, the address's third: the address is paused (this rig
	// blocks nothing) and the name locked.
	if w := r.login(b, "admin", "nope", false); w.Code != http.StatusPreconditionRequired {
		t.Fatalf("no warning: %d %s", w.Code, w.Body)
	}
	if res := r.loginAccept(b, "admin", "nope"); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("third: %d", res.StatusCode)
	}
	// Locked: even the right password is not checked.
	if w := r.login(b, "admin", "right", false); w.Code != http.StatusTooManyRequests {
		t.Fatalf("locked: %d", w.Code)
	}
	if d := r.s.lock.Wait("10.0.0.9"); d != addressPause {
		t.Errorf("address pause %s, want %s", d, addressPause)
	}
	// Another address is not paused, but the name is locked from any
	// address. A non-admin's right password gets the same answer as an
	// incorrect one (the reason is in the access log only).
	if w := r.login(&browser{ip: "10.0.0.12"}, "admin", "right", false); w.Code != http.StatusTooManyRequests {
		t.Fatalf("account not locked from another address: %d", w.Code)
	}
	wrong := r.login(&browser{ip: "10.0.0.11"}, "user", "nope", false)
	if w := r.login(&browser{ip: "10.0.0.10"}, "user", "right", false); w.Code != http.StatusUnauthorized ||
		w.Body.String() != wrong.Body.String() {
		t.Fatalf("non-admin elsewhere: %d %s, incorrect password: %s", w.Code, w.Body, wrong.Body)
	}
	if !strings.Contains(strings.Join(r.lines, ""), "not an administrator") {
		t.Errorf("the reason is not in the access log: %v", r.lines)
	}
	// After the pause and the lock, one more incorrect password (after the
	// warning, which says three) pauses and locks again, as long: flat.
	r.clk.add(addressPause + time.Second)
	w := r.login(b, "admin", "nope", false)
	if m := decode(t, w); w.Code != http.StatusPreconditionRequired || !strings.HasPrefix(m["error"].(string), "Three incorrect passwords") {
		t.Fatalf("warning after the lock: %d %v", w.Code, m)
	}
	if res := r.loginAccept(b, "admin", "nope"); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("after the pause: %d", res.StatusCode)
	}
	if d := r.s.lock.Wait("10.0.0.9"); d != addressPause {
		t.Errorf("second pause %s", d)
	}
	if d := r.s.acct.Wait(acctKey("admin")); d != accountLock {
		t.Errorf("second lock %s", d)
	}
	r.clk.add(addressPause + time.Second)
	if res := r.loginAccept(b, "admin", "right"); res.StatusCode != http.StatusOK {
		t.Fatalf("right password after the pause: %d", res.StatusCode)
	}
	if r.s.lock.Wait("10.0.0.9") != 0 || r.s.acct.Count(acctKey("admin")) != 0 || r.logged(EventLockout) != 4 || r.logged(EventSignInFailed) < 7 {
		t.Errorf("log %v", r.lines)
	}
	for _, l := range r.lines {
		if strings.Contains(l, "nope") || strings.Contains(l, "right") {
			t.Errorf("a password in the log: %s", l)
		}
	}
}

func TestLogoutAndAccessLogLine(t *testing.T) {
	r := newRig(t)
	b := &browser{ip: "127.0.0.1"}
	r.login(b, "admin", "right", false)
	if w := r.do(b, http.MethodPost, "/web/logout", `{}`, map[string]string{headerCSRF: "bad"}); w.Code != http.StatusForbidden {
		t.Fatalf("logout without CSRF: %d", w.Code)
	}
	if w := r.do(b, http.MethodPost, "/web/logout", `{}`, nil); w.Code != 200 {
		t.Fatalf("logout: %d", w.Code)
	}
	if r.s.sess.Current() != nil || r.logged(EventSignOut) != 1 {
		t.Fatalf("after logout: %v", r.lines)
	}
	al := NewAccessLog(func(l string) { r.lines = append(r.lines, l) })
	al.Log(EventSignIn, "ro\not", "1.2.3.4", `Mozilla "x"`, "")
	last := r.lines[len(r.lines)-1]
	if strings.Count(last, "\n") != 1 || !strings.Contains(last, `account="ro\x0aot"`) || !strings.Contains(last, `agent="Mozilla \"x\""`) {
		t.Errorf("line %q", last)
	}
	al.Log(EventCommands, "admin", "1.2.3.4", "", "before \"C:\\pre.bat\"\u2028x\r")
	last = r.lines[len(r.lines)-1]
	if strings.Count(last, "\n") != 1 || !strings.Contains(last, `detail="before \"C:\\pre.bat\"\u2028x\x0d"`) {
		t.Errorf("line %q", last)
	}
}

func TestDispatcherRefusesUnknownNames(t *testing.T) {
	if _, err := NewDispatcher(target{}, []string{"Hello", "Nope"}, nil); err == nil || !strings.Contains(err.Error(), "Nope") {
		t.Errorf("missing method not reported: %v", err)
	}
	d, _ := NewDispatcher(target{}, []string{"Hello"}, nil)
	if _, err := d.Call("Secret", nil); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("Secret: %v", err)
	}
}

func TestSelfSignedCert(t *testing.T) {
	dir := t.TempDir()
	c1, fp1, err := SelfSignedTLS(dir)
	if err != nil || c1 == nil || len(fp1) != 95 {
		t.Fatalf("%v %q", err, fp1)
	}
	_, fp2, err := SelfSignedTLS(dir)
	if err != nil || fp2 != fp1 {
		t.Errorf("not reused: %q %q %v", fp1, fp2, err)
	}
}
