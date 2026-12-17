package webui

import (
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/salvanza/salvanza_client/gui/api"
)

// These go through the service's own check (api.AllowMatcher) with made-up
// network cards, as a request from each address would.

// cardSet is the network cards the matcher reads, changed by the test.
type cardSet struct {
	mu    sync.Mutex
	cards []api.NetworkCard
	own   []netip.Addr
}

func (c *cardSet) read() ([]api.NetworkCard, []netip.Addr) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]api.NetworkCard(nil), c.cards...), append([]netip.Addr(nil), c.own...)
}

func (c *cardSet) set(cards ...api.NetworkCard) {
	c.mu.Lock()
	c.cards = cards
	c.mu.Unlock()
}

func card(name, prefix, kind string) api.NetworkCard {
	return api.NetworkCard{Name: name, Range: netip.MustParsePrefix(prefix), Kind: kind}
}

// withMatcher puts the real check on the rig; the matcher has its own clock.
func withMatcher(r *rig, a api.WebAllow, container, network bool, cs *cardSet) *clock {
	clk := &clock{t: time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)}
	m := api.NewAllowMatcherFrom(a, container, network, cs.read, clk.now)
	r.s.o.Allow = m.Allowed
	r.s.o.Gateway = m.BridgeGateway
	return clk
}

// expect checks the answer to the sign-in page from each address.
func expect(t *testing.T, r *rig, code int, ips ...string) {
	t.Helper()
	for _, ip := range ips {
		if w := r.do(&browser{ip: ip}, http.MethodGet, "/web/login", "", nil); w.Code != code {
			t.Errorf("%s: %d, want %d", ip, w.Code, code)
		}
	}
}

// On a computer: loopback and its own addresses always; the same network
// is its real cards' private ranges and a real card's IPv6 /64; container,
// VM and VPN cards, public ranges and very wide ones only when taken in.
func TestAllowMatcherComputerOverHTTP(t *testing.T) {
	cs := &cardSet{own: []netip.Addr{netip.MustParseAddr("192.168.1.10"), netip.MustParseAddr("172.17.0.1")}}
	cs.set(card("eth0", "192.168.1.0/24", ""), card("eth0", "2001:db8:5:6::/64", ""), card("eth0", "2001:db8::/48", ""),
		card("eth0", "203.0.113.0/24", ""), card("wg0", "10.8.0.0/24", api.CardVPN), card("docker0", "172.17.0.0/16", api.CardContainer),
		card("eth9", "10.0.0.0/7", ""))
	r := newRig(t)
	withMatcher(r, api.WebAllow{}, false, true, cs)
	expect(t, r, http.StatusOK, "127.0.0.1", "[::1]", "192.168.1.50", "[2001:db8:5:6::9]", "172.17.0.1", "[::ffff:192.168.1.51]")
	expect(t, r, http.StatusForbidden, "[2001:db8:0:1::9]", "203.0.113.7", "10.8.0.5", "172.17.0.5", "10.200.0.1", "8.8.8.8")

	// Taken in by its range: the public range only.
	r = newRig(t)
	withMatcher(r, api.WebAllow{CardsOn: []string{"203.0.113.0/24", "wg0"}}, false, true, cs)
	expect(t, r, http.StatusOK, "203.0.113.7", "10.8.0.5")
	expect(t, r, http.StatusForbidden, "[2001:db8:0:1::9]", "172.17.0.5")

	// Same network off: this computer only (and what is listed).
	r = newRig(t)
	withMatcher(r, api.WebAllow{SameNetworkOff: true, Ranges: []string{"8.8.8.8"}}, false, true, cs)
	expect(t, r, http.StatusOK, "127.0.0.1", "192.168.1.10", "8.8.8.8")
	expect(t, r, http.StatusForbidden, "192.168.1.50")
}

