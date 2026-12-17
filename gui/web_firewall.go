//go:build service

package main

// Windows Firewall and the web interface: with the web interface on the
// network, the service keeps one inbound rule that lets TCP to its port
// reach the service's own program (all profiles), and removes it when the
// web interface is off or kept to this computer. The rule only lets the
// traffic reach the service: the allow list (gui/api AllowMatcher) still
// decides who may use it. The uninstaller removes the rule with
// -remove-web-firewall. Other systems get no firewall change: the manuals
// say which port to open.
//
// The firewall itself is behind firewallAPI (Windows Firewall's COM API in
// web_firewall_windows.go), so the logic here is tested with a stand-in.

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/salvanza/salvanza_client/gui/api"
)

// Windows Firewall's values (NET_FW_PROFILE_TYPE2, NET_FW_IP_PROTOCOL).
const (
	fwProfileDomain  = 0x1
	fwProfilePrivate = 0x2
	fwProfilePublic  = 0x4
	fwProfileAll     = 0x7FFFFFFF
	fwProtocolTCP    = 6
)

// fwRule is a firewall rule as far as the service sets it.
type fwRule struct {
	Name, Description, Grouping string
	// Program is the full path of the program the rule is for.
	Program string
	// Ports is the local port(s), as Windows Firewall writes them ("18766").
	Ports    string
	Protocol int
	Inbound  bool
	Allow    bool
	Enabled  bool
	Profiles int32
}

// fwState is what keeps traffic out besides the rules, for the active
// network profiles.
type fwState struct {
	// Profiles are the active profiles (a mask of fwProfile*).
	Profiles int32
	// Enabled: the firewall is on for an active profile.
	Enabled bool
	// BlockAllInbound: an active profile blocks every incoming connection,
	// rules or not ("Block all incoming connections").
	BlockAllInbound bool
	// LocalRulesIgnored: a group policy makes Windows Firewall ignore this
	// computer's own rules (LocalPolicyModifyState is not OK).
	LocalRulesIgnored bool
}

// firewallAPI is Windows Firewall, or a stand-in in the tests.
type firewallAPI interface {
	// Rules are the rules named name.
	Rules(name string) ([]fwRule, error)
	// Add adds r.
	Add(r fwRule) error
	// Remove removes one rule named name.
	Remove(name string) error
	// State is the firewall's state for the active profiles.
	State() (fwState, error)
}

// webFirewallName is the rule's name, after the brand: "Salvanza web
// interface".
func webFirewallName() string {
	return product().ShortTitle + " web interface"
}

// webFirewallRule is the rule the web interface on port, served by
// program, needs.
func webFirewallRule(port int, program string) fwRule {
	return fwRule{
		Name:        webFirewallName(),
		Description: "Lets other computers reach the " + product().ShortTitle + " background service's web interface (HTTPS). The service's own allow list decides who may use it. Made and removed by the service.",
		Grouping:    product().ShortTitle,
		Program:     program,
		Ports:       strconv.Itoa(port),
		Protocol:    fwProtocolTCP,
		Inbound:     true,
		Allow:       true,
		Enabled:     true,
		Profiles:    fwProfileAll,
	}
}

// sameRule reports whether the rule there does what want does.
func sameRule(have, want fwRule) bool {
	return strings.EqualFold(have.Program, want.Program) && strings.TrimSpace(have.Ports) == want.Ports &&
		have.Protocol == want.Protocol && have.Inbound == want.Inbound && have.Allow == want.Allow &&
		have.Enabled == want.Enabled && have.Profiles&fwProfileAll == want.Profiles&fwProfileAll
}

// maxFirewallRemovals bounds the removals of rules of one name.
const maxFirewallRemovals = 64

// ensureFirewall makes the rules named name what want says: exactly the one
// rule want, or none when want is nil. It says what it changed ("" for
// nothing).
func ensureFirewall(fw firewallAPI, name string, want *fwRule) (string, error) {
	rules, err := fw.Rules(name)
	if err != nil {
		return "", fmt.Errorf("the Windows Firewall rules cannot be read: %w", err)
	}
	if want != nil && len(rules) == 1 && sameRule(rules[0], *want) {
		return "", nil
	}
	removed := 0
	for len(rules) > 0 {
		if removed >= maxFirewallRemovals {
			return "", fmt.Errorf("the Windows Firewall rule %q: %d still there after %d removals", name, len(rules), removed)
		}
		if err := fw.Remove(name); err != nil {
			return "", fmt.Errorf("the Windows Firewall rule %q cannot be removed: %w", name, err)
		}
		removed++
		if rules, err = fw.Rules(name); err != nil {
			return "", fmt.Errorf("the Windows Firewall rules cannot be read: %w", err)
		}
	}
	if want == nil {
		if removed == 0 {
			return "", nil
		}
		return fmt.Sprintf("Windows Firewall rule %q removed", name), nil
	}
	if err := fw.Add(*want); err != nil {
		return "", fmt.Errorf("the Windows Firewall rule %q cannot be added: %w", name, err)
	}
	verb := "added"
	if removed > 0 {
		verb = "updated"
	}
	return fmt.Sprintf("Windows Firewall rule %q %s: inbound TCP port %s to %s, all networks", name, verb, want.Ports, want.Program), nil
}

