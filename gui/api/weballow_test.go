package api

import (
	"encoding/json"
	"net"
	"net/netip"
	"strings"
	"testing"
	"testing/fstest"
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
	{Name: "docker0", Range: mustPrefix("172.17.0.0/16"), Kind: CardContainer},
}

func TestCardOn(t *testing.T) {
	// The default: the real cards, not the container network.
	want := []bool{true, true, false}
	for i, c := range testCards {
		if got := (WebAllow{}).CardOn(c); got != want[i] {
			t.Errorf("default, card %d: %v", i, got)
		}
	}
	a := WebAllow{CardsOff: []string{"eth0x", "fd00:1::/64"}, CardsOn: []string{"DOCKER0"}}
	want = []bool{true, false, true}
	for i, c := range testCards {
		if got := a.CardOn(c); got != want[i] {
			t.Errorf("card %d: %v", i, got)
		}
	}
	// Left out wins over taken in.
	if (WebAllow{CardsOff: []string{"docker0"}, CardsOn: []string{"172.17.0.0/16"}}).CardOn(testCards[2]) {
		t.Error("docker0 on while left out")
	}
	a.SameNetworkOff = true
	for i, c := range testCards {
		if a.CardOn(c) {
			t.Errorf("card %d on with same network off", i)
		}
	}
}

func TestEffectiveAllow(t *testing.T) {
	if a := EffectiveAllow(WebSettings{Enabled: true}); a.SameNetwork() || len(a.Ranges) != 0 || a.Any {
		t.Errorf("not on the network: %+v", a)
	}
	if a := EffectiveAllow(WebSettings{Enabled: true, Network: true}); !a.SameNetwork() {
		t.Errorf("network on, nothing chosen: %+v", a)
	}
	if a := EffectiveAllow(WebSettings{Network: true, Allow: LocalOnly}); a.SameNetwork() {
		t.Errorf("this computer only: %+v", a)
	}
}