// In an application container on the network: loopback only when listed
// (a port forwarder can make any client look local), the network's gateway
// (Docker's proxy hands clients over from it) only when a listed range or
// every address covers it; the rest of its network as the same network.
func TestAllowMatcherContainerOverHTTP(t *testing.T) {
	cs := &cardSet{own: []netip.Addr{netip.MustParseAddr("172.17.0.2")}}
	cs.set(card("eth0", "172.17.0.0/16", ""), card("eth1", "10.88.0.0/16", ""))
	r := newRig(t)
	withMatcher(r, api.WebAllow{}, true, true, cs)
	expect(t, r, http.StatusForbidden, "127.0.0.1", "[::1]", "172.17.0.1", "10.88.0.1")
	expect(t, r, http.StatusOK, "172.17.0.2", "172.17.0.9", "10.88.0.7")
	found := false
	for _, l := range r.lines {
		if strings.Contains(l, `ip="172.17.0.1"`) && strings.Contains(l, "the container network's gateway") {
			found = true
		}
	}
	if !found {
		t.Errorf("no gateway refusal line: %v", r.lines)
	}

	r = newRig(t)
	withMatcher(r, api.WebAllow{Ranges: []string{"172.17.0.1", "127.0.0.1"}}, true, true, cs)
	expect(t, r, http.StatusOK, "172.17.0.1", "127.0.0.1")
	expect(t, r, http.StatusForbidden, "10.88.0.1", "[::1]")

	r = newRig(t)
	withMatcher(r, api.WebAllow{Any: true}, true, true, cs)
	expect(t, r, http.StatusOK, "172.17.0.1", "127.0.0.1", "8.8.8.8")

	// Listening on loopback only, loopback is this computer.
	r = newRig(t)
	withMatcher(r, api.LocalOnly, true, false, cs)
	expect(t, r, http.StatusOK, "127.0.0.1", "[::1]")

	// Not a container (an LXC one has the computer's accounts and its own
	// network): the gateway is just an address on the same network.
	r = newRig(t)
	withMatcher(r, api.WebAllow{}, false, true, cs)
	expect(t, r, http.StatusOK, "127.0.0.1", "172.17.0.1")
}

// A card's name with a space in it (Windows) stays whole in a list.
func TestAllowMatcherCardNameWithSpace(t *testing.T) {
	cs := &cardSet{}
	cs.set(card("Ethernet 2", "192.168.1.0/24", ""), card("Ethernet", "192.168.7.0/24", ""))
	r := newRig(t)
	withMatcher(r, api.WebAllow{CardsOff: api.ParseAllowList("Ethernet 2, 192.168.9.0/24")}, false, true, cs)
	expect(t, r, http.StatusForbidden, "192.168.1.5")
	expect(t, r, http.StatusOK, "192.168.7.5")
}

// An open event stream ends when the allow list narrows under it (here a
// card's range changes), with a line in the access log.
func TestEventStreamClosedWhenNoLongerAllowed(t *testing.T) {
	saved := eventsPing
	eventsPing = 10 * time.Millisecond
	t.Cleanup(func() { eventsPing = saved })
	cs := &cardSet{}
	cs.set(card("eth0", "192.168.1.0/24", ""))
	r := newRig(t)
	clk := withMatcher(r, api.WebAllow{}, false, true, cs)
	r.s.hostOK = hostChecker(true, nil)
	b := &browser{ip: "192.168.1.50"}
	if w := r.login(b, "admin", "right", false); w.Code != http.StatusOK {
		t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	done := make(chan int)
	go func() { done <- r.do(b, http.MethodGet, "/web/events", "", nil).Code }()
	time.Sleep(50 * time.Millisecond)
	select {
	case <-done:
		t.Fatal("the stream ended while allowed")
	default:
	}
	cs.set(card("eth0", "192.168.2.0/24", ""))
	clk.add(api.CardsEvery)
	select {
	case code := <-done:
		if code != http.StatusOK {
			t.Errorf("stream answer %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the stream stayed open")
	}
	found := false
	r.mu.Lock()
	for _, l := range r.lines {
		if strings.Contains(l, "event="+EventRefused+" ") && strings.Contains(l, "event stream closed") {
			found = true
		}
	}
	r.mu.Unlock()
	if !found {
		t.Errorf("no line for the closed stream: %v", r.lines)
	}
}

// Refused lines are limited per IPv6 /64: one computer can use the whole
// /64, so its addresses count as one.
func TestAllowRefusedLinesPerIPv6Net(t *testing.T) {
	r := newRig(t)
	r.s.o.Allow = allowOnly()
	for _, ip := range []string{"[2001:db8:1:2::1]", "[2001:db8:1:2::2]", "[2001:db8:1:2:ffff::3]"} {
		r.do(&browser{ip: ip}, http.MethodGet, "/", "", nil)
	}
	if n := r.logged(EventRefused); n != 1 {
		t.Errorf("one /64: %d lines", n)
	}
	r.do(&browser{ip: "[2001:db8:1:3::1]"}, http.MethodGet, "/", "", nil)
	if n := r.logged(EventRefused); n != 2 {
		t.Errorf("another /64: %d lines", n)
	}
}
