// Package webui is the background service's web interface: it serves the
// app's own screens (the React frontend the desktop app shows) to a browser
// over HTTPS, runs the page's calls on the service's App through an allow
// list, streams the service's events to the page, and lets only one signed
// in administrator use it at a time.
package webui

import (
	"bytes"
	"context"
	"crypto/tls"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
)

//go:embed static
var staticFiles embed.FS

// Options configure the web interface.
type Options struct {
	// Addr is the address to listen on, host:port.
	Addr string
	// Network: listen for other computers too. Without it only 127.0.0.1
	// (and the computer's own names) are served.
	Network bool
	// ExtraHosts are more host names a browser may use to reach the page
	// (a reverse proxy's or a DNS alias), besides the computer's own names
	// and addresses.
	ExtraHosts []string
	// Allow, when set, is asked first about every request's address, before
	// sign-in and every other check: a refused address gets a plain 403 page
	// (RefusedPage) and a line in the access log (not more than one each
	// 10 minutes for one address, and 20 a minute in all).
	Allow func(netip.Addr) bool
	// Deny, when set, is asked before Allow: an address it names is refused
	// whatever the allow list says (DeniedPage), this computer's own too.
	Deny func(netip.Addr) bool
	// Blocks are the automatic blocks (nil: no address is blocked
	// automatically). A blocked address is refused (BlockedPage) unless the
	// request belongs to a session already signed in from it.
	Blocks *BlockList
	// BlockTime is how long an automatic block lasts (0: twice
	// pam_faillock's unlock_time when it is in the sign-in's rules, else
	// DefaultBlockTime).
	BlockTime time.Duration
	// NeverBlock, when set, names the addresses never blocked
	// automatically (this computer's own, trusted proxies); loopback never
	// is. Their address pauses still apply.
	NeverBlock func(netip.Addr) bool
	// Faillock, when set, is pam_faillock's state (Linux, the computer's
	// own sign-in): a browser not known for the account never makes the
	// attempt that would lock it, and a known one is warned first.
	Faillock FaillockSource
	// Gateway, when set, says an address is the gateway of a container's
	// network: many different browsers from it give NATWarning.
	Gateway func(netip.Addr) bool
	TLS     *tls.Config
	Auth    Authenticator
	// RefusalFloor is the least time a refused password takes to answer
	// (RefusalFloor), so its time tells nothing: a wrong password, an
	// unknown account and one that is not an administrator all take as
	// long. It is waited after the check's slot is given back, so slow
	// refusals do not hold up other sign-ins. 0: answer at once.
	RefusalFloor time.Duration
	Calls        *Dispatcher
	// Assets is the built frontend (index.html at its root).
	Assets fs.FS
	// Log is the access log; Debug, if set, takes other notes (errors).
	Log   *AccessLog
	Debug func(string)
	// Title is the product's name, for the sign-in page.
	Title string
	// Idle is the idle timeout (30 minutes when 0).
	Idle time.Duration
	// Now is the clock (tests).
	Now func() time.Time
}

// DefaultIdle is the idle timeout when Options.Idle is 0.
const DefaultIdle = 30 * time.Minute

// Server is the web interface.
type Server struct {
	o    Options
	sess *sessions
	lock *lockout
	// acct is a lockout per account name as typed (acctKey), so guesses
	// from many addresses at one account are stopped too: the answer to the
	// incorrect password before the lock warns, the lock lasts accountLock,
	// and a known browser of the account (knownBrowser) neither counts to
	// it nor is held by it. The guesses it lets through still
	// reach PAM, where pam_faillock may count them as it counts ssh's;
	// Options.Faillock keeps them below faillock's lock (faillockGate).
	acct *lockout
	// kb is a lockout per known browser and account (knownKey): its own
	// count, with waits that grow (knownPause).
	kb *lockout
	// fails are the incorrect passwords per account (acctKey) with their
	// times, for faillockGate: an account the system does not know has no
	// faillock count, so this count stands in for it and the page answers
	// alike for every name.
	fails *failTimes
	// running counts the checks of each account under way while
	// pam_faillock is active (faillockGate).
	running *inflight
	hub     *hub
	checks  chan struct{}
	// ipChecks counts the checks running per address (lockKey): one
	// address may hold at most maxChecksPerIP of the check slots.
	ipMu     sync.Mutex
	ipChecks map[string]int
	index    []byte
	assets   http.Handler
	hostOK   func(string) bool
	srv      *http.Server
	stopOnce sync.Once
	stop     chan struct{}
	refused  refusals
	nat      natWatch
}

const (
	// cookieName has the __Host- prefix: browsers take it only when Secure,
	// with Path=/ and no Domain, so no other host's page can set it.
	cookieName      = "__Host-salvanza_web"
	headerCSRF      = "X-Salvanza-CSRF"
	headerConfirm   = "X-Salvanza-Confirm"
	headerRequested = "X-Requested-With"
	requestedValue  = "salvanza"
	maxCallBody     = 8 << 20
	maxLoginBody    = 16 << 10
	maxAccountBytes = 256
	// maxParallelChecks is how many password checks run at once.
	maxParallelChecks = 2
	// maxChecksPerIP is how many of them one address may hold, so one
	// address cannot keep every other sign-in out with slow checks. People
	// behind one proxy or NAT share an address, so their sign-ins take turns.
	maxChecksPerIP = 1
	// signInRefused is the page's one message for a refused sign-in.
	signInRefused = "The account name or password is incorrect, or this account is not permitted to sign in here."
)

