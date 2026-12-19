package webui

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"
)

// The allow list's side of the server: an address not allowed is refused
// before anything else (Options.Allow), with a plain page and a line in
// the access log, not more than refusedPerAddress for one address and
// refusedPerMinute in all.

const (
	refusedEvery     = 10 * time.Minute
	refusedPerMinute = 20
	refusedRemember  = 1024
	// natBrowsers is how many different browsers from the gateway make it
	// likely that they are different computers.
	natBrowsers = 3
	// RefusedPage is the plain answer to an address not allowed.
	RefusedPage = "403 Forbidden\n\nThis computer's address is not on the list of addresses allowed to reach this web interface.\n"
	// DeniedPage is the plain answer to an address on the deny list.
	DeniedPage = "403 Forbidden\n\nThis computer's address may not reach this web interface.\n"
	// BlockedPage is the plain answer to an address blocked after repeated
	// incorrect passwords (BlockList).
	BlockedPage = "403 Forbidden\n\nThis computer's address is blocked from signing in to this web interface for a while, after repeated incorrect passwords. The block ends by itself; an administrator of the computer can also lift it (salvanza-cli webui unblock).\n"
	// NATWarning is said once when many browsers seem to come from a
	// container network's gateway.
	NATWarning = "many different browsers all seem to come from %s, the gateway of the container's network: it hides their addresses (NAT), so the allow list cannot tell them apart. Run the container with host networking (network_mode: host), which keeps the real addresses"
)

// refusals rate limits the refused lines of the access log.
type refusals struct {
	mu       sync.Mutex
	last     map[netip.Addr]time.Time
	window   time.Time
	inWindow int
	dropped  int
}

// allowLine says whether a refusal of ip at now gets a line, and how many
// were left out before it.
func (r *refusals) allowLine(ip netip.Addr, now time.Time) (bool, int) {
	// One IPv6 computer can use a whole /64: it counts as one address.
	if ip.Is6() && !ip.Is4In6() {
		if p, err := ip.Prefix(64); err == nil {
			ip = p.Addr()
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.last == nil || len(r.last) >= refusedRemember {
		r.last = map[netip.Addr]time.Time{}
	}
	if t, ok := r.last[ip]; ok && now.Sub(t) < refusedEvery {
		r.dropped++
		return false, 0
	}
	if now.Sub(r.window) >= time.Minute {
		r.window, r.inWindow = now, 0
	}
	if r.inWindow >= refusedPerMinute {
		r.dropped++
		return false, 0
	}
	r.inWindow++
	r.last[ip] = now
	dropped := r.dropped
	r.dropped = 0
	return true, dropped
}

// natWatch counts the browsers from a container network's gateway.
type natWatch struct {
	mu       sync.Mutex
	browsers map[string]bool
	warning  string
}

// requestAddr is the address a request came from.
func requestAddr(r *http.Request) (netip.Addr, bool) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	return a.Unmap().WithZone(""), true
}

// allowed checks the request's address: the deny list, then the allow
// list, then the automatic blocks (which let a session already signed in
// from the address carry on). A refused one has its answer.
func (s *Server) allowed(w http.ResponseWriter, r *http.Request) bool {
	ip, ok := requestAddr(r)
	if ok && s.o.Deny != nil && s.o.Deny(ip) {
		s.refuse(w, r, ip, "on the deny list: "+r.Method+" "+r.URL.Path, DeniedPage)
		return false
	}
	if s.o.Allow != nil && (!ok || !s.o.Allow(ip)) {
		detail := "not on the allow list: " + r.Method + " " + r.URL.Path
		if ok && s.o.Gateway != nil && s.o.Gateway(ip) {
			detail = "the container network's gateway, which hides the browser's address (use host networking, or list it): " + r.Method + " " + r.URL.Path
		}
		s.refuse(w, r, ip, detail, RefusedPage)
		return false
	}
	if ok && s.o.Allow != nil && s.o.Gateway != nil && s.o.Gateway(ip) {
		s.watchGateway(ip, r.UserAgent())
	}
	if ok && s.o.Blocks != nil {
		// A signed in browser carries on, but signs in to nothing more.
		if b, blocked := s.o.Blocks.Blocked(ip); blocked && (r.URL.Path == "/web/login" || !s.signedIn(r)) {
			s.refuse(w, r, ip, "blocked after repeated incorrect passwords until "+b.Until.Format(time.RFC3339)+": "+r.Method+" "+r.URL.Path, BlockedPage)
			return false
		}
	}
	return true
}

// signedIn reports whether the request belongs to a live session (of the
// browser that signed in from this address).
func (s *Server) signedIn(r *http.Request) bool {
	cur, _, idled := s.lookup(r)
	if idled != nil {
		s.idled(idled)
	}
	return cur != nil
}

// refuse answers a refused address with page (403, plain text), and writes
// detail to the access log within the limits of refusals.
func (s *Server) refuse(w http.ResponseWriter, r *http.Request, ip netip.Addr, detail, page string) {
	if line, dropped := s.refused.allowLine(ip, s.o.Now()); line {
		if dropped > 0 {
			detail += fmt.Sprintf(" (%d more refused requests not logged)", dropped)
		}
		s.o.Log.Log(EventRefused, "", clientIP(r), r.UserAgent(), detail)
	}
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	h.Set("Connection", "close")
	w.WriteHeader(http.StatusForbidden)
	_, _ = w.Write([]byte(page))
}

// stillAllowed checks an open request's address again (an event stream's,
// as the allow and deny lists can change while it is open). The refusal
// goes to the access log as any other.
func (s *Server) stillAllowed(r *http.Request) bool {
	ip, ok := requestAddr(r)
	denied := ok && s.o.Deny != nil && s.o.Deny(ip)
	if !denied && (s.o.Allow == nil || (ok && s.o.Allow(ip))) {
		return true
	}
	if line, dropped := s.refused.allowLine(ip, s.o.Now()); line {
		detail := "no longer on the allow list: event stream closed"
		if denied {
			detail = "now on the deny list: event stream closed"
		}
		if dropped > 0 {
			detail += fmt.Sprintf(" (%d more refused requests not logged)", dropped)
		}
		s.o.Log.Log(EventRefused, "", clientIP(r), r.UserAgent(), detail)
	}
	return false
}

// watchGateway notes the browsers that come from the gateway, and warns
// once when there are many.
func (s *Server) watchGateway(ip netip.Addr, agent string) {
	n := &s.nat
	n.mu.Lock()
	if n.warning != "" {
		n.mu.Unlock()
		return
	}
	if n.browsers == nil {
		n.browsers = map[string]bool{}
	}
	if len(n.browsers) < 64 {
		n.browsers[agent] = true
	}
	if len(n.browsers) < natBrowsers {
		n.mu.Unlock()
		return
	}
	n.warning = fmt.Sprintf(NATWarning, ip)
	warning := n.warning
	n.mu.Unlock()
	s.o.Log.Log(EventNATWarning, "", ip.String(), "", warning)
	s.debug("Web interface: " + warning)
}

// NATWarning is the warning that a container's network hides the
// browsers' addresses, "" when there is none.
func (s *Server) NATWarning() string {
	s.nat.mu.Lock()
	defer s.nat.mu.Unlock()
	return s.nat.warning
}