// wantedFirewallRule is the rule for the web interface as it runs: one when
// it runs on the network, none otherwise.
func wantedFirewallRule(running bool, eff api.WebSettings, program string) *fwRule {
	if !running || !eff.Enabled || !eff.Network {
		return nil
	}
	r := webFirewallRule(eff.PortOrDefault(), program)
	return &r
}

// profileNames is the active profiles in words.
func profileNames(p int32) string {
	var out []string
	for _, n := range []struct {
		bit  int32
		name string
	}{{fwProfileDomain, "domain"}, {fwProfilePrivate, "private"}, {fwProfilePublic, "public"}} {
		if p&n.bit != 0 {
			out = append(out, n.name)
		}
	}
	if len(out) == 0 {
		return "none"
	}
	return strings.Join(out, " and ")
}

// firewallStatus is the rule's state for the status, with the web
// interface on the network on port (lastErr: the last change that failed).
func firewallStatus(fw firewallAPI, eff api.WebSettings, running bool, program, lastErr string) *api.WebFirewall {
	name := webFirewallName()
	st := &api.WebFirewall{Name: name}
	port := eff.PortOrDefault()
	rules, err := fw.Rules(name)
	switch {
	case err != nil:
		st.Warning = "Windows Firewall cannot be read: " + err.Error()
		return st
	case len(rules) == 1 && sameRule(rules[0], webFirewallRule(port, program)):
		st.Rule = true
		st.Note = fmt.Sprintf("Windows Firewall rule %q lets TCP port %d in, on every network; the allow list decides who may use it.", name, port)
	case len(rules) > 0:
		st.Note = fmt.Sprintf("Windows Firewall rule %q is there but not as the service set it; the service sets it again when the web interface starts.", name)
	case running:
		st.Note = fmt.Sprintf("Windows Firewall has no rule %q: other computers cannot reach port %d.", name, port)
	default:
		st.Note = fmt.Sprintf("Windows Firewall rule %q is made when the web interface runs.", name)
	}
	if lastErr != "" {
		st.Warning = lastErr
	}
	s, err := fw.State()
	if err != nil || !s.Enabled {
		return st
	}
	var why []string
	if s.LocalRulesIgnored {
		why = append(why, fmt.Sprintf("a group policy makes Windows Firewall ignore this computer's own rules, so the rule does not apply: ask for a rule for TCP port %d in the policy", port))
	}
	if s.BlockAllInbound {
		why = append(why, fmt.Sprintf("Windows Firewall blocks every incoming connection on the active network (%s profile: Block all incoming connections)", profileNames(s.Profiles)))
	}
	if len(why) > 0 {
		w := "Other computers still cannot reach it: " + strings.Join(why, "; ") + "."
		if s.Profiles&fwProfilePublic != 0 {
			w = "The active network is Public. " + w
		}
		if st.Warning != "" {
			w = st.Warning + " " + w
		}
		st.Warning = w
	}
	return st
}

// syncFirewall makes the rule follow the web interface as it now runs, and
// logs what changed. w.mu is held.
func (w *webService) syncFirewall(eff api.WebSettings) {
	fw := systemFirewall()
	if fw == nil {
		return
	}
	program, err := os.Executable()
	if err != nil {
		w.fwErr = "Windows Firewall rule not set: the service's program is not known: " + err.Error()
		writeDebugLog("Web interface: " + w.fwErr)
		return
	}
	changed, err := ensureFirewall(fw, webFirewallName(), wantedFirewallRule(w.srv != nil, eff, program))
	w.fwErr = ""
	if err != nil {
		w.fwErr = err.Error()
		writeDebugLog("Web interface: " + w.fwErr)
		return
	}
	if changed != "" {
		writeDebugLog("Web interface: " + changed)
	}
}

// firewallStatusLocked is the status's Firewall: on Windows with the web
// interface on the network. w.mu is held.
func (w *webService) firewallStatusLocked(eff api.WebSettings) *api.WebFirewall {
	if !eff.Enabled || !eff.Network {
		return nil
	}
	fw := systemFirewall()
	if fw == nil {
		return nil
	}
	program, err := os.Executable()
	if err != nil {
		return &api.WebFirewall{Name: webFirewallName(), Warning: "the service's program is not known: " + err.Error()}
	}
	return firewallStatus(fw, eff, w.srv != nil, program, w.fwErr)
}

// removeWebFirewallArg reports whether args are -remove-web-firewall alone
// (the uninstaller's call); err when it is there with anything else.
func removeWebFirewallArg(args []string) (bool, error) {
	found := false
	for _, a := range args {
		if strings.TrimLeft(a, "-") == "remove-web-firewall" && strings.HasPrefix(a, "-") {
			found = true
		}
	}
	if !found {
		return false, nil
	}
	if len(args) != 1 {
		return true, fmt.Errorf("-remove-web-firewall takes nothing else")
	}
	return true, nil
}

// runRemoveWebFirewall removes the rule (the uninstaller, as SYSTEM): the
// exit code is 0 when it is gone or there is no firewall to ask.
func runRemoveWebFirewall() int {
	fw := systemFirewall()
	if fw == nil {
		return 0
	}
	changed, err := ensureFirewall(fw, webFirewallName(), nil)
	if err != nil {
		writeDebugLog("[Uninstall] " + err.Error())
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if changed != "" {
		writeDebugLog("[Uninstall] " + changed)
		fmt.Println(changed)
	}
	return 0
}