func TestCardKind(t *testing.T) {
	marks := map[string]string{"mynet": CardContainer, "vmbr1": CardVM}
	cases := []struct{ name, r, want string }{
		{"eth0", "192.168.0.0/24", ""},
		{"enp3s0", "192.168.0.0/24", ""},
		{"wlan0", "192.168.0.0/24", ""},
		{"vmbr0", "192.168.0.0/24", ""},
		{"vmbr1", "10.10.0.0/24", ""}, // a LAN bridge, whatever the marks
		{"br0", "192.168.0.0/24", ""},
		{"bond0", "192.168.0.0/24", ""},
		{"Ethernet", "192.168.0.0/24", ""},
		{"vEthernet (External)", "192.168.0.0/24", ""},
		{"wg0", "10.8.0.0/24", CardVPN},
		{"tun0", "10.8.0.0/24", CardVPN},
		{"tap0", "10.8.0.0/24", CardVPN},
		{"ztabcdef12", "10.147.17.0/24", CardVPN},
		{"ppp0", "81.2.3.4/32", CardVPN},
		{"OpenVPN Data Channel Offload", "10.8.0.0/24", CardVPN},
		{"Ethernet 2", "192.168.0.0/24", ""},
		{"docker0", "172.17.0.0/16", CardContainer},
		{"br-8ead7d563db6", "172.18.0.0/16", CardContainer},
		{"docker_gwbridge", "172.19.0.0/16", CardContainer},
		{"podman1", "10.89.0.0/24", CardContainer},
		{"cni-podman0", "10.88.0.0/16", CardContainer},
		{"veth1234", "169.254.1.0/24", CardContainer},
		{"lxcbr0", "10.0.3.0/24", CardContainer},
		{"lxdbr0", "10.1.1.0/24", CardContainer},
		{"cali123", "10.2.0.0/24", CardContainer},
		{"vEthernet (nat)", "172.20.0.0/16", CardContainer},
		{"virbr0", "192.168.122.0/24", CardVM},
		{"vnet3", "192.168.122.0/24", CardVM},
		{"vboxnet0", "192.168.56.0/24", CardVM},
		{"VirtualBox Host-Only Network", "192.168.56.0/24", CardVM},
		{"VMware Network Adapter VMnet8", "192.168.80.0/24", CardVM},
		{"vEthernet (WSL (Hyper-V firewall))", "172.25.0.0/20", CardVM},
		{"vEthernet (Default Switch)", "172.30.0.0/20", CardVM},
		{"bridge100", "192.168.64.0/24", CardVM},
		{"tailscale0", "100.101.1.2/32", CardTailscale},
		{"Tailscale", "100.101.1.2/32", CardTailscale},
		{"utun4", "100.101.1.2/32", CardTailscale},
		{"utun4", "10.8.0.0/24", CardVPN},
		{"mynet", "172.21.0.0/16", CardContainer}, // from a mark
	}
	for _, c := range cases {
		if got := CardKind(c.name, mustPrefix(c.r), marks); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if l := (NetworkCard{Name: "docker0", Kind: CardContainer}).Label(); l != "docker0 (container network)" {
		t.Errorf("label %q", l)
	}
	if l := (NetworkCard{Name: "eth0"}).Label(); l != "eth0" {
		t.Errorf("label %q", l)
	}
	for desc, want := range map[string]string{"TAP-Windows Adapter V9": CardVPN, "WireGuard Tunnel": CardVPN, "Wintun Userspace Tunnel": CardVPN,
		"Tailscale Tunnel": CardTailscale, "Intel(R) Ethernet Connection I219-V": "", "": ""} {
		if got := cardKindFromDescription(desc); got != want {
			t.Errorf("description %q: %q, want %q", desc, got, want)
		}
	}
}

// Public, very wide and internal card ranges are listed but off unless
// taken in; a real card's global IPv6 /64 is its own network.
func TestCardDefaultOff(t *testing.T) {
	cases := []struct {
		card       NetworkCard
		off        string
		public     bool
		onDefault  bool
		onTakenIn  bool
		takenInVia string
	}{
		{NetworkCard{Name: "eth0", Range: mustPrefix("192.168.0.0/24")}, "", false, true, true, ""},
		{NetworkCard{Name: "eth0", Range: mustPrefix("81.2.3.0/24")}, "public", true, false, true, "81.2.3.0/24"},
		{NetworkCard{Name: "eth0", Range: mustPrefix("2001:db8:1:2::/64")}, "", false, true, true, ""},
		{NetworkCard{Name: "eth0", Range: mustPrefix("2001:db8:1:2::/80")}, "", false, true, true, ""},
		{NetworkCard{Name: "eth0", Range: mustPrefix("2001:db8::/48")}, "public", true, false, true, "eth0"},
		{NetworkCard{Name: "eth0", Range: mustPrefix("10.0.0.0/7")}, "wide", true, false, true, "eth0"},
		{NetworkCard{Name: "eth0", Range: mustPrefix("fd00::/24")}, "wide", false, false, true, "fd00::/24"},
		{NetworkCard{Name: "wg0", Range: mustPrefix("10.8.0.0/24"), Kind: CardVPN}, "internal", false, false, true, "wg0"},
		{NetworkCard{Name: "wg0", Range: mustPrefix("2001:db8:5::/64"), Kind: CardVPN}, "internal", true, false, true, "wg0"},
	}
	for _, c := range cases {
		if got := c.card.DefaultOff(); got != c.off {
			t.Errorf("%s %s: off %q, want %q", c.card.Name, c.card.Range, got, c.off)
		}
		if got := c.card.CardPublic(); got != c.public {
			t.Errorf("%s %s: public %v", c.card.Name, c.card.Range, got)
		}
		if got := (WebAllow{}).CardOn(c.card); got != c.onDefault {
			t.Errorf("%s %s: on by default %v", c.card.Name, c.card.Range, got)
		}
		in := WebAllow{}
		if c.takenInVia != "" {
			in.CardsOn = []string{c.takenInVia}
		}
		if got := in.CardOn(c.card); got != c.onTakenIn {
			t.Errorf("%s %s: on when taken in %v", c.card.Name, c.card.Range, got)
		}
	}
	v := DescribeAllow(WebAllow{}, []NetworkCard{{Name: "eth0", Range: mustPrefix("81.2.3.0/24")}, {Name: "eth1", Range: mustPrefix("10.0.0.0/7")}})
	if len(v.Lines) != 2 || v.Cards[0].On || !v.Cards[0].Public || v.Cards[0].DefaultOff != "public" || !strings.Contains(v.Cards[0].Note, "public range") ||
		!v.Cards[1].Wide || !strings.Contains(v.Cards[1].Note, "very wide") {
		t.Errorf("view %+v", v)
	}
	w := AllowWidening(LocalOnly, WebAllow{CardsOn: []string{"eth1"}}, []NetworkCard{{Name: "eth1", Range: mustPrefix("10.0.0.0/7")}})
	if len(w) != 1 || !strings.HasPrefix(w[0], "Not recommended") || !strings.Contains(w[0], "very wide") {
		t.Errorf("wide widening %v", w)
	}
}

// A mask of no bits, or not a run of ones, gives no range.
func TestCardPrefix(t *testing.T) {
	v4 := netip.MustParseAddr("192.168.0.7")
	v6 := netip.MustParseAddr("2001:db8::7")
	cases := []struct {
		ip   netip.Addr
		mask net.IPMask
		want string
	}{
		{v4, net.CIDRMask(24, 32), "192.168.0.0/24"},
		{v4, net.CIDRMask(120, 128), "192.168.0.0/24"},
		{v4, net.CIDRMask(0, 32), ""},
		{v4, net.CIDRMask(96, 128), ""},
		{v4, net.CIDRMask(64, 128), ""},
		{v4, net.IPMask{255, 0, 255, 0}, ""},
		{v6, net.CIDRMask(64, 128), "2001:db8::/64"},
		{v6, net.CIDRMask(0, 128), ""},
		{v6, net.CIDRMask(24, 32), ""},
	}
	for _, c := range cases {
		p, ok := cardPrefix(c.ip, c.mask)
		got := ""
		if ok {
			got = p.String()
		}
		if got != c.want {
			t.Errorf("%s %v: %q, want %q", c.ip, c.mask, got, c.want)
		}
	}
}

// Spaces belong to a card's name: only commas, semicolons and new lines
// part entries.
func TestParseAllowList(t *testing.T) {
	got := ParseAllowList(" Ethernet 2, vEthernet (WSL);192.168.0.0/24\nwg0\r\n , ")
	want := []string{"Ethernet 2", "vEthernet (WSL)", "192.168.0.0/24", "wg0"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("%q", got)
	}
	a := WebAllow{CardsOff: ParseAllowList("Ethernet 2")}
	if a.CardOn(NetworkCard{Name: "Ethernet 2", Range: mustPrefix("192.168.5.0/24")}) || !a.CardOn(NetworkCard{Name: "Ethernet", Range: mustPrefix("192.168.6.0/24")}) {
		t.Error("card names with spaces")
	}
}

func TestCardMarks(t *testing.T) {
	root := fstest.MapFS{
		"etc/containers/networks/podman.json": {Data: []byte(`{"name":"podman","network_interface":"podman0"}`)},
		"etc/containers/networks/web.json":    {Data: []byte(`{"name":"web","network_interface":"mybr7"}`)},
		"etc/cni/net.d/87-podman.conflist":    {Data: []byte(`{"plugins":[{"type":"bridge","bridge":"cnibr9"}]}`)},
		"etc/libvirt/qemu/networks/default.xml": {Data: []byte(`<network><name>default</name><forward mode='nat'/>` +
			`<bridge name='lvnat0' stp='on'/></network>`)},
		"etc/libvirt/qemu/networks/host.xml": {Data: []byte(`<network><forward mode="bridge"/><bridge name="br0"/></network>`)},
		// A Docker network with its own bridge name, its ports all veth.
		"sys/class/net/appnet/brif/veth1a":   {},
		"sys/class/net/appnet/brif/veth2b":   {},
		"sys/class/net/vmbr0/brif/eno1":      {},
		"sys/class/net/vmbr0/brif/veth100i0": {},
		"sys/class/net/eno1/address":         {},
	}
	m := cardMarks(root)
	want := map[string]string{"podman0": CardContainer, "mybr7": CardContainer, "cnibr9": CardContainer, "lvnat0": CardVM, "appnet": CardContainer}
	if len(m) != len(want) {
		t.Errorf("marks %v", m)
	}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%s: %q, want %q (all %v)", k, m[k], v, m)
		}
	}
	if CardKind("appnet", mustPrefix("172.22.0.0/16"), m) != CardContainer || CardKind("vmbr0", mustPrefix("192.168.0.0/24"), m) != "" {
		t.Error("kinds from marks")
	}
}

