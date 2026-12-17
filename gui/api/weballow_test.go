package api

import (
	"encoding/json"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestParseAllowEntry(t *testing.T) {
	cases := []struct{ in, want string }{
		{"192.168.0.0/24", "192.168.0.0/24"},
		{"192.168.0.77/24", "192.168.0.0/24"},
		{"192.168.0.50", "192.168.0.50"},
		{"192.168.0.50/32", "192.168.0.50"},
		{" 10.0.0.0/8 ", "10.0.0.0/8"},
		{"::ffff:192.168.0.50", "192.168.0.50"},
		{"::ffff:192.168.0.0/120", "192.168.0.0/24"},
		{"fd7a:115c:a1e0::/48", "fd7a:115c:a1e0::/48"},
		{"2001:db8::1/64", "2001:db8::/64"},
		{"2001:db8::1", "2001:db8::1"},
	}
	for _, c := range cases {
		p, err := ParseAllowEntry(c.in)
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if got := AllowEntryString(p); got != c.want {
			t.Errorf("%q: got %q, want %q", c.in, got, c.want)
		}
	}
	for _, bad := range []string{"", "x", "192.168.0.0/33", "fe80::1%eth0", "192.168.0", "::ffff:1.2.3.4/80", "host.example"} {
		if _, err := ParseAllowEntry(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestDescribeRange(t *testing.T) {
	cases := []struct{ in, want string }{
		{"192.168.0.0/16", "192.168.0.0/16: 192.168.0.0 to 192.168.255.255 (65,536 addresses)"},
		{"192.168.0.0/24", "192.168.0.0/24: 192.168.0.0 to 192.168.0.255 (256 addresses)"},
		{"10.0.0.0/8", "10.0.0.0/8: 10.0.0.0 to 10.255.255.255 (16,777,216 addresses)"},
		{"192.168.0.50", "192.168.0.50 (1 address)"},
		{"192.168.0.6/31", "192.168.0.6/31: 192.168.0.6 to 192.168.0.7 (2 addresses)"},
		{"0.0.0.0/0", "0.0.0.0/0: 0.0.0.0 to 255.255.255.255 (4,294,967,296 addresses)"},
		{"100.64.0.0/10", "100.64.0.0/10: 100.64.0.0 to 100.127.255.255 (4,194,304 addresses)"},
		{"2001:db8::/64", "2001:db8::/64: 2001:db8:: to 2001:db8::ffff:ffff:ffff:ffff (a /64: about 18 billion billion addresses)"},
		{"fd7a:115c:a1e0::/48", "fd7a:115c:a1e0::/48: fd7a:115c:a1e0:: to fd7a:115c:a1e0:ffff:ffff:ffff:ffff:ffff (a /48: about 1.2 million billion billion addresses)"},
		{"2001:db8::/120", "2001:db8::/120: 2001:db8:: to 2001:db8::ff (a /120: 256 addresses)"},
		{"2001:db8::/96", "2001:db8::/96: 2001:db8:: to 2001:db8::ffff:ffff (a /96: 4,294,967,296 addresses)"},
		{"2001:db8::/88", "2001:db8::/88: 2001:db8:: to 2001:db8::ff:ffff:ffff (a /88: about 1.1 thousand billion addresses)"},
		{"::/0", "::/0: :: to ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff (a /0: about 340 billion billion billion billion addresses)"},
		{"2001:db8::7", "2001:db8::7 (1 address)"},
	}
	for _, c := range cases {
		p, err := ParseAllowEntry(c.in)
		if err != nil {
			t.Fatalf("%q: %v", c.in, err)
		}
		if got := DescribeRange(p); got != c.want {
			t.Errorf("%q:\n got %s\nwant %s", c.in, got, c.want)
		}
	}
}

func TestIsPublicRange(t *testing.T) {
	cases := map[string]bool{
		"192.168.0.0/24": false, "192.168.0.0/16": false, "10.1.0.0/16": false, "172.16.0.0/12": false,
		"100.64.0.0/10": false, "fd7a:115c:a1e0::/48": false, "fd00::/64": false, "192.168.0.50": false,
		"172.0.0.0/8": true, "192.0.0.0/8": true, "0.0.0.0/0": true, "8.8.8.8": true, "2001:db8::/64": true,
		"::/0": true, "100.0.0.0/8": true,
	}
	for in, want := range cases {
		p, _ := ParseAllowEntry(in)
		if got := IsPublicRange(p); got != want {
			t.Errorf("%s: public %v, want %v", in, got, want)
		}
	}
}

func mustPrefix(s string) netip.Prefix { return netip.MustParsePrefix(s) }

var testCards = []NetworkCard{
	{Name: "eth0", Range: mustPrefix("192.168.0.0/16")},
	{Name: "eth0", Range: mustPrefix("fd00:1::/64")},
	{Name: "docker0", Range: mustPrefix("172.17.0.0/16")},
}

func TestCardOn(t *testing.T) {
	a := WebAllow{SameNetwork: true, CardsOff: []string{"DOCKER0", "fd00:1::/64"}}
	want := []bool{true, false, false}
	for i, c := range testCards {
		if got := a.CardOn(c); got != want[i] {
			t.Errorf("card %d: %v", i, got)
		}
	}
	a.SameNetwork = false
	for i, c := range testCards {
		if a.CardOn(c) {
			t.Errorf("card %d on with same network off", i)
		}
	}
}

func TestValidateNormalize(t *testing.T) {
	a := WebAllow{Ranges: []string{"192.168.0.7/24", "192.168.0.0/24", "::ffff:10.0.0.1"}, CardsOff: []string{"eth0", "ETH0", "192.168.0.9/24"}}
	n, err := a.Normalized()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(n.Ranges, ",") != "192.168.0.0/24,10.0.0.1" || strings.Join(n.CardsOff, ",") != "eth0,192.168.0.0/24" {
		t.Errorf("normalized %+v", n)
	}
	if err := (WebSettings{Allow: WebAllow{Ranges: []string{"nope"}}}).Validate(); err == nil {
		t.Error("a bad range passed")
	}
	many := WebAllow{}
	for i := 0; i <= MaxAllowEntries; i++ {
		many.Ranges = append(many.Ranges, "10.0.0.1")
	}
	if err := many.Validate(); err == nil {
		t.Error("too many passed")
	}
}

// The allow list is kept under webui as "allow", and left out when empty.
func TestWebAllowJSON(t *testing.T) {
	b, _ := json.Marshal(WebSettings{Enabled: true})
	if strings.Contains(string(b), "allow") {
		t.Errorf("empty allow written: %s", b)
	}
	b, _ = json.Marshal(WebSettings{Allow: WebAllow{SameNetwork: true, Ranges: []string{"10.0.0.0/8"}}})
	if !strings.Contains(string(b), `"allow":{"same_network":true,"ranges":["10.0.0.0/8"]}`) {
		t.Errorf("allow: %s", b)
	}
}

func TestDescribeAllow(t *testing.T) {
	v := DescribeAllow(WebAllow{}, testCards)
	if len(v.Lines) != 1 || v.Lines[0] != "This computer (always)" || len(v.Cards) != 3 || v.Cards[0].On {
		t.Errorf("default: %+v", v)
	}
	v = DescribeAllow(WebAllow{SameNetwork: true, CardsOff: []string{"docker0"}, Ranges: []string{"8.8.8.0/24", "100.64.0.0/10"}}, testCards)
	want := []string{
		"This computer (always)",
		"Same network, eth0: 192.168.0.0/16: 192.168.0.0 to 192.168.255.255 (65,536 addresses)",
		"Same network, eth0: fd00:1::/64: fd00:1:: to fd00:1::ffff:ffff:ffff:ffff (a /64: about 18 billion billion addresses)",
		"8.8.8.0/24: 8.8.8.0 to 8.8.8.255 (256 addresses) [public range: not recommended]",
		"100.64.0.0/10: 100.64.0.0 to 100.127.255.255 (4,194,304 addresses)",
	}
	if strings.Join(v.Lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("lines:\n%s", strings.Join(v.Lines, "\n"))
	}
	if v.Cards[2].On || !v.Cards[0].On || !v.Ranges[0].Public || v.Ranges[1].Public {
		t.Errorf("views: %+v", v)
	}
	v = DescribeAllow(WebAllow{Any: true}, nil)
	if len(v.Lines) != 2 || v.Lines[1] != DescribeAny {
		t.Errorf("any: %v", v.Lines)
	}
}

func TestAllowWidening(t *testing.T) {
	none := WebAllow{}
	same := WebAllow{SameNetwork: true}
	if w := AllowWidening(none, none, testCards); len(w) != 0 {
		t.Errorf("no change warned: %v", w)
	}
	w := AllowWidening(none, same, testCards)
	if len(w) != 3 || !strings.HasPrefix(w[0], "Computers in 192.168.0.0/16") {
		t.Errorf("same network on: %v", w)
	}
	// Narrowing: nothing.
	if w := AllowWidening(same, WebAllow{SameNetwork: true, CardsOff: []string{"docker0"}}, testCards); len(w) != 0 {
		t.Errorf("narrowing warned: %v", w)
	}
	if w := AllowWidening(same, none, testCards); len(w) != 0 {
		t.Errorf("turning off warned: %v", w)
	}
	// A range inside a card already on: nothing new.
	if w := AllowWidening(same, WebAllow{SameNetwork: true, Ranges: []string{"192.168.4.0/24"}}, testCards); len(w) != 0 {
		t.Errorf("covered range warned: %v", w)
	}
	// A public range: the strong warning.
	w = AllowWidening(none, WebAllow{Ranges: []string{"81.2.0.0/16"}}, testCards)
	if len(w) != 1 || !strings.HasPrefix(w[0], "Not recommended") || !strings.Contains(w[0], "WireGuard or Tailscale") {
		t.Errorf("public: %v", w)
	}
	w = AllowWidening(none, WebAllow{Ranges: TailscaleRanges}, testCards)
	if len(w) != 2 || strings.HasPrefix(w[0], "Not recommended") {
		t.Errorf("tailscale: %v", w)
	}
	w = AllowWidening(same, WebAllow{Any: true}, testCards)
	if len(w) != 1 || !strings.Contains(w[0], "every address") || !strings.Contains(w[0], "port forwarding or a DMZ") {
		t.Errorf("any: %v", w)
	}
	if w := AllowWidening(WebAllow{Any: true}, none, testCards); len(w) != 0 {
		t.Errorf("from any: %v", w)
	}
}

// fakeNet is a computer whose cards the test changes.
type fakeNet struct {
	cards []NetworkCard
	own   []netip.Addr
	reads int
}

func (f *fakeNet) read() ([]NetworkCard, []netip.Addr) {
	f.reads++
	return f.cards, f.own
}

func addr(s string) netip.Addr { return netip.MustParseAddr(s) }

func TestAllowMatcherLevels(t *testing.T) {
	net := &fakeNet{cards: testCards, own: []netip.Addr{addr("192.168.0.10"), addr("fd00:1::10"), addr("172.17.0.1"), addr("fe80::1")}}
	clock := time.Unix(1000, 0)
	now := func() time.Time { return clock }
	check := func(name string, a WebAllow, allowed, refused []string) {
		t.Helper()
		m := newAllowMatcher(a, false, net.read, now)
		for _, s := range allowed {
			if !m.Allowed(addr(s)) {
				t.Errorf("%s: %s refused", name, s)
			}
		}
		for _, s := range refused {
			if m.Allowed(addr(s)) {
				t.Errorf("%s: %s allowed", name, s)
			}
		}
	}
	local := []string{"127.0.0.1", "::1", "192.168.0.10", "::ffff:192.168.0.10", "fe80::1", "172.17.0.1", "fd00:1::10"}
	check("this computer", WebAllow{}, local, []string{"192.168.0.11", "192.168.200.1", "fd00:1::11", "8.8.8.8", "::ffff:8.8.8.8", "100.100.1.1"})
	check("same network", WebAllow{SameNetwork: true}, append(local, "192.168.0.11", "192.168.200.1", "::ffff:192.168.7.7", "fd00:1::abcd", "172.17.5.5"),
		[]string{"192.169.0.1", "fd00:2::1", "8.8.8.8", "fe80::2"})
	check("same network, docker0 off", WebAllow{SameNetwork: true, CardsOff: []string{"docker0"}}, []string{"192.168.3.3"}, []string{"172.17.5.5"})
	check("listed only", WebAllow{Ranges: append([]string{"192.168.0.50"}, TailscaleRanges...)},
		append(local, "192.168.0.50", "::ffff:192.168.0.50", "100.100.1.1", "fd7a:115c:a1e0::5"), []string{"192.168.0.51", "100.128.0.1", "fd7a:115c:a1e1::5"})
	check("any", WebAllow{Any: true}, []string{"8.8.8.8", "2001:db8::1", "192.168.0.11"}, nil)
}

// The card ranges follow the cards: a card that changes its range is read
// again, at once when an address is refused (at most every CardsRetry) and
// otherwise every CardsEvery.
func TestAllowMatcherFollowsCards(t *testing.T) {
	net := &fakeNet{cards: []NetworkCard{{Name: "eth0", Range: mustPrefix("192.168.0.0/24")}}}
	clock := time.Unix(1000, 0)
	m := newAllowMatcher(WebAllow{SameNetwork: true}, false, net.read, func() time.Time { return clock })
	if !m.Allowed(addr("192.168.0.20")) || m.Allowed(addr("10.9.0.20")) {
		t.Fatal("first read")
	}
	net.cards = []NetworkCard{{Name: "eth0", Range: mustPrefix("10.9.0.0/16")}}
	reads := net.reads
	if m.Allowed(addr("10.9.0.20")) {
		t.Error("read again before CardsRetry")
	}
	clock = clock.Add(CardsRetry)
	if !m.Allowed(addr("10.9.0.20")) {
		t.Error("the new range is not allowed after CardsRetry")
	}
	if net.reads != reads+1 {
		t.Errorf("reads %d, want %d", net.reads, reads+1)
	}
	// The old range goes at the next regular read.
	clock = clock.Add(CardsEvery)
	if m.Allowed(addr("192.168.0.20")) {
		t.Error("the old range is still allowed")
	}
	// Refused addresses do not read the cards more often than CardsRetry.
	reads = net.reads
	for i := 0; i < 50; i++ {
		m.Allowed(addr("8.8.8.8"))
	}
	if net.reads > reads+1 {
		t.Errorf("%d reads for 50 refusals", net.reads-reads)
	}
}

func TestBridgeGateway(t *testing.T) {
	net := &fakeNet{cards: []NetworkCard{{Name: "eth0", Range: mustPrefix("172.17.0.0/16")}}, own: []netip.Addr{addr("172.17.0.2")}}
	now := func() time.Time { return time.Unix(1000, 0) }
	m := newAllowMatcher(WebAllow{}, true, net.read, now)
	if !m.BridgeGateway(addr("172.17.0.1")) || !m.BridgeGateway(addr("::ffff:172.17.0.1")) {
		t.Error("gateway not seen")
	}
	if m.BridgeGateway(addr("172.17.0.2")) || m.BridgeGateway(addr("172.17.0.3")) || m.BridgeGateway(addr("192.168.0.1")) {
		t.Error("not the gateway")
	}
	if newAllowMatcher(WebAllow{}, false, net.read, now).BridgeGateway(addr("172.17.0.1")) {
		t.Error("outside a container")
	}
	// A host network container sees the LAN: its router is not a gateway
	// of a container network.
	lan := &fakeNet{cards: []NetworkCard{{Name: "eth0", Range: mustPrefix("192.168.0.0/24")}}, own: []netip.Addr{addr("192.168.0.102")}}
	if newAllowMatcher(WebAllow{}, true, lan.read, now).BridgeGateway(addr("192.168.0.1")) {
		t.Error("the LAN's router")
	}
}
