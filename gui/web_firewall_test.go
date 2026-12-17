//go:build service

package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/salvanza/salvanza_client/gui/api"
)

// fakeFirewall stands in for Windows Firewall.
type fakeFirewall struct {
	rules              []fwRule
	state              fwState
	readErr, removeErr error
	adds, removes      int
}

func (f *fakeFirewall) Rules(name string) ([]fwRule, error) {
	if f.readErr != nil {
		return nil, f.readErr
	}
	var out []fwRule
	for _, r := range f.rules {
		if strings.EqualFold(r.Name, name) {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeFirewall) Add(r fwRule) error { f.adds++; f.rules = append(f.rules, r); return nil }

func (f *fakeFirewall) Remove(name string) error {
	if f.removeErr != nil {
		return f.removeErr
	}
	for i, r := range f.rules {
		if strings.EqualFold(r.Name, name) {
			f.rules = append(f.rules[:i], f.rules[i+1:]...)
			f.removes++
			return nil
		}
	}
	return nil
}

func (f *fakeFirewall) State() (fwState, error) { return f.state, nil }

const testProgram = `C:\Program Files\Salvanza\salvanza-svc.exe`

func TestWebFirewallRuleFollowsTheWebInterface(t *testing.T) {
	name := webFirewallName()
	if !strings.HasSuffix(name, " web interface") || name == " web interface" {
		t.Fatalf("name %q", name)
	}
	other := fwRule{Name: "Something else", Program: testProgram, Ports: "18766", Protocol: fwProtocolTCP, Inbound: true, Allow: true, Enabled: true, Profiles: fwProfileAll}
	fw := &fakeFirewall{rules: []fwRule{other}}
	on := api.WebSettings{Enabled: true, Network: true}

	// On the network and running: one rule, TCP 18766 in, to the service, every profile.
	msg, err := ensureFirewall(fw, name, wantedFirewallRule(true, on, testProgram))
	if err != nil || !strings.Contains(msg, "added") || fw.adds != 1 {
		t.Fatalf("add: %q %v", msg, err)
	}
	r, _ := fw.Rules(name)
	if len(r) != 1 || r[0].Ports != "18766" || r[0].Protocol != fwProtocolTCP || !r[0].Inbound || !r[0].Allow || !r[0].Enabled ||
		r[0].Profiles != fwProfileAll || r[0].Program != testProgram {
		t.Fatalf("rule %+v", r)
	}
	// Again: nothing to do (the program's case does not matter).
	if msg, err = ensureFirewall(fw, name, wantedFirewallRule(true, on, strings.ToUpper(testProgram))); err != nil || msg != "" || fw.adds != 1 {
		t.Fatalf("same rule: %q %v", msg, err)
	}
	// Another port: updated, still one rule.
	on.Port = 18800
	if msg, err = ensureFirewall(fw, name, wantedFirewallRule(true, on, testProgram)); err != nil || !strings.Contains(msg, "updated") {
		t.Fatalf("port: %q %v", msg, err)
	}
	if r, _ = fw.Rules(name); len(r) != 1 || r[0].Ports != "18800" {
		t.Fatalf("after the port change %+v", r)
	}
	// Two of them (an old install's, say): one left.
	fw.rules = append(fw.rules, r[0])
	if msg, err = ensureFirewall(fw, name, wantedFirewallRule(true, on, testProgram)); err != nil || !strings.Contains(msg, "updated") {
		t.Fatalf("two: %q %v", msg, err)
	}
	if r, _ = fw.Rules(name); len(r) != 1 {
		t.Fatalf("after two: %d rules", len(r))
	}
	// A rule turned off by hand is set again.
	fw.rules[len(fw.rules)-1].Enabled = false
	if msg, _ = ensureFirewall(fw, name, wantedFirewallRule(true, on, testProgram)); !strings.Contains(msg, "updated") {
		t.Errorf("disabled rule: %q", msg)
	}

	// Local only, off, or not running: no rule; another rule stays.
	for _, c := range []struct {
		running bool
		eff     api.WebSettings
	}{{true, api.WebSettings{Enabled: true}}, {true, api.WebSettings{Network: true}}, {false, api.WebSettings{Enabled: true, Network: true}}} {
		if wantedFirewallRule(c.running, c.eff, testProgram) != nil {
			t.Errorf("%+v: a rule wanted", c)
		}
	}
	if msg, err = ensureFirewall(fw, name, nil); err != nil || !strings.Contains(msg, "removed") {
		t.Fatalf("remove: %q %v", msg, err)
	}
	if r, _ = fw.Rules(name); len(r) != 0 || len(fw.rules) != 1 || fw.rules[0].Name != "Something else" {
		t.Fatalf("after removing: %+v", fw.rules)
	}
	if msg, err = ensureFirewall(fw, name, nil); err != nil || msg != "" {
		t.Errorf("nothing to remove: %q %v", msg, err)
	}

	// Errors say so.
	fw.readErr = errors.New("access denied")
	if _, err = ensureFirewall(fw, name, nil); err == nil || !strings.Contains(err.Error(), "cannot be read") {
		t.Errorf("read error: %v", err)
	}
	fw.readErr = nil
	fw.rules = append(fw.rules, webFirewallRule(1, testProgram))
	fw.removeErr = errors.New("access denied")
	if _, err = ensureFirewall(fw, name, nil); err == nil || !strings.Contains(err.Error(), "cannot be removed") {
		t.Errorf("remove error: %v", err)
	}
}

func TestWebFirewallStatus(t *testing.T) {
	on := api.WebSettings{Enabled: true, Network: true}
	fw := &fakeFirewall{state: fwState{Profiles: fwProfilePrivate, Enabled: true}}
	st := firewallStatus(fw, on, true, testProgram, "")
	if st.Rule || !strings.Contains(st.Note, "no rule") || st.Warning != "" {
		t.Errorf("missing: %+v", st)
	}
	fw.rules = []fwRule{webFirewallRule(18766, testProgram)}
	st = firewallStatus(fw, on, true, testProgram, "")
	if !st.Rule || !strings.Contains(st.Note, "lets TCP port 18766 in") || st.Warning != "" || st.Name != webFirewallName() {
		t.Errorf("there: %+v", st)
	}
	// Another port than the rule's: not as the service set it.
	on.Port = 18800
	if st = firewallStatus(fw, on, true, testProgram, ""); st.Rule || !strings.Contains(st.Note, "not as the service set it") {
		t.Errorf("other port: %+v", st)
	}
	on.Port = 0
	// A group policy that ignores local rules, on a Public network.
	fw.state = fwState{Profiles: fwProfilePublic, Enabled: true, LocalRulesIgnored: true}
	st = firewallStatus(fw, on, true, testProgram, "")
	if !strings.HasPrefix(st.Warning, "The active network is Public.") || !strings.Contains(st.Warning, "group policy") {
		t.Errorf("group policy: %+v", st)
	}
	fw.state = fwState{Profiles: fwProfilePrivate, Enabled: true, BlockAllInbound: true}
	if st = firewallStatus(fw, on, true, testProgram, "the last change failed"); !strings.Contains(st.Warning, "the last change failed") ||
		!strings.Contains(st.Warning, "blocks every incoming connection") || strings.Contains(st.Warning, "Public") {
		t.Errorf("block all: %+v", st)
	}
	// The firewall off: nothing more to say.
	fw.state = fwState{Profiles: fwProfilePublic, LocalRulesIgnored: true}
	if st = firewallStatus(fw, on, true, testProgram, ""); st.Warning != "" {
		t.Errorf("firewall off: %+v", st)
	}
	fw.readErr = errors.New("no")
	if st = firewallStatus(fw, on, true, testProgram, ""); !strings.Contains(st.Warning, "cannot be read") {
		t.Errorf("read error: %+v", st)
	}
	if got := profileNames(fwProfileDomain | fwProfilePublic); got != "domain and public" {
		t.Errorf("profiles %q", got)
	}
}

func TestRemoveWebFirewallArg(t *testing.T) {
	for _, c := range []struct {
		args    []string
		ok, err bool
	}{
		{[]string{"-remove-web-firewall"}, true, false},
		{[]string{"--remove-web-firewall"}, true, false},
		{[]string{"-remove-web-firewall", "x"}, true, true},
		{[]string{"-web-interface", "1"}, false, false},
		{[]string{"remove-web-firewall"}, false, false},
		{nil, false, false},
	} {
		ok, err := removeWebFirewallArg(c.args)
		if ok != c.ok || (err != nil) != c.err {
			t.Errorf("%v: %v %v", c.args, ok, err)
		}
	}
}
