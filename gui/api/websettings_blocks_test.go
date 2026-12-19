package api

import (
	"net/netip"
	"reflect"
	"strings"
	"testing"
)

func TestWebSettingsDenyAndBlocks(t *testing.T) {
	ok := WebSettings{Deny: []string{"203.0.113.0/24", "2001:db8::1"}, NeverBlock: []string{"192.168.0.10"}, BlockMinutes: 60}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []WebSettings{
		{Deny: []string{"not an address"}},
		{NeverBlock: []string{"10.0.0.0/33"}},
		{Deny: []string{"fe80::1%eth0"}},
		{BlockMinutes: -1},
		{BlockMinutes: MaxBlockMinutes + 1},
		{Deny: make([]string, MaxAllowEntries+1)},
	} {
		if err := bad.Validate(); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	got := NormalAddrList([]string{" 192.168.0.7/24", "192.168.0.0/24", "::ffff:10.0.0.1", "10.0.0.1/32", "", "odd"})
	want := []string{"192.168.0.0/24", "10.0.0.1", "odd"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("NormalAddrList = %q, want %q", got, want)
	}
	m := NewAddrMatcher([]string{"192.168.5.0/24", "2001:db8:1::/48", "bogus"})
	for ip, want := range map[string]bool{"192.168.5.9": true, "::ffff:192.168.5.9": true, "192.168.6.1": false, "2001:db8:1:ffff::1": true, "2001:db8:2::1": false} {
		if got := m.Contains(netip.MustParseAddr(ip)); got != want {
			t.Errorf("Contains(%s) = %v", ip, got)
		}
	}
	if err := (WebSettings{BlockMinutes: -5}).Validate(); err == nil || !strings.Contains(err.Error(), "blocked address time") {
		t.Errorf("message: %v", err)
	}
}
