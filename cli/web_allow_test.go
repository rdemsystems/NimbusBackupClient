package main

import (
	"bytes"
	"net/netip"
	"strings"
	"testing"

	"github.com/salvanza/salvanza_client/gui/api"
)

func TestWebAllowChange(t *testing.T) {
	cards := []api.NetworkCard{{Name: "eth1", Range: mustPrefix(t, "192.168.0.0/24")},
		{Name: "eth1", Range: mustPrefix(t, "203.0.113.0/24")}, {Name: "docker0", Range: mustPrefix(t, "172.17.0.0/16"), Kind: api.CardContainer}}
	var notes []string
	apply := func(a api.WebAllow, args ...string) (api.WebAllow, error) {
		t.Helper()
		change, err := webAllowChange(args, cards)
		if err != nil {
			return a, err
		}
		next, n, err := change(a)
		if err != nil {
			return a, err
		}
		notes = n
		return next.Normalized()
	}
	a, err := apply(api.WebAllow{}, "add", "192.168.10.7/24", "tailscale,192.168.0.50")
	if err != nil || strings.Join(a.Ranges, " ") != "192.168.10.0/24 100.64.0.0/10 fd7a:115c:a1e0::/48 192.168.0.50" {
		t.Fatalf("add: %+v %v", a, err)
	}
	if a, err = apply(a, "remove", "tailscale"); err != nil || strings.Join(a.Ranges, " ") != "192.168.10.0/24 192.168.0.50" {
		t.Fatalf("remove: %+v %v", a, err)
	}
	if _, err = apply(a, "remove", "10.0.0.1"); err == nil {
		t.Error("removing what is not listed")
	}
	if a, err = apply(a, "same-network", "off"); err != nil || a.SameNetwork() {
		t.Fatalf("same-network off: %+v %v", a, err)
	}
	if a, err = apply(a, "same-network", "on"); err != nil || !a.SameNetwork() {
		t.Fatalf("same-network: %+v %v", a, err)
	}
	if a, err = apply(a, "card", "eth1", "off"); err != nil || strings.Join(a.CardsOff, " ") != "eth1" {
		t.Fatalf("card off: %+v %v", a, err)
	}
	if a, err = apply(a, "card", "192.168.0.9/24", "off"); err != nil || strings.Join(a.CardsOff, " ") != "eth1 192.168.0.0/24" {
		t.Fatalf("card range off: %+v %v", a, err)
	}
	// On for a real card stops leaving it out; its public range stays out
	// (named in a note) and the name is not put in CardsOn, which would take
	// that range in.
	if a, err = apply(a, "card", "ETH1", "on"); err != nil || strings.Join(a.CardsOff, " ") != "192.168.0.0/24" || len(a.CardsOn) != 0 ||
		len(notes) != 1 || !strings.Contains(notes[0], "203.0.113.0/24 on eth1 stays out (public)") {
		t.Fatalf("card on: %+v %v %q", a, err, notes)
	}
	if a.CardOn(cards[1]) {
		t.Error("public range taken in by the name")
	}
	if a, err = apply(a, "card", "203.0.113.0/24", "on"); err != nil || !a.CardOn(cards[1]) || len(notes) != 0 {
		t.Fatalf("public range on: %+v %v %q", a, err, notes)
	}
	if a, err = apply(a, "card", "203.0.113.0/24", "off"); err != nil || a.CardOn(cards[1]) {
		t.Fatalf("public range off: %+v %v", a, err)
	}
	a.CardsOff = []string{"192.168.0.0/24"}
	// Same network off: on says it changes nothing yet.
	off := a
	off.SameNetworkOff = true
	if _, err = apply(off, "card", "eth1", "on"); err != nil || len(notes) != 2 || !strings.Contains(notes[1], "same network is off") {
		t.Errorf("same network off: %v %q", err, notes)
	}
	// An internal card is taken in, and left out again.
	if a, err = apply(a, "card", "docker0", "on"); err != nil || !a.CardOn(api.NetworkCard{Name: "docker0", Kind: api.CardContainer}) {
		t.Fatalf("docker0 on: %+v %v", a, err)
	}
	if a, err = apply(a, "card", "docker0", "off"); err != nil || a.CardOn(api.NetworkCard{Name: "docker0", Kind: api.CardContainer}) ||
		strings.Contains(strings.Join(a.CardsOn, " "), "docker0") {
		t.Fatalf("docker0 off: %+v %v", a, err)
	}
	if a, err = apply(a, "any", "on"); err != nil || !a.Any {
		t.Fatalf("any: %+v %v", a, err)
	}
	if a, err = apply(a, "local"); err != nil || a.Any || a.SameNetwork() || len(a.Ranges) != 0 || len(a.CardsOff) != 0 {
		t.Fatalf("local: %+v %v", a, err)
	}
	for _, bad := range [][]string{{"add"}, {"add", "300.1.1.1"}, {"any"}, {"any", "maybe"}, {"same-network", "on", "x"}, {"card", "eth0"}, {"nope"}, {"local", "x"}} {
		if _, err := webAllowChange(bad, cards); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

// Status shows each range as first to last address and how many.
func TestPrintAllow(t *testing.T) {
	cards := []api.NetworkCard{{Name: "eth0", Range: mustPrefix(t, "192.168.0.0/16")}, {Name: "eth1", Range: mustPrefix(t, "10.5.0.0/16")},
		{Name: "docker0", Range: mustPrefix(t, "172.17.0.0/16"), Kind: api.CardContainer},
		{Name: "eth0", Range: mustPrefix(t, "203.0.113.0/24")}, {Name: "wg0", Range: mustPrefix(t, "10.9.0.0/24"), Kind: api.CardVPN}}
	var b bytes.Buffer
	printAllow(&b, api.DescribeAllow(api.WebAllow{CardsOff: []string{"eth1"}, Ranges: []string{"192.168.200.50"}}, cards), true)
	want := "Allowed from:\n  This computer (always)\n" +
		"  Same network, eth0: 192.168.0.0/16: 192.168.0.0 to 192.168.255.255 (65,536 addresses)\n" +
		"  192.168.200.50 (1 address)\n" +
		"  (left out: eth1, 10.5.0.0/16: 10.5.0.0 to 10.5.255.255 (65,536 addresses))\n" +
		"  (not included, internal: docker0 (container network), 172.17.0.0/16: 172.17.0.0 to 172.17.255.255 (65,536 addresses); salvanza-cli webui allow card docker0 on)\n" +
		"  (not included, public range, not recommended: eth0, 203.0.113.0/24: 203.0.113.0 to 203.0.113.255 (256 addresses); salvanza-cli webui allow card 203.0.113.0/24 on)\n" +
		"  (not included, internal: wg0 (tunnel or VPN), 10.9.0.0/24: 10.9.0.0 to 10.9.0.255 (256 addresses); salvanza-cli webui allow card wg0 on)\n"
	if b.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", b.String(), want)
	}
	b.Reset()
	printAllow(&b, api.DescribeAllow(api.WebAllow{Any: true, SameNetworkOff: true}, nil), false)
	if !strings.Contains(b.String(), "Every address (not recommended)") || !strings.Contains(b.String(), "used when it is on the network") {
		t.Errorf("any: %s", b.String())
	}
}

// A card name with spaces is quoted in the printed command so it can be
// pasted as it stands.
func TestQuoteCardName(t *testing.T) {
	for in, want := range map[string]string{
		"docker0":                       "docker0",
		"VMware Network Adapter VMnet1": `"VMware Network Adapter VMnet1"`,
		`odd "name"`:                    `"odd \"name\""`,
	} {
		if got := quoteCardName(in); got != want {
			t.Errorf("quoteCardName(%q) = %s, want %s", in, got, want)
		}
	}
	cards := []api.NetworkCard{{Name: "VMware Network Adapter VMnet1", Range: mustPrefix(t, "192.168.56.0/24"), Kind: api.CardVM}}
	var b bytes.Buffer
	printAllow(&b, api.DescribeAllow(api.WebAllow{}, cards), true)
	if !strings.Contains(b.String(), `salvanza-cli webui allow card "VMware Network Adapter VMnet1" on)`) {
		t.Errorf("hint not quoted: %s", b.String())
	}
}

// On Windows, status says whether the firewall rule is there, and warns.
func TestPrintWebStatusFirewall(t *testing.T) {
	st := &api.WebStatus{Effective: api.WebSettings{Enabled: true, Network: true}, Running: true,
		Firewall: &api.WebFirewall{Name: "Salvanza web interface", Rule: true, Note: "it lets TCP port 18766 in", Warning: "a group policy ignores it"}}
	var b bytes.Buffer
	printWebStatus(&b, st)
	if !strings.Contains(b.String(), "Firewall:      rule present (it lets TCP port 18766 in)\n") || !strings.Contains(b.String(), "Warning:       a group policy ignores it\n") {
		t.Errorf("status:\n%s", b.String())
	}
	st.Firewall = nil
	b.Reset()
	printWebStatus(&b, st)
	if strings.Contains(b.String(), "Firewall:") {
		t.Errorf("no firewall:\n%s", b.String())
	}
}

func mustPrefix(t *testing.T, s string) netip.Prefix {
	t.Helper()
	p, err := api.ParseAllowEntry(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
