package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

// Debug logging comes from the service's "debug" setting: on until a time
// still to come is kept as it is, until turned off is forever, and a time
// passed is off.
func TestDebugFromConfig(t *testing.T) {
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		doc  map[string]interface{}
		want string
	}{
		{map[string]interface{}{}, debugOff},
		{map[string]interface{}{"debug": map[string]interface{}{"on": false}}, debugOff},
		{map[string]interface{}{"debug": map[string]interface{}{"on": true}}, "forever"},
		{map[string]interface{}{"debug": map[string]interface{}{"on": true, "until": "2026-12-24T10:00:00Z"}}, debugKeep},
		{map[string]interface{}{"debug": map[string]interface{}{"on": true, "until": "2026-12-16T10:00:00Z"}}, debugOff},
		{map[string]interface{}{"debug": map[string]interface{}{"on": true, "until": "not a time"}}, debugOff},
	} {
		if got, _ := debugFromConfig(tc.doc, now); got != tc.want {
			t.Errorf("debugFromConfig(%v) = %q, want %q", tc.doc, got, tc.want)
		}
	}
	for choice, want := range map[string]int64{"1d": 86400, "7d": 7 * 86400, "30d": 30 * 86400, "forever": 0} {
		if on, secs, err := debugSeconds(choice); err != nil || !on || secs != want {
			t.Errorf("debugSeconds(%q) = %v %d %v, want on for %d", choice, on, secs, err, want)
		}
	}
	if on, _, err := debugSeconds(debugOff); on || err != nil {
		t.Errorf("off is on: %v %v", on, err)
	}
	if got := debugLabel(Prefs{DebugEnv: true}); !strings.Contains(got, "SALVANZA_DEBUG") {
		t.Errorf("the environment is not named: %q", got)
	}
	if got := debugLabel(Prefs{}); strings.Contains(got, "SALVANZA_DEBUG") {
		t.Errorf("named without it: %q", got)
	}
}

// The Backup options page offers debug logging and saves a choice; saved
// again unchanged, the time it was turned on for is kept.
func TestPreferencesSaveDebugLogging(t *testing.T) {
	h := newHarness(t, 130, 44)
	h.sim.InjectKey(tcell.KeyF9, 0, tcell.ModNone)
	h.waitFor("Debug logging")
	deadline := time.Now().Add(5 * time.Second)
	for {
		var got string
		h.onUI(func() { got = h.a.pf.logWeeks.GetText() })
		if got == "52" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the preferences were not read")
		}
		time.Sleep(50 * time.Millisecond)
	}
	h.onUI(func() {
		for i, v := range h.a.pf.debugValues {
			if v == "30d" {
				h.a.pf.debug.SetCurrentOption(i)
			}
		}
	})
	h.onUI(h.a.pf.save)
	h.waitFor("preferences saved")
	p, err := h.a.be.Prefs()
	if err != nil || p.Debug != debugKeep || time.Until(p.DebugUntil) < 29*24*time.Hour {
		t.Fatalf("saved: %q until %v, %v", p.Debug, p.DebugUntil, err)
	}
	until := p.DebugUntil
	// The page shows it as on until that time, and saving keeps it.
	deadline = time.Now().Add(5 * time.Second)
	for {
		var first string
		h.onUI(func() {
			if len(h.a.pf.debugValues) > 0 {
				first = h.a.pf.debugValues[0]
			}
		})
		if first == debugKeep {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the page does not show the time debug logging is on until")
		}
		time.Sleep(50 * time.Millisecond)
	}
	h.onUI(h.a.pf.save)
	h.waitFor("preferences saved")
	if p, _ := h.a.be.Prefs(); !p.DebugUntil.Equal(until) {
		t.Errorf("saving again moved the time from %v to %v", until, p.DebugUntil)
	}
}
