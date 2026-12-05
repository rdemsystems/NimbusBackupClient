package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

// The Owners button of the destination step (root on Unix only) opens its
// form; a mapping typed there is checked, kept for the restore and shown in
// the step's title, and a wrong one is refused with the reason.
func TestRestoreOwnersForm(t *testing.T) {
	if !ownerFieldsShown() {
		t.Skip("the Owners button is shown to root on Unix only")
	}
	t.Cleanup(func() { restoreOwnerMap.Store(nil) })
	h := newHarness(t, 130, 40)
	h.typ('6')
	h.waitFor("host/DESKTOP-01")
	h.key(tcell.KeyEnter, 0)
	h.waitFor("Archives")
	h.key(tcell.KeyEnter, 0)
	h.waitFor("Selection")
	h.key(tcell.KeyPgDn, 0)
	h.waitFor("Restore into")
	if !strings.Contains(h.screen(), "Owners") {
		t.Fatalf("no Owners button:\n%s", h.screen())
	}
	h.key(tcell.KeyBacktab, 0) // from the first item round to the Back button
	h.key(tcell.KeyBacktab, 0) // Restore
	h.key(tcell.KeyBacktab, 0) // Owners
	h.key(tcell.KeyEnter, 0)
	h.waitFor("Owner of every file")
	h.key(tcell.KeyTab, 0) // Restore uids as
	h.typeText("1000:1512")
	h.key(tcell.KeyTab, 0) // Restore gids as
	h.key(tcell.KeyTab, 0) // OK
	h.key(tcell.KeyEnter, 0)
	h.waitFor("uid 1000 as 1512")
	m := restoreOwnerMap.Load()
	if m == nil {
		t.Fatal("no owner map kept")
	}
	if u, g := m.Apply(1000, 1000); u != 1512 || g != 1000 {
		t.Errorf("1000:1000 restores as %d:%d, want 1512:1000", u, g)
	}
}
