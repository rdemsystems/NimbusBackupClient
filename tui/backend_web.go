package tui

import (
	"errors"
	"net/netip"
	"strconv"
	"time"

	"github.com/salvanza/salvanza_client/gui/api"
)

func (b *serviceBackend) WebInterface() (*api.WebStatus, error) { return b.c.GetWebInterface() }

func (b *serviceBackend) SetWebInterface(w api.WebSettings) (*api.WebStatus, error) {
	return b.c.SetWebInterface(w)
}

func (b *serviceBackend) SetWebPassword(password string) error { return b.c.SetWebPassword(password) }

func (b *serviceBackend) UnblockWebAddress(addr string) (*api.WebStatus, error) {
	return b.c.UnblockWebAddress(addr)
}

// The demo keeps its web setting in memory.

func (d *demoBackend) WebInterface() (*api.WebStatus, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.webStatusLocked(), nil
}

// demoCards are the demo computer's network cards (made up).
var demoCards = []api.NetworkCard{
	{Name: "eth0", Range: netip.MustParsePrefix("192.168.1.0/24")},
	{Name: "docker0", Range: netip.MustParsePrefix("172.17.0.0/16"), Kind: api.CardContainer},
}

func (d *demoBackend) webStatusLocked() *api.WebStatus {
	w := d.web
	w.PasswordSet = d.webPassword != ""
	st := &api.WebStatus{Stored: w, Effective: w, Running: w.Enabled, Allow: api.DescribeAllow(w.Allow, demoCards)}
	if w.Enabled {
		st.URL = "https://localhost:" + strconv.Itoa(w.PortOrDefault()) + "/"
		st.Fingerprint = "AA:BB:CC:DD (demo)"
		if !d.webUnblocked {
			now := time.Now()
			st.Blocks = []api.WebBlock{{Addr: "192.168.1.66", Since: now.Add(-5 * time.Minute), Until: now.Add(15 * time.Minute),
				Reason: "5 or more incorrect passwords in a row from this address"}}
		}
	}
	st.BlockMinutes = w.BlockMinutes
	if st.BlockMinutes == 0 {
		st.BlockMinutes = api.DefaultBlockMinutes
	}
	return st
}

// UnblockWebAddress lifts the demo's made-up block.
func (d *demoBackend) UnblockWebAddress(addr string) (*api.WebStatus, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.webUnblocked || !d.web.Enabled || (addr != "all" && addr != "192.168.1.66") {
		return nil, errors.New("web interface: " + addr + " is not blocked")
	}
	d.webUnblocked = true
	return d.webStatusLocked(), nil
}

func (d *demoBackend) SetWebInterface(w api.WebSettings) (*api.WebStatus, error) {
	if err := w.Validate(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if w.Enabled && w.AuthMode() == api.WebAuthPassword && d.webPassword == "" {
		return nil, errors.New("web interface: set the web password first")
	}
	w.PasswordHash, w.PasswordSet = "", false
	d.web = w
	return d.webStatusLocked(), nil
}

func (d *demoBackend) SetWebPassword(password string) error {
	if password != "" && len(password) < 12 {
		return errors.New("the web password must be at least 12 characters")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.webPassword = password
	return nil
}
