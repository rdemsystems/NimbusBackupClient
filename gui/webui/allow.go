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

// allowed checks the request's address; a refused one has its answer.
func (s *Server) allowed(w http.ResponseWriter, r *http.Request) bool {
	if s.o.Allow == nil {
		return true
	}
	ip, ok := requestAddr(r)
	if ok && s.o.Allow(ip) {
		if s.o.Gateway != nil && s.o.Gateway(ip) {
			s.watchGateway(ip, r.UserAgent())
		}
		return true
	}
	if line, dropped := s.refused.allowLine(ip, s.o.Now()); line {
		detail := "not on the allow list: " + r.Method + " " + r.URL.Path
		if ok && s.o.Gateway != nil && s.o.Gateway(ip) {
			detail = "the container network's gateway, which hides the browser's address (use host networking, or list it): " + r.Method + " " + r.URL.Path
		}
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
	_, _ = w.Write([]byte(RefusedPage))
	return false
}

// stillAllowed checks an open request's address again (an event stream's,
// as the allow list can narrow while it is open). The refusal goes to the
// access log as any other.
func (s *Server) stillAllowed(r *http.Request) bool {
	if s.o.Allow == nil {
		return true
	}
	ip, ok := requestAddr(r)
	if ok && s.o.Allow(ip) {
		return true
	}
	if line, dropped := s.refused.allowLine(ip, s.o.Now()); line {
		detail := "no longer on the allow list: event stream closed"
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
