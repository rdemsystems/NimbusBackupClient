package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

// The Preferences page Web interface turns it on, keeps the password
// hidden, and refuses password sign-in until a web password is set.
func TestPrefsWebInterface(t *testing.T) {
	h := newHarness(t, 130, 44)
	h.sim.InjectKey(tcell.KeyF9, 0, tcell.ModNone)
	h.waitFor("Upload limit")
	for i := 0; i < 4; i++ {
		h.key(tcell.KeyPgDn, 0)
	}
	h.waitFor("Turn on the web interface")
	h.waitFor("no web password is set")

	// on, this computer only
	h.typ(' ')
	h.key(tcell.KeyCtrlS, 0)
	h.waitFor("web interface saved")
	h.waitFor("https://localhost:18766/")
	st, _ := h.a.be.WebInterface()
	if !st.Stored.Enabled || st.Stored.Network {
		t.Fatalf("after save: %+v", st.Stored)
	}

	// password sign-in without a password is refused
	h.key(tcell.KeyTab, 0) // network
	h.key(tcell.KeyTab, 0) // port
	h.key(tcell.KeyTab, 0) // who signs in
	h.key(tcell.KeyEnter, 0)
	h.key(tcell.KeyDown, 0)
	h.key(tcell.KeyEnter, 0)
	h.key(tcell.KeyCtrlS, 0)
	h.waitFor("set the web password first")
	h.key(tcell.KeyEnter, 0)
	h.waitGone("set the web password first")

	// with a password typed in, the same save goes through
	h.key(tcell.KeyTab, 0) // certificate
	h.key(tcell.KeyTab, 0) // key
	h.key(tcell.KeyTab, 0) // password
	h.typeText("a-web-password-1")
	if strings.Contains(h.screen(), "a-web-password-1") {
		t.Errorf("the password was shown:\n%s", h.screen())
	}
	h.key(tcell.KeyCtrlS, 0)
	h.waitFor("a web password is set")
	st, _ = h.a.be.WebInterface()
	if st.Stored.AuthMode() != "password" || !st.Stored.PasswordSet {
		t.Fatalf("after password save: %+v", st.Stored)
	}
	if strings.Contains(h.screen(), "a-web-password-1") {
		t.Errorf("the password was shown after saving:\n%s", h.screen())
	}
}