// New prepares the web interface.
func New(o Options) (*Server, error) {
	if o.Auth == nil || o.Calls == nil || o.Assets == nil {
		return nil, errors.New("web interface: sign-in, calls and the frontend are needed")
	}
	if o.Idle <= 0 {
		o.Idle = DefaultIdle
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	index, err := fs.ReadFile(o.Assets, "index.html")
	if err != nil {
		return nil, fmt.Errorf("web interface: the frontend has no index.html: %w", err)
	}
	s := &Server{
		o:        o,
		sess:     newSessions(o.Idle, o.Now),
		lock:     newLockout(o.Now),
		acct:     newAccountLockout(o.Now),
		kb:       newKnownLockout(o.Now),
		fails:    &failTimes{m: map[string][]time.Time{}},
		running:  &inflight{m: map[string]int{}},
		hub:      newHub(),
		checks:   make(chan struct{}, maxParallelChecks),
		ipChecks: map[string]int{},
		index:    index,
		assets:   http.FileServer(http.FS(o.Assets)),
		stop:     make(chan struct{}),
	}
	s.hostOK = hostChecker(o.Network, o.ExtraHosts)
	if o.Blocks != nil {
		// A block lifted by hand frees the address at once: its pause,
		// kept under the block, goes too.
		o.Blocks.OnLifted(s.lock.Forget)
	}
	return s, nil
}

// Emit sends an event to the signed in page, as the desktop app's
// EventsEmit does to its window.
func (s *Server) Emit(name string, data ...any) {
	if data == nil {
		data = []any{}
	}
	b, err := json.Marshal(map[string]any{"name": name, "data": data})
	if err != nil {
		s.debug(fmt.Sprintf("web interface: event %s: %v", name, err))
		return
	}
	s.hub.broadcast(b)
}

// Listening reports whether a browser is following the events now.
func (s *Server) Listening() bool { return s.hub.count() > 0 }

func (s *Server) debug(msg string) {
	if s.o.Debug != nil {
		s.o.Debug(msg)
	}
}

// Serve listens on Options.Addr and serves until Close. It returns once the
// listener is open (or failed to open).
func (s *Server) Serve() error {
	ln, err := net.Listen("tcp", s.o.Addr)
	if err != nil {
		return err
	}
	return s.ServeListener(ln)
}

// ServeListener serves on ln (tests), in the background.
func (s *Server) ServeListener(ln net.Listener) error {
	if s.o.TLS == nil {
		_ = ln.Close()
		return errors.New("web interface: HTTPS only, no certificate")
	}
	s.srv = &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          nil,
	}
	// http:// on this port gets a redirect to https:// (redirect.go).
	tl := tls.NewListener(s.newRedirectListener(ln), s.o.TLS)
	go func() {
		if err := s.srv.Serve(tl); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.debug(fmt.Sprintf("web interface: %v", err))
		}
	}()
	go s.idleLoop()
	return nil
}

// Close stops the web interface; the live session ends (the browser is
// told).
func (s *Server) Close() {
	s.stopOnce.Do(func() {
		close(s.stop)
		if cur := s.sess.Current(); cur != nil {
			if ended := s.sess.End(cur.ID, "stopped"); ended != nil {
				s.hub.closeSession(ended.ID, ClosedNote{At: s.o.Now(), Reason: "stopped"})
			}
		}
		if s.srv != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = s.srv.Shutdown(ctx)
		}
	})
}

// idleLoop ends an idle session on time, so the access log shows it and the
// page is told, even when the browser has gone.
func (s *Server) idleLoop() {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
			s.checkIdle()
			// Blocks whose time is up end in the access log on time.
			s.o.Blocks.Prune()
		}
	}
}

func (s *Server) checkIdle() {
	if ended := s.sess.Expire(); ended != nil {
		s.idled(ended)
	}
}

func (s *Server) idled(ended *Session) {
	s.o.Log.Log(EventIdleTimeout, ended.Account, ended.IP, ended.UserAgent, fmt.Sprintf("no activity for %s", s.o.Idle))
	s.hub.closeSession(ended.ID, ClosedNote{At: s.o.Now(), Reason: "idle"})
}

// Handler is the web interface's HTTP handler, with every check.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /web/login", s.handleLoginPage)
	mux.HandleFunc("GET /web/static/{file}", s.handleStatic)
	mux.HandleFunc("GET /web/session", s.handleSession)
	mux.HandleFunc("POST /web/login", s.handleLogin)
	mux.HandleFunc("POST /web/logout", s.handleLogout)
	mux.HandleFunc("POST /web/activity", s.handleActivity)
	mux.HandleFunc("POST /web/call/{method}", s.handleCall)
	mux.HandleFunc("GET /web/events", s.handleEvents)
	mux.HandleFunc("GET /{$}", s.handlePage)
	mux.HandleFunc("GET /index.html", s.handlePage)
	mux.HandleFunc("GET /", s.handleAsset)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The address first, before anything else.
		if !s.allowed(w, r) {
			return
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		// Not for localhost: HSTS there would hold for every other program a
		// browser reaches on this computer's localhost.
		if !loopbackHost(r.Host) {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'; object-src 'none'")
		if !s.hostOK(r.Host) {
			http.Error(w, unlistedHostMessage(r.Host), http.StatusMisdirectedRequest)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// clientIP is the address the request came from (a proxy's own address
// behind one: X-Forwarded-For is not trusted).
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) setCookie(w http.ResponseWriter, value string) {
	c := &http.Cookie{Name: cookieName, Value: value, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode}
	if value == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

func sessionID(r *http.Request) string {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

// sameOrigin refuses a request whose Origin names another site.
func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return true
	}
	u, err := url.Parse(o)
	return err == nil && u.Scheme == "https" && strings.EqualFold(u.Host, r.Host)
}

// postChecks are the checks every POST gets: the page's own header (a
// cross site form cannot send it, and a cross site script needs a CORS
// preflight, which is refused), the same origin, and a JSON body.
func postChecks(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get(headerRequested) != requestedValue || !sameOrigin(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "request refused"})
		return false
	}
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "JSON expected"})
		return false
	}
	return true
}

