package main

import (
	"bytes"
	"net/netip"
	"strings"
	"testing"

	"github.com/salvanza/salvanza_client/gui/api"
)

func TestWebAllowChange(t *testing.T) {
	apply := func(a api.WebAllow, args ...string) (api.WebAllow, error) {
		t.Helper()
		change, err := webAllowChange(args)
		if err != nil {
			return a, err
		}
		next, err := change(a)
		if err != nil {
			return a, err
		}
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
	if a, err = apply(a, "same-network", "on"); err != nil || !a.SameNetwork {
		t.Fatalf("same-network: %+v %v", a, err)
	}
	if a, err = apply(a, "card", "docker0", "off"); err != nil || strings.Join(a.CardsOff, " ") != "docker0" {
		t.Fatalf("card off: %+v %v", a, err)
	}
	if a, err = apply(a, "card", "192.168.0.9/24", "off"); err != nil || strings.Join(a.CardsOff, " ") != "docker0 192.168.0.0/24" {
		t.Fatalf("card range off: %+v %v", a, err)
	}
	if a, err = apply(a, "card", "DOCKER0", "on"); err != nil || strings.Join(a.CardsOff, " ") != "192.168.0.0/24" {
		t.Fatalf("card on: %+v %v", a, err)
	}
	if a, err = apply(a, "any", "on"); err != nil || !a.Any {
		t.Fatalf("any: %+v %v", a, err)
	}
	if a, err = apply(a, "local"); err != nil || a.Any || a.SameNetwork || len(a.Ranges) != 0 || len(a.CardsOff) != 0 {
		t.Fatalf("local: %+v %v", a, err)
	}
	for _, bad := range [][]string{{"add"}, {"add", "300.1.1.1"}, {"any"}, {"any", "maybe"}, {"same-network", "on", "x"}, {"card", "eth0"}, {"nope"}, {"local", "x"}} {
		if _, err := webAllowChange(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

// Status shows each range as first to last address and how many.
func TestPrintAllow(t *testing.T) {
	cards := []api.NetworkCard{{Name: "eth0", Range: mustPrefix(t, "192.168.0.0/16")}, {Name: "docker0", Range: mustPrefix(t, "172.17.0.0/16")}}
	var b bytes.Buffer
	printAllow(&b, api.DescribeAllow(api.WebAllow{SameNetwork: true, CardsOff: []string{"docker0"}, Ranges: []string{"192.168.200.50"}}, cards), true)
	want := "Allowed from:\n  This computer (always)\n" +
		"  Same network, eth0: 192.168.0.0/16: 192.168.0.0 to 192.168.255.255 (65,536 addresses)\n" +
		"  192.168.200.50 (1 address)\n" +
		"  (left out: docker0, 172.17.0.0/16: 172.17.0.0 to 172.17.255.255 (65,536 addresses))\n"
	if b.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", b.String(), want)
	}
	b.Reset()
	printAllow(&b, api.DescribeAllow(api.WebAllow{Any: true}, nil), false)
	if !strings.Contains(b.String(), "Every address (not recommended)") || !strings.Contains(b.String(), "used when it is on the network") {
		t.Errorf("any: %s", b.String())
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