func TestValidateNormalize(t *testing.T) {
	a := WebAllow{Ranges: []string{"192.168.0.7/24", "192.168.0.0/24", "::ffff:10.0.0.1"}, CardsOff: []string{"eth0", "ETH0", "192.168.0.9/24"},
		CardsOn: []string{" docker0", "Docker0", "172.17.3.4/16"}}
	n, err := a.Normalized()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(n.Ranges, ",") != "192.168.0.0/24,10.0.0.1" || strings.Join(n.CardsOff, ",") != "eth0,192.168.0.0/24" ||
		strings.Join(n.CardsOn, ",") != "docker0,172.17.0.0/16" {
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
	b, _ = json.Marshal(WebSettings{Allow: WebAllow{CardsOn: []string{"docker0"}, Ranges: []string{"10.0.0.0/8"}}})
	if !strings.Contains(string(b), `"allow":{"cards_on":["docker0"],"ranges":["10.0.0.0/8"]}`) {
		t.Errorf("allow: %s", b)
	}
	b, _ = json.Marshal(WebSettings{Allow: LocalOnly})
	if !strings.Contains(string(b), `"allow":{"same_network_off":true}`) {
		t.Errorf("this computer only: %s", b)
	}
}

func TestDescribeAllow(t *testing.T) {
	v := DescribeAllow(LocalOnly, testCards)
	if len(v.Lines) != 1 || v.Lines[0] != "This computer (always)" || len(v.Cards) != 3 || v.Cards[0].On {
		t.Errorf("this computer only: %+v", v)
	}
	v = DescribeAllow(WebAllow{CardsOn: []string{"docker0"}}, testCards)
	if len(v.Lines) != 4 || v.Lines[3] != "Same network, docker0 (container network): 172.17.0.0/16: 172.17.0.0 to 172.17.255.255 (65,536 addresses)" ||
		v.Cards[2].Label != "docker0 (container network)" || v.Cards[2].Kind != CardContainer {
		t.Errorf("docker0 taken in: %+v", v)
	}
	// Only internal cards: same network has nothing yet.
	v = DescribeAllow(WebAllow{}, testCards[2:])
	if len(v.Lines) != 2 || v.Lines[1] != "Same network: no network card has an address now" || v.Cards[0].On {
		t.Errorf("only docker0: %+v", v)
	}
	v = DescribeAllow(WebAllow{Ranges: []string{"8.8.8.0/24", "100.64.0.0/10"}}, testCards)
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
	v = DescribeAllow(WebAllow{Any: true, SameNetworkOff: true}, nil)
	if len(v.Lines) != 2 || v.Lines[1] != DescribeAny {
		t.Errorf("any: %v", v.Lines)
	}
}

func TestAllowWidening(t *testing.T) {
	none := LocalOnly
	same := WebAllow{}
	if w := AllowWidening(none, none, testCards); len(w) != 0 {
		t.Errorf("no change warned: %v", w)
	}
	w := AllowWidening(none, same, testCards)
	if len(w) != 2 || !strings.HasPrefix(w[0], "Computers in 192.168.0.0/16") {
		t.Errorf("same network on: %v", w)
	}
	w = AllowWidening(same, WebAllow{CardsOn: []string{"docker0"}}, testCards)
	if len(w) != 1 || !strings.Contains(w[0], "(same network, docker0 (container network))") {
		t.Errorf("docker0 taken in: %v", w)
	}
	// Narrowing: nothing.
	if w := AllowWidening(same, WebAllow{CardsOff: []string{"eth0"}}, testCards); len(w) != 0 {
		t.Errorf("narrowing warned: %v", w)
	}
	if w := AllowWidening(same, none, testCards); len(w) != 0 {
		t.Errorf("turning off warned: %v", w)
	}
	// A range inside a card already on: nothing new.
	if w := AllowWidening(same, WebAllow{Ranges: []string{"192.168.4.0/24"}}, testCards); len(w) != 0 {
		t.Errorf("covered range warned: %v", w)
	}
	// A public range: the strong warning.
	w = AllowWidening(none, WebAllow{SameNetworkOff: true, Ranges: []string{"81.2.0.0/16"}}, testCards)
	if len(w) != 1 || !strings.HasPrefix(w[0], "Not recommended") || !strings.Contains(w[0], "WireGuard or Tailscale") {
		t.Errorf("public: %v", w)
	}
	w = AllowWidening(none, WebAllow{SameNetworkOff: true, Ranges: TailscaleRanges}, testCards)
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
		m := newAllowMatcher(a, false, true, net.read, now)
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
	check("this computer", LocalOnly, local, []string{"192.168.0.11", "192.168.200.1", "fd00:1::11", "8.8.8.8", "::ffff:8.8.8.8", "100.100.1.1", "172.17.5.5"})
	check("same network", WebAllow{}, append(local, "192.168.0.11", "192.168.200.1", "::ffff:192.168.7.7", "fd00:1::abcd"),
		[]string{"192.169.0.1", "fd00:2::1", "8.8.8.8", "fe80::2", "172.17.5.5"})
	check("same network, docker0 taken in", WebAllow{CardsOn: []string{"docker0"}}, []string{"192.168.3.3", "172.17.5.5"}, nil)
	check("same network, eth0 off", WebAllow{CardsOff: []string{"eth0"}}, nil, []string{"192.168.3.3", "172.17.5.5"})
	check("listed only", WebAllow{SameNetworkOff: true, Ranges: append([]string{"192.168.0.50"}, TailscaleRanges...)},
		append(local, "192.168.0.50", "::ffff:192.168.0.50", "100.100.1.1", "fd7a:115c:a1e0::5"), []string{"192.168.0.51", "100.128.0.1", "fd7a:115c:a1e1::5"})
	check("any", WebAllow{Any: true}, []string{"8.8.8.8", "2001:db8::1", "192.168.0.11"}, nil)
}

// The card ranges follow the cards: a card that changes its range is read
// again, at once when an address is refused (at most every CardsRetry) and
// otherwise every CardsEvery.
func TestAllowMatcherFollowsCards(t *testing.T) {
	net := &fakeNet{cards: []NetworkCard{{Name: "eth0", Range: mustPrefix("192.168.0.0/24")}}}
	clock := time.Unix(1000, 0)
	m := newAllowMatcher(WebAllow{}, false, true, net.read, func() time.Time { return clock })
	var logged []string
	m.SetLog(func(s string) { logged = append(logged, s) })
	if !m.Allowed(addr("192.168.0.20")) || m.Allowed(addr("10.9.0.20")) {
		t.Fatal("first read")
	}
	if len(logged) != 0 {
		t.Errorf("first read logged: %v", logged)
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
	if len(logged) != 1 || !strings.Contains(logged[0], "the same network is now eth0 10.9.0.0/16") {
		t.Errorf("change logged: %v", logged)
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
	if len(logged) != 1 {
		t.Errorf("unchanged cards logged: %v", logged)
	}
}

// In an application container on the network: loopback only when listed,
// the bridge gateway only when listed (or every address), the container's
// own address as any other; on loopback only (not on the network) loopback
// is trusted as always.
func TestAllowMatcherContainer(t *testing.T) {
	net := &fakeNet{cards: []NetworkCard{{Name: "eth0", Range: mustPrefix("172.17.0.0/16")}}, own: []netip.Addr{addr("172.17.0.2"), addr("127.0.0.1"), addr("::1")}}
	now := func() time.Time { return time.Unix(1000, 0) }
	m := newAllowMatcher(WebAllow{}, true, true, net.read, now)
	for _, s := range []string{"127.0.0.1", "::1", "::ffff:127.0.0.1", "172.17.0.1"} {
		if m.Allowed(addr(s)) {
			t.Errorf("%s allowed in a container on the network", s)
		}
	}
	for _, s := range []string{"172.17.0.2", "172.17.0.9"} {
		if !m.Allowed(addr(s)) {
			t.Errorf("%s (same network) refused", s)
		}
	}
	// Own addresses outside the same network are not trusted there.
	if newAllowMatcher(LocalOnly, true, true, net.read, now).Allowed(addr("172.17.0.2")) {
		t.Error("own address trusted in a container on the network")
	}
	listed := newAllowMatcher(WebAllow{Ranges: []string{"127.0.0.1", "172.17.0.1"}}, true, true, net.read, now)
	if !listed.Allowed(addr("127.0.0.1")) || !listed.Allowed(addr("172.17.0.1")) || listed.Allowed(addr("::1")) {
		t.Error("listed loopback and gateway")
	}
	if any := newAllowMatcher(WebAllow{Any: true}, true, true, net.read, now); !any.Allowed(addr("172.17.0.1")) || !any.Allowed(addr("::1")) {
		t.Error("every address")
	}
	// Loopback only: loopback is all there is, and trusted.
	if !newAllowMatcher(LocalOnly, true, false, net.read, now).Allowed(addr("127.0.0.1")) {
		t.Error("loopback refused when listening on loopback")
	}
	// Not a container: loopback and own addresses always.
	plain := newAllowMatcher(LocalOnly, false, true, net.read, now)
	if !plain.Allowed(addr("127.0.0.1")) || !plain.Allowed(addr("172.17.0.2")) || plain.Allowed(addr("172.17.0.1")) {
		t.Error("outside a container")
	}
	if g := m.Gateways(); len(g) != 1 || g[0] != addr("172.17.0.1") {
		t.Errorf("gateways %v", g)
	}
	if n := ContainerAllowNote(m.Gateways()); !strings.Contains(n, "172.17.0.1") || !strings.Contains(n, "loopback") {
		t.Errorf("note %q", n)
	}
	if len(plain.Gateways()) != 0 {
		t.Error("gateways outside a container")
	}
}

func TestBridgeGateway(t *testing.T) {
	net := &fakeNet{cards: []NetworkCard{{Name: "eth0", Range: mustPrefix("172.17.0.0/16")}}, own: []netip.Addr{addr("172.17.0.2")}}
	now := func() time.Time { return time.Unix(1000, 0) }
	m := newAllowMatcher(LocalOnly, true, true, net.read, now)
	if !m.BridgeGateway(addr("172.17.0.1")) || !m.BridgeGateway(addr("::ffff:172.17.0.1")) {
		t.Error("gateway not seen")
	}
	if m.BridgeGateway(addr("172.17.0.2")) || m.BridgeGateway(addr("172.17.0.3")) || m.BridgeGateway(addr("192.168.0.1")) {
		t.Error("not the gateway")
	}
	if newAllowMatcher(WebAllow{}, false, true, net.read, now).BridgeGateway(addr("172.17.0.1")) {
		t.Error("outside a container")
	}
	// A host network container sees the LAN: its router is not a gateway
	// of a container network.
	lan := &fakeNet{cards: []NetworkCard{{Name: "eth0", Range: mustPrefix("192.168.0.0/24")}}, own: []netip.Addr{addr("192.168.0.102")}}
	if newAllowMatcher(WebAllow{}, true, true, lan.read, now).BridgeGateway(addr("192.168.0.1")) {
		t.Error("the LAN's router")
	}
}