func readJSON(w http.ResponseWriter, r *http.Request, max int64, into any) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, max))
	if err == nil && len(bytes.TrimSpace(body)) > 0 {
		err = json.Unmarshal(body, into)
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return false
	}
	return true
}

// lookup is sessions.Lookup for the request's cookie, held to the browser
// that signed in: the same address and the same user agent. Browsers send a
// cookie to every port of a host, so another HTTPS service on this computer
// can be sent it; from another address or another program it does not work.
func (s *Server) lookup(r *http.Request) (cur *Session, note *ClosedNote, idled *Session) {
	cur, note, idled = s.sess.Lookup(sessionID(r))
	if cur != nil && (cur.IP != clientIP(r) || cur.UserAgent != r.UserAgent()) {
		s.debug(fmt.Sprintf("web interface: session cookie of %s refused from %s", cur.IP, clientIP(r)))
		return nil, nil, idled
	}
	return cur, note, idled
}

// session finds the live session of the request. Without one it answers
// 401, with the note of the session the browser held if it ended.
func (s *Server) session(w http.ResponseWriter, r *http.Request) *Session {
	cur, note, idled := s.lookup(r)
	if idled != nil {
		s.idled(idled)
		if cur == nil && sameToken(idled.ID, sessionID(r)) {
			note = &ClosedNote{At: s.o.Now(), Reason: "idle"}
		}
	}
	if cur == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "sign in first", "login": true, "closed": note})
		return nil
	}
	return cur
}

// sessionWithCSRF is session plus the CSRF token check.
func (s *Server) sessionWithCSRF(w http.ResponseWriter, r *http.Request) *Session {
	cur := s.session(w, r)
	if cur == nil {
		return nil
	}
	if !sameToken(cur.CSRF, r.Header.Get(headerCSRF)) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "request refused (CSRF token)"})
		return nil
	}
	return cur
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	cur, note, idled := s.lookup(r)
	if idled != nil {
		s.idled(idled)
		if cur == nil && sameToken(idled.ID, sessionID(r)) {
			note = &ClosedNote{At: s.o.Now(), Reason: "idle"}
		}
	}
	st := map[string]any{"signedIn": cur != nil, "mode": s.o.Auth.Mode(), "title": s.o.Title, "idleMinutes": int(s.o.Idle / time.Minute)}
	if cur != nil {
		st["account"] = cur.Account
		st["csrf"] = cur.CSRF
	} else if note != nil {
		st["closed"] = note
	}
	// Where this build cannot check the computer's accounts, the sign-in page
	// says so before anyone tries, not only after.
	if cur == nil && s.o.Auth.Mode() == "system" {
		if n := SystemSignInNote(); n != "" {
			st["unavailable"] = (&UnavailableError{Reason: n}).PageReason()
		}
	}
	writeJSON(w, http.StatusOK, st)
}

// The answers to a sign-in with an empty field (the page shows the same).
const (
	enterAccount  = "The account name is empty. Enter an account name."
	enterPassword = "The password is empty. Enter a password."
)

