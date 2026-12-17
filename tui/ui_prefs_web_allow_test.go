package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/salvanza/salvanza_client/gui/api"
)

// The Preferences page Web access shows each range, and asks before it
// allows more.
func TestPrefsWebAccess(t *testing.T) {
	h := newHarness(t, 130, 44)
	// On the network, this computer only.
	if _, err := h.a.be.SetWebInterface(api.WebSettings{Network: true, Allow: api.LocalOnly}); err != nil {
		t.Fatal(err)
	}
	h.sim.InjectKey(tcell.KeyF9, 0, tcell.ModNone)
	h.waitFor("Upload limit")
	for i := 0; i < 5; i++ {
		h.key(tcell.KeyPgDn, 0)
	}
	h.waitFor("Same network (each network card")
	h.waitFor("This computer (always)")
	h.waitFor("eth0 192.168.1.0/24: 192.168.1.0 to 192.168.1.255 (256 addresses) (off)")
	h.waitFor("docker0 (container network) 172.17.0.0/16")

	h.typ(' ') // same network
	h.key(tcell.KeyCtrlS, 0)
	h.waitFor("Computers in 192.168.1.0/24")
	if strings.Contains(h.screen(), "same network, docker0") {
		t.Errorf("the container network is in the question:\n%s", h.screen())
	}
	h.key(tcell.KeyEnter, 0) // Yes
	h.waitFor("web interface saved")
	h.waitFor("Same network, eth0: 192.168.1.0/24: 192.168.1.0 to 192.168.1.255 (256 addresses)")
	st, _ := h.a.be.WebInterface()
	if !st.Stored.Allow.SameNetwork() || len(st.Allow.Lines) != 2 {
		t.Fatalf("after save: %+v %v", st.Stored.Allow, st.Allow.Lines)
	}

	// Narrowing saves without a question.
	h.typ(' ')
	h.key(tcell.KeyCtrlS, 0)
	h.waitFor("eth0 192.168.1.0/24: 192.168.1.0 to 192.168.1.255 (256 addresses) (off)")
	if st, _ = h.a.be.WebInterface(); st.Stored.Allow.SameNetwork() {
		t.Fatalf("after narrowing: %+v", st.Stored.Allow)
	}
}

// Untouched, the page shows the default: the same network, its real cards.
func TestPrefsWebAccessDefault(t *testing.T) {
	h := newHarness(t, 130, 44)
	h.sim.InjectKey(tcell.KeyF9, 0, tcell.ModNone)
	h.waitFor("Upload limit")
	for i := 0; i < 5; i++ {
		h.key(tcell.KeyPgDn, 0)
	}
	h.waitFor("Allowed from (when on the network)")
	h.waitFor("Same network, eth0: 192.168.1.0/24")
	h.waitFor("eth0 192.168.1.0/24: 192.168.1.0 to 192.168.1.255 (256 addresses) (on)")
	h.waitFor("docker0 (container network) 172.17.0.0/16: 172.17.0.0 to 172.17.255.255 (65,536 addresses) (off)")
}

func TestWebAllowFromForm(t *testing.T) {
	// Commas between, so a Windows card's name with a space stays whole.
	a, err := webAllowFromForm(true, false, "Ethernet 2, 172.18.0.5/16", "docker0", "192.168.10.7/24, tailscale, 192.168.0.50")
	if err != nil || !a.SameNetwork() || a.Any || strings.Join(a.CardsOff, "|") != "Ethernet 2|172.18.0.0/16" || strings.Join(a.CardsOn, " ") != "docker0" ||
		strings.Join(a.Ranges, " ") != "192.168.10.0/24 100.64.0.0/10 fd7a:115c:a1e0::/48 192.168.0.50" {
		t.Fatalf("%+v %v", a, err)
	}
	if a, err = webAllowFromForm(false, false, "", "", ""); err != nil || a.SameNetwork() {
		t.Fatalf("same network off: %+v %v", a, err)
	}
	if _, err := webAllowFromForm(false, false, "", "", "192.168.0.0/40"); err == nil {
		t.Error("a bad range accepted")
	}
}

func TestWebAllowText(t *testing.T) {
	r, err := api.ParseAllowEntry("192.168.0.0/24")
	if err != nil {
		t.Fatal(err)
	}
	pub, err := api.ParseAllowEntry("203.0.113.0/24")
	if err != nil {
		t.Fatal(err)
	}
	cards := []api.NetworkCard{{Name: "eth0", Range: r}, {Name: "eth0", Range: pub}}
	st := &api.WebStatus{Effective: api.WebSettings{Network: true},
		Allow: api.DescribeAllow(api.WebAllow{Ranges: []string{"8.8.8.0/24"}}, cards)}
	s := webAllowText(st)
	for _, want := range []string{"This computer (always)", "192.168.0.0/24: 192.168.0.0 to 192.168.0.255 (256 addresses)",
		// (tview.Escape writes the mark's closing bracket as [].)
		"8.8.8.0/24: 8.8.8.0 to 8.8.8.255 (256 addresses) [public range: not recommended", "eth0 192.168.0.0/24",
		"eth0 203.0.113.0/24: 203.0.113.0 to 203.0.113.255 (256 addresses) (off, public range: not recommended)"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in %q", want, s)
		}
	}
	st.Effective.Network = false
	if !strings.Contains(webAllowText(st), "(when on the network)") {
		t.Error("network off not said")
	}
}