type loginRequest struct {
	Account  string `json:"account"`
	Password string `json:"password"`
	Force    bool   `json:"force"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !postChecks(w, r) {
		return
	}
	var req loginRequest
	if !readJSON(w, r, maxLoginBody, &req) {
		return
	}
	ip, ua := clientIP(r), r.UserAgent()
	if len(req.Account) > maxAccountBytes {
		req.Account = req.Account[:maxAccountBytes]
	}
	if len(req.Password) > MaxPasswordBytes {
		s.o.Log.Log(EventSignInFailed, req.Account, ip, ua, "password longer than the limit, not checked")
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("Passwords longer than %d bytes are not accepted here.", MaxPasswordBytes)})
		return
	}
	// An empty account name or password is never checked, so it is not an
	// incorrect password and counts nowhere (the page stops it before
	// sending; this answers anything else that sends one).
	if s.o.Auth.Mode() != "password" && strings.TrimSpace(req.Account) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": enterAccount, "field": "account"})
		return
	}
	if req.Password == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": enterPassword, "field": "password"})
		return
	}
	// A browser that has signed in to this account before is not held by
	// the account name's lock (knownBrowser) and its checks do not count to
	// it: it has its own count and waits (beginKnownCheck); the address's
	// block or pause still holds it.
	acct := acctKey(req.Account)
	known := s.knownBrowser(r, req.Account)
	// pam_faillock: never the attempt that locks the account from a
	// browser not known for it; a known one was warned with the incorrect
	// password before (failureNote), and goes ahead.
	g, release := s.faillockGate(req.Account, ip, known, known)
	defer release()
	if g != nil {
		if g.block {
			if left := s.autoBlock(ip, req.Account, ua, "stopped before pam_faillock's lock of the account"); left > g.wait {
				g.wait = left
			}
			g.message = pauseMessage(g.wait)
		}
		s.o.Log.Log(EventSignInFailed, req.Account, ip, ua, g.detail)
		if g.refused {
			s.refuseUnchecked(w, req.Account, acct, ip, ua)
			return
		}
		body := map[string]any{"error": g.message}
		if g.wait > 0 {
			body["wait"] = int(g.wait.Seconds()) + 1
		}
		writeJSON(w, g.status, body)
		return
	}
	var tk *checkTicket
	var no *checkRefusal
	if known {
		tk, no = s.beginKnownCheck(ip, knownCountKey(r))
	} else {
		tk, no = s.beginCheck(ip, acct, true)
	}
	if no != nil {
		s.o.Log.Log(EventSignInFailed, req.Account, ip, ua, no.detail)
		writeJSON(w, no.status, map[string]any{"error": no.message, "wait": no.wait})
		return
	}
	// The slots go back even if the check panics (net/http recovers it).
	defer tk.end(checkCancelled)
	start := time.Now()
	account, sid, err := checkIdentity(s.o.Auth, req.Account, req.Password, ip)
	if err != nil {
		var un *UnavailableError
		if errors.As(err, &un) {
			tk.end(checkCancelled)
			s.o.Log.Log(EventSignInFailed, req.Account, ip, ua, "sign-in unavailable: "+un.Error())
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": un.PageReason()})
			return
		}
		// One message for every refusal, so the page never confirms that an
		// account exists, that a password is right, or who is an
		// administrator; the access log keeps the reason.
		detail := "incorrect account name or password"
		var rf *Refusal
		switch {
		case errors.As(err, &rf):
			detail = rf.Detail
		case errors.Is(err, ErrNotAdmin):
			detail = "password accepted, but not an administrator"
		case !errors.Is(err, ErrBadPassword):
			detail = "not checked: " + err.Error()
		}
		s.o.Log.Log(EventSignInFailed, req.Account, ip, ua, detail)
		s.noteFailure(req.Account, ip, err)
		p := tk.end(checkFailed)
		var note string
		if known {
			note = s.knownNote(req.Account, tk.acct, p)
			if p.account > 0 {
				s.o.Log.Log(EventLockout, req.Account, ip, ua, fmt.Sprintf("this browser, which has signed in to the account before, waits %s after %d incorrect passwords in a row", p.account, s.kb.Count(tk.acct)))
			}
		} else {
			s.logPauses(req.Account, ip, ua, p)
			note = s.failureNote(req.Account, acct, false, p)
		}
		s.holdRefusal(start)
		writeJSON(w, http.StatusUnauthorized, refusedBody(note))
		return
	}
	tk.end(checkPassed)
	if known {
		// The right password clears the name's count too, as from any
		// browser.
		s.acct.Forget(acct)
	}
	s.noteSuccess(req.Account, ip)
	// The password was right: this browser is known for the account from
	// now on, whether or not a session opens below.
	s.setKnown(w, req.Account)
	// Every sign-in that passes is an administrator's: the system's sign-in
	// refuses other accounts (ErrNotAdmin), and the web password is the
	// administrator's own. Session.Admin is kept with the session so that
	// what changes files on this computer can be held to it, also once other
	// accounts may sign in.
	started, conflict, replaced := s.sess.BeginSID(sessionID(r), account, sid, true, ip, ua, req.Force)
	if conflict != nil {
		// The password was right: only now may the page learn that someone
		// else is signed in, and the next step needs the password again.
		writeJSON(w, http.StatusConflict, map[string]any{"error": "A session is already open.",
			"open": map[string]any{"ip": conflict.IP, "since": conflict.Started, "account": conflict.Account}})
		return
	}
	if replaced != nil {
		s.o.Log.Log(EventForceClose, account, ip, ua, fmt.Sprintf("closed the session of %s from %s (signed in %s)",
			replaced.Account, replaced.IP, replaced.Started.Format(time.RFC3339)))
		s.hub.closeSession(replaced.ID, ClosedNote{At: s.o.Now(), Reason: "force", ByIP: ip, ByAccount: account})
	}
	s.o.Log.Log(EventSignIn, account, ip, ua, "")
	s.setCookie(w, started.ID)
	writeJSON(w, http.StatusOK, map[string]any{"account": started.Account, "csrf": started.CSRF})
}

// refuseUnchecked answers a sign-in faillockGate stopped as an incorrect
// password, unchecked, and counts it as one everywhere an incorrect password
// counts (the address's and the account name's counts, the web interface's
// own count), so that what follows looks the same as for any other name:
// the same warning with it and the same lock.
func (s *Server) refuseUnchecked(w http.ResponseWriter, account, acct, ip, ua string) {
	start := time.Now()
	paused := func(wait time.Duration) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": pauseMessage(wait), "wait": int(wait.Seconds()) + 1})
	}
	if wait := s.lock.Begin(ip); wait > 0 {
		paused(wait)
		return
	}
	if wait := s.acct.Begin(acct); wait > 0 {
		s.lock.Cancel(ip)
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": nameLockedMessage(wait), "wait": int(wait.Seconds()) + 1})
		return
	}
	p := pauses{account: s.acct.End(acct, false), ip: s.lock.End(ip, false)}
	s.noteFailure(account, ip, ErrBadPassword)
	s.logPauses(account, ip, ua, p)
	note := s.failureNote(account, acct, false, p)
	s.holdRefusal(start)
	writeJSON(w, http.StatusUnauthorized, refusedBody(note))
}

// refusedBody is the answer to an incorrect password, with note (what one
// more will do, or that the name is now locked) when there is one.
func refusedBody(note string) map[string]string {
	body := map[string]string{"error": signInRefused}
	if note != "" {
		body["warning"] = note
	}
	return body
}

// checkRefusal is why a password is not checked now.
type checkRefusal struct {
	status  int
	message string
	wait    int
	detail  string
}

// Outcomes of a check (checkTicket.end).
const (
	checkPassed = iota
	checkFailed
	checkCancelled
)

// acctKey is the name an account's lockout counts for: the name as typed,
// domain and all, in lower case. Guesses at root or administrator on one
// domain do not pause another domain's account of that name.
func acctKey(account string) string {
	return "account:" + accountName(account)
}

// checkTicket is a password check beginCheck let start: end gives its
// slots back, once (later calls do nothing), so a deferred end(cancelled)
// frees them whatever happens to the check.
type checkTicket struct {
	s    *Server
	ip   string
	acct string // "": no name's count is used
	// al is the lockout acct counts in: s.acct, or s.kb for a known
	// browser (acct its knownKey).
	al *lockout
	// known: a sign-in from a browser that has signed in to the account
	// before; an incorrect password counts to its own count only, not to
	// the address nor the name (so an administrator who mistypes at their
	// own desk does not get their address blocked).
	known bool
	ended bool
}

// beginCheck lets a password check start, or says why not: the address
// holds a check slot already (maxChecksPerIP), every slot is taken
// (maxParallelChecks: each check can take tens of megabytes and seconds),
// or the address is paused, or the account name (acct, an acctKey; "" for
// none) is locked after incorrect passwords and hold (a browser that has
// signed in to the account before is not held, though its check counts).
func (s *Server) beginCheck(ip, acct string, hold bool) (*checkTicket, *checkRefusal) {
	return s.beginCheckOn(ip, acct, s.acct, hold)
}

// beginKnownCheck is beginCheck for a browser that has signed in to the
// account before: its own count (key, a knownKey) holds it, with its own
// waits, and the name's lock does not.
func (s *Server) beginKnownCheck(ip, key string) (*checkTicket, *checkRefusal) {
	t, no := s.beginCheckOn(ip, key, s.kb, true)
	if t != nil {
		t.known = true
	}
	return t, no
}

func (s *Server) beginCheckOn(ip, acct string, al *lockout, hold bool) (*checkTicket, *checkRefusal) {
	key := lockKey(ip)
	s.ipMu.Lock()
	if s.ipChecks[key] >= maxChecksPerIP {
		s.ipMu.Unlock()
		return nil, &checkRefusal{status: http.StatusServiceUnavailable, message: "Another sign-in from this computer is being checked. Please try again in a moment.", wait: 2,
			detail: "refused: another sign-in from this address is being checked"}
	}
	s.ipChecks[key]++
	s.ipMu.Unlock()
	select {
	case s.checks <- struct{}{}:
	default:
		s.releaseIP(key)
		return nil, &checkRefusal{status: http.StatusServiceUnavailable, message: "Other sign-ins are being checked. Please try again in a moment.", wait: 2,
			detail: "refused: other sign-ins are being checked"}
	}
	paused := func(wait time.Duration, detail string) (*checkTicket, *checkRefusal) {
		<-s.checks
		s.releaseIP(key)
		return nil, &checkRefusal{status: http.StatusTooManyRequests, message: pauseMessage(wait), wait: int(wait.Seconds()) + 1, detail: detail}
	}
	if wait := s.lock.Begin(ip); wait > 0 {
		return paused(wait, "refused while this address is paused after incorrect passwords")
	}
	if acct != "" {
		if wait := al.BeginHeld(acct, hold); wait > 0 {
			s.lock.Cancel(ip)
			if al == s.kb {
				t, no := paused(wait, "refused while this known browser waits after incorrect passwords for the account")
				if al.Held(acct) > 0 {
					no.message = knownWaitMessage(wait)
				}
				return t, no
			}
			t, no := paused(wait, "refused while the account name is locked on the web after incorrect passwords")
			if hold && al.Held(acct) > 0 {
				no.message = nameLockedMessage(wait)
			}
			return t, no
		}
	}
	return &checkTicket{s: s, ip: ip, acct: acct, al: al}, nil
}

func (s *Server) releaseIP(key string) {
	s.ipMu.Lock()
	if s.ipChecks[key] <= 1 {
		delete(s.ipChecks, key)
	} else {
		s.ipChecks[key]--
	}
	s.ipMu.Unlock()
}

// pauses are the pauses a failed check started, for the address and for
// the account (0: none).
type pauses struct{ ip, account time.Duration }

// end ends the check with its outcome, giving its slots back first; only
// the first call counts.
func (t *checkTicket) end(outcome int) pauses {
	if t.ended {
		return pauses{}
	}
	t.ended = true
	s := t.s
	<-s.checks
	s.releaseIP(lockKey(t.ip))
	var p pauses
	switch outcome {
	case checkCancelled:
		s.lock.Cancel(t.ip)
		if t.acct != "" {
			t.al.Cancel(t.acct)
		}
	case checkPassed:
		s.lock.End(t.ip, true)
		if t.acct != "" {
			t.al.End(t.acct, true)
		}
	default:
		if t.known {
			s.lock.EndUncounted(t.ip)
		} else {
			p.ip = s.lock.End(t.ip, false)
		}
		if t.acct != "" {
			p.account = t.al.End(t.acct, false)
		}
	}
	return p
}

// logPauses acts on and logs what a failed check started: an address at
// the limit of incorrect passwords is blocked (autoBlock); its pause stays
// as well, as it holds requests already past the block's check, until the block is lifted by
// hand (BlockList.OnLifted). One that is never blocked is held by the
// pause alone. An account name at the limit is locked on the web.
func (s *Server) logPauses(account, ip, ua string, p pauses) {
	s.logPausesBlock(account, ip, ua, p, true)
}

// logPausesBlock is logPauses, blocking the address only when block.
func (s *Server) logPausesBlock(account, ip, ua string, p pauses, block bool) {
	if p.ip > 0 {
		s.o.Log.Log(EventLockout, account, ip, ua, fmt.Sprintf("paused for %s after repeated incorrect passwords", p.ip))
		if block {
			s.autoBlock(ip, account, ua, fmt.Sprintf("%d or more incorrect passwords in a row from this address", lockoutThreshold))
		}
	}
	if p.account > 0 {
		s.o.Log.Log(EventLockout, account, ip, ua, fmt.Sprintf("account name locked on the web for %s after %d or more incorrect passwords (from any address; browsers that have signed in to it before are not held)", p.account, lockoutThreshold))
	}
}

// holdRefusal waits until RefusalFloor has passed since start.
func (s *Server) holdRefusal(start time.Time) {
	if d := s.o.RefusalFloor - time.Since(start); d > 0 {
		time.Sleep(d)
	}
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !postChecks(w, r) {
		return
	}
	cur := s.sessionWithCSRF(w, r)
	if cur == nil {
		return
	}
	if ended := s.sess.End(cur.ID, "signout"); ended != nil {
		s.o.Log.Log(EventSignOut, ended.Account, clientIP(r), r.UserAgent(), "")
		s.hub.closeSession(ended.ID, ClosedNote{At: s.o.Now(), Reason: "signout"})
	}
	s.setCookie(w, "")
	writeJSON(w, http.StatusOK, map[string]any{"result": nil})
}

func (s *Server) handleActivity(w http.ResponseWriter, r *http.Request) {
	if !postChecks(w, r) {
		return
	}
	cur := s.sessionWithCSRF(w, r)
	if cur == nil {
		return
	}
	s.sess.Touch(cur.ID)
	writeJSON(w, http.StatusOK, map[string]any{"result": nil})
}

func (s *Server) handleCall(w http.ResponseWriter, r *http.Request) {
	if !postChecks(w, r) {
		return
	}
	// The session first, then its CSRF token: a page without a session is
	// told to sign in rather than that its token is wrong.
	cur := s.sessionWithCSRF(w, r)
	if cur == nil {
		return
	}
	method := r.PathValue("method")
	if !s.o.Calls.Allowed(method) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": method + ": " + ErrNotAllowed.Error()})
		return
	}
	var args []json.RawMessage
	if !readJSON(w, r, maxCallBody, &args) {
		return
	}
	ip, ua := clientIP(r), r.UserAgent()
	caller := &Caller{Account: cur.Account, SID: cur.SID, Admin: cur.Admin, System: s.o.Auth.Mode() == "system", IP: ip, UserAgent: ua, log: s.o.Log,
		confirm: func() (string, error) {
			return s.confirmPassword(r.Header.Get(headerConfirm), cur.Account, ip, ua, method)
		}}
	res, err := s.o.Calls.CallAs(caller, method, args)
	if err != nil {
		var ce *ConfirmError
		if errors.As(err, &ce) {
			ans := map[string]any{"error": ce.Message, "confirm": true}
			if ce.Why != "" {
				ans["why"] = ce.Why
			}
			writeJSON(w, http.StatusOK, ans)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": res})
}

// confirmPassword checks the password typed again for one call (sent
// base64 in the X-Salvanza-Confirm header), as a sign-in is checked: the
// same size limit, the same 2 checks at a time, and the same lockout. It
// must be the signed in account's own password. It returns the password,
// for the call's access log lines to leave out (Caller.Log).
func (s *Server) confirmPassword(sent, account, ip, ua, method string) (string, error) {
	return s.confirmPasswordWith(s.o.Auth, sent, account, ip, ip, ua, method)
}

// confirmPasswordWith is confirmPassword checked by auth (RecheckPassword
// gives the settings' own; the page's is Options.Auth), with the checks at a
// time and the pauses after incorrect passwords counted under from (the
// page: the address ip; the app: the account, so one account's incorrect
// passwords never pause another's).
func (s *Server) confirmPasswordWith(auth Authenticator, sent, account, ip, from, ua, method string) (string, error) {
	if sent == "" {
		return "", &ConfirmError{Message: confirmNeeded}
	}
	pw, err := base64.StdEncoding.DecodeString(sent)
	if err != nil || len(pw) == 0 {
		return "", &ConfirmError{Message: "The password could not be read: type it again."}
	}
	if len(pw) > MaxPasswordBytes {
		s.o.Log.Log(EventConfirmFailed, account, ip, ua, method+": password longer than the limit, not checked")
		return "", &ConfirmError{Message: fmt.Sprintf("Passwords longer than %d bytes are not accepted here.", MaxPasswordBytes)}
	}
	// A blocked address's session carries on, but checks no password
	// while the block lasts (its pause may end sooner).
	if a, perr := netip.ParseAddr(ip); perr == nil && s.o.Blocks != nil {
		if b, blocked := s.o.Blocks.Blocked(a.Unmap().WithZone("")); blocked {
			s.o.Log.Log(EventConfirmFailed, account, ip, ua, method+": not checked: this address is blocked after repeated incorrect passwords")
			return "", &ConfirmError{Message: pauseMessage(b.Until.Sub(s.o.Now()))}
		}
	}
	// pam_faillock: a password typed again is never the attempt that
	// locks the account; there is no warning step here, so it waits.
	g, release := s.faillockGate(account, ip, true, false)
	defer release()
	if g != nil {
		msg := g.message
		if g.warn {
			msg = "One more incorrect password would make this computer lock this account (pam_faillock), so the password is not checked now. " + pauseMessage(g.wait)
		}
		s.o.Log.Log(EventConfirmFailed, account, ip, ua, method+": "+g.detail)
		return "", &ConfirmError{Message: msg}
	}
	// The session's own account: its lock on the web (guesses at it from
	// elsewhere) never holds a password typed again here, but these count
	// to it as any incorrect password does; the address's count and pause
	// hold them too.
	tk, no := s.beginCheck(from, acctKey(account), false)
	if no != nil {
		s.o.Log.Log(EventConfirmFailed, account, ip, ua, method+": "+no.detail)
		return "", &ConfirmError{Message: no.message}
	}
	defer tk.end(checkCancelled)
	start := time.Now()
	got, err := checkFrom(auth, account, string(pw), ip)
	if err == nil && !strings.EqualFold(got, account) {
		err = refuse(ErrBadPassword, "another account's password")
	}
	if err != nil {
		var un *UnavailableError
		if errors.As(err, &un) {
			tk.end(checkCancelled)
			s.o.Log.Log(EventConfirmFailed, account, ip, ua, method+": unavailable: "+un.Error())
			return "", &ConfirmError{Message: un.PageReason(), Unavailable: true}
		}
		detail := "incorrect password"
		var rf *Refusal
		switch {
		case errors.As(err, &rf):
			detail = rf.Detail
		case errors.Is(err, ErrNotAdmin):
			detail = "password accepted, but no longer an administrator"
		}
		s.o.Log.Log(EventConfirmFailed, account, ip, ua, method+": "+detail)
		s.noteFailure(account, from, err)
		// Not blocked for these: the session goes on from that address
		// anyway, and the pause holds the next ones; the person is told
		// before the pause.
		p := tk.end(checkFailed)
		s.logPausesBlock(account, ip, ua, p, false)
		s.holdRefusal(start)
		msg := "The password is incorrect, or this account is no longer permitted to make this change."
		switch {
		case p.ip > 0:
			msg += " Too many incorrect passwords: passwords are not checked from this computer for " + minutesText(addressPause) + "."
		case s.lock.Count(from) >= lockoutThreshold-1:
			msg += " If the next password is also incorrect, passwords will not be checked from this computer for " + minutesText(addressPause) + "."
		case p.account > 0:
			msg += " Sign-in to this web page is now locked for this account for " + minutesText(accountLock) + ", except from browsers that have signed in to it before."
		case s.acct.Count(acctKey(account)) >= lockoutThreshold-1:
			msg += " If the next password is also incorrect, sign-in to this web page will be locked for this account for " + minutesText(accountLock) + "."
		}
		return "", &ConfirmError{Message: msg}
	}
	tk.end(checkPassed)
	s.noteSuccess(account, from)
	s.o.Log.Log(EventConfirm, account, ip, ua, method)
	return string(pw), nil
}

// eventsPing is how often an open event stream is pinged, and its session
// and address checked again.
var eventsPing = 20 * time.Second

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	cur := s.session(w, r)
	if cur == nil {
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, ": connected\n\n")
	fl.Flush()
	c := s.hub.add(cur.ID)
	defer s.hub.remove(c)
	// The session may have ended between the check above and add, when its
	// web:closed went to the streams then listed: look again, so this stream
	// does not stay open on an ended session (the page then asks
	// /web/session, which has the note).
	if now, _, _ := s.sess.Lookup(cur.ID); now == nil {
		return
	}
	ping := time.NewTicker(eventsPing)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.stop:
			return
		case msg, open := <-c.ch:
			if !open {
				return
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", msg); err != nil {
				return
			}
			fl.Flush()
		case <-ping.C:
			if now, _, _ := s.sess.Lookup(cur.ID); now == nil {
				s.checkIdle()
				return
			}
			// The allow list can narrow while the stream is open (a card
			// changed): a stream from an address no longer allowed ends.
			if !s.stillAllowed(r) {
				return
			}
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			fl.Flush()
		}
	}
}

func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	b, err := staticFiles.ReadFile("static/login.html")
	if err != nil {
		http.Error(w, "missing page", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	types := map[string]string{"login.js": "text/javascript", "shim.js": "text/javascript", "web.css": "text/css"}
	ct, ok := types[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	b, err := staticFiles.ReadFile("static/" + name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", ct+"; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

// handlePage serves the app's page with the shim, to a signed in browser;
// others go to the sign-in page.
func (s *Server) handlePage(w http.ResponseWriter, r *http.Request) {
	cur, _, idled := s.lookup(r)
	if idled != nil {
		s.idled(idled)
	}
	if cur == nil {
		http.Redirect(w, r, "/web/login", http.StatusSeeOther)
		return
	}
	cfg, _ := json.Marshal(map[string]any{
		"csrf": cur.CSRF, "account": cur.Account, "admin": cur.Admin, "ip": cur.IP, "since": cur.Started,
		"methods": s.o.Calls.Names(), "idleMinutes": int(s.o.Idle / time.Minute),
	})
	inject := `<meta name="salvanza-web" content="` + base64.StdEncoding.EncodeToString(cfg) + `">` +
		`<link rel="stylesheet" href="/web/static/web.css"><script src="/web/static/shim.js"></script>`
	page := bytes.Replace(s.index, []byte("<head>"), []byte("<head>"+inject), 1)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(page)
}

// handleAsset serves the frontend's files to a signed in browser.
func (s *Server) handleAsset(w http.ResponseWriter, r *http.Request) {
	if cur, _, _ := s.lookup(r); cur == nil {
		http.Error(w, "sign in first", http.StatusUnauthorized)
		return
	}
	s.assets.ServeHTTP(w, r)
}

// loopbackHost reports whether the Host header names this computer's
// loopback (localhost, 127.0.0.1, [::1]).
func loopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// unlistedHostMessage is the page for a host name the web interface does not
// serve: it says how an administrator adds the name. The name is shown only
// when it is a plain host name; the page is plain text either way. The names
// already listed are not shown, as the page is seen before signing in.
func unlistedHostMessage(hostport string) string {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	// An address is refused only when the page is for this computer alone
	// (on the network every address is served): -hosts would not help.
	if net.ParseIP(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")) != nil {
		return "This web interface is served to this computer only.\n\n" +
			"To reach it from other computers, on the computer, as administrator or root, run\n\n" +
			"    salvanza-cli webui on -network\n"
	}
	name, first := "<name>", "This web interface is not served under this name.\n\n"
	if plainHostName(host) {
		name = strings.ToLower(host)
		first = "This web interface is not served under the name " + name + ".\n\n"
	}
	return first +
		"Use the computer's own name or address, or add this name: on the computer, as administrator or root, run\n\n" +
		"    salvanza-cli webui on -hosts " + name + "\n\n" +
		"-hosts replaces the names set before, so list them all, separated by commas.\n" +
		"salvanza-cli webui status shows the names set now.\n"
}

// plainHostName reports whether s is a DNS name: letters, digits, hyphens
// and dots, at most 253 characters.
func plainHostName(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '.':
		default:
			return false
		}
	}
	return true
}

// hostChecker returns the check of a request's Host header. Local only, it
// must be a loopback name (localhost, 127.0.0.1, [::1]); on the network also
// any IP address, the computer's own names, and extra. A name the computer
// does not know is refused, so a site whose name a browser has been made to
// resolve to this computer (DNS rebinding) is not served.
//
// The extra names (a reverse proxy's, which on the same computer reaches a
// local only page through 127.0.0.1) are served in either mode: the
// administrator listed them.
func hostChecker(network bool, extra []string) func(string) bool {
	names := map[string]bool{}
	for _, n := range HostNames() {
		if n = strings.ToLower(strings.TrimSpace(n)); n != "" {
			names[n] = true
		}
	}
	extras := map[string]bool{}
	for _, n := range extra {
		if n = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(n), ".")); n != "" {
			extras[n] = true
		}
	}
	return func(hostport string) bool {
		host := hostport
		if h, port, err := net.SplitHostPort(hostport); err == nil {
			if strings.Trim(port, "0123456789") != "" {
				return false
			}
			host = h
		}
		host = strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"))
		if host == "localhost" {
			return true
		}
		if ip := net.ParseIP(host); ip != nil {
			return ip.IsLoopback() || network
		}
		host = strings.TrimSuffix(host, ".")
		return extras[host] || (network && names[host])
	}
}

// hub sends events to the browsers following them.
type hub struct {
	mu      sync.Mutex
	clients map[*client]struct{}
}

type client struct {
	session string
	ch      chan []byte
}

func newHub() *hub { return &hub{clients: map[*client]struct{}{}} }

func (h *hub) add(session string) *client {
	c := &client{session: session, ch: make(chan []byte, 512)}
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
	return c
}

func (h *hub) remove(c *client) {
	h.mu.Lock()
	if _, ok := h.clients[c]; ok {
		delete(h.clients, c)
		close(c.ch)
	}
	h.mu.Unlock()
}

func (h *hub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

// broadcast sends msg to every browser; one that does not keep up loses it
// (progress events come again).
func (h *hub) broadcast(msg []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		select {
		case c.ch <- msg:
		default:
		}
	}
}

// closeSession tells the browsers of session that it ended, then stops
// their streams.
func (h *hub) closeSession(session string, note ClosedNote) {
	b, _ := json.Marshal(map[string]any{"name": "web:closed", "data": []any{note}})
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		if c.session != session {
			continue
		}
		// web:closed must arrive: when the browser is behind, older events
		// make room for it.
		for sent := false; !sent; {
			select {
			case c.ch <- b:
				sent = true
			default:
				select {
				case <-c.ch:
				default:
				}
			}
		}
		delete(h.clients, c)
		close(c.ch)
	}
}
