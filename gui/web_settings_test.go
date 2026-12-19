package main

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/salvanza/salvanza_client/gui/api"
)

func TestEffectiveWebSettings(t *testing.T) {
	stored := &api.WebSettings{Enabled: false, Port: 0, Network: false}
	if envWeb != "SALVANZA_WEBUI" || envWebPasswordFile != "SALVANZA_WEBUI_PASSWORD_FILE" {
		t.Errorf("names %s %s", envWeb, envWebPasswordFile)
	}
	env := map[string]string{envWeb: "on", envWebPort: "9443", envWebListen: "network", envWebAuth: "password", envWebHosts: "Proxy.example, nas"}
	eff, used, err := effectiveWebSettings(stored, func(k string) string { return env[k] })
	if err != nil || !eff.Enabled || eff.Port != 9443 || !eff.Network || eff.Auth != "password" || len(used) != 5 ||
		len(eff.ExtraHosts) != 2 || eff.ExtraHosts[0] != "proxy.example" {
		t.Fatalf("%+v %v %v", eff, used, err)
	}
	if stored.Enabled || stored.Network {
		t.Error("the stored setting was changed")
	}
	eff, used, err = effectiveWebSettings(stored, func(string) string { return "" })
	if err != nil || eff.Enabled || eff.Network || len(used) != 0 || eff.PortOrDefault() != api.DefaultWebPort {
		t.Fatalf("no environment: %+v %v %v", eff, used, err)
	}
	for k, v := range map[string]string{envWeb: "maybe", envWebPort: "70000", envWebListen: "everywhere", envWebAuth: "pam", envWebHosts: "*.example"} {
		if _, _, err := effectiveWebSettings(stored, func(n string) string {
			if n == k {
				return v
			}
			return ""
		}); err == nil {
			t.Errorf("%s=%s accepted", k, v)
		}
	}
}

// The administrator groups, sudo's rights and the directory from the
// environment.
func TestWebAdminsAndDirectoryFromEnv(t *testing.T) {
	stored := &api.WebSettings{AdminGroups: []string{"wheel2"}, Directory: &api.WebDirectory{URLs: []string{"ldaps://old"}, Base: "dc=old", AdminGroup: "g"}}
	env := map[string]string{
		envWebAuth: "directory", envWebAdmins: "domain admins; Salvanza Admins, Domain Admins", envWebSudoAdmins: "on",
		envLDAPURL: "ldaps://dc1.pbstest.internal ldap://dc2.pbstest.internal", envLDAPUser: "{user}@pbstest.internal",
		envLDAPAdminGroup: "Salvanza Admins",
	}
	eff, used, err := effectiveWebSettings(stored, func(k string) string { return env[k] })
	if err != nil || eff.Auth != api.WebAuthDirectory || len(eff.AdminGroups) != 2 || eff.AdminGroups[1] != "Salvanza Admins" || !eff.SudoAdmins {
		t.Fatalf("%+v %v %v", eff, used, err)
	}
	d := eff.Directory
	if d == nil || len(d.URLs) != 2 || d.URLs[1] != "ldap://dc2.pbstest.internal" || d.User != "{user}@pbstest.internal" ||
		d.Base != "dc=old" || d.AdminGroup != "Salvanza Admins" || len(used) != 6 {
		t.Fatalf("directory %+v, used %v", d, used)
	}
	if stored.Directory.URLs[0] != "ldaps://old" || stored.Directory.AdminGroup != "g" {
		t.Error("the stored directory was changed")
	}
	if d.Ready() != "" {
		t.Errorf("complete directory: %s", d.Ready())
	}
	for k, v := range map[string]string{envWebSudoAdmins: "perhaps", envLDAPURL: "http://dc1", envLDAPUser: "admin@corp", envWebAdmins: "a:b"} {
		if _, _, err := effectiveWebSettings(stored, func(n string) string {
			if n == k {
				return v
			}
			return ""
		}); err == nil {
			t.Errorf("%s=%s accepted", k, v)
		}
	}
	// The directory sign-in reads the service account's password from its
	// file and refuses an incomplete setting.
	if _, err := webDirectoryAuth(&api.WebDirectory{URLs: []string{"ldaps://dc1"}, Base: "dc=x"}); err == nil {
		t.Error("a directory without its group was accepted")
	}
	pw := filepath.Join(t.TempDir(), "bind.pw")
	if err := os.WriteFile(pw, []byte("reader-pw\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := webDirectoryAuth(&api.WebDirectory{URLs: []string{"ldaps://dc1"}, Base: "dc=x", AdminGroup: "g", BindDN: "cn=r", BindPasswordFile: pw}); err != nil {
		t.Errorf("service account: %v", err)
	}
	if _, err := webDirectoryAuth(&api.WebDirectory{URLs: []string{"ldaps://dc1"}, Base: "dc=x", AdminGroup: "g", BindDN: "cn=r", BindPasswordFile: pw + ".none"}); err == nil {
		t.Error("a missing password file was accepted")
	}
}

// SALVANZA_WEBUI_ALLOW replaces the stored allow list.
func TestWebAllowFromEnv(t *testing.T) {
	stored := &api.WebSettings{Network: true, Allow: api.WebAllow{Ranges: []string{"10.0.0.0/8"}}}
	env := func(v string) func(string) string {
		return func(k string) string {
			if k == envWebAllow {
				return v
			}
			return ""
		}
	}
	// Commas between the items (a card's name can have a space in it).
	eff, used, err := effectiveWebSettings(stored, env("same-network, !Ethernet 2, +docker0, 192.168.7.9/24, tailscale,192.168.0.50"))
	a := eff.Allow
	if err != nil || len(used) != 1 || !a.SameNetwork() || a.Any || len(a.CardsOff) != 1 || a.CardsOff[0] != "Ethernet 2" ||
		len(a.CardsOn) != 1 || a.CardsOn[0] != "docker0" ||
		len(a.Ranges) != 4 || a.Ranges[0] != "192.168.7.0/24" || a.Ranges[1] != api.TailscaleRanges[0] || a.Ranges[3] != "192.168.0.50" {
		t.Fatalf("%+v %v %v", a, used, err)
	}
	// The list is all of it: no same network unless it says so.
	if eff, _, err = effectiveWebSettings(stored, env("any")); err != nil || !eff.Allow.Any || len(eff.Allow.Ranges) != 0 || eff.Allow.SameNetwork() {
		t.Errorf("any: %+v %v", eff.Allow, err)
	}
	if eff, _, err = effectiveWebSettings(stored, env("192.168.9.0/24")); err != nil || eff.Allow.SameNetwork() {
		t.Errorf("a range: %+v %v", eff.Allow, err)
	}
	if eff, _, err = effectiveWebSettings(stored, env("+docker0")); err != nil || !eff.Allow.SameNetwork() {
		t.Errorf("+docker0: %+v %v", eff.Allow, err)
	}
	if eff, _, err = effectiveWebSettings(stored, env("local")); err != nil || eff.Allow.SameNetwork() || len(eff.Allow.Ranges) != 0 {
		t.Errorf("local: %+v %v", eff.Allow, err)
	}
	if _, _, err = effectiveWebSettings(stored, env("192.168.0.0/33")); err == nil {
		t.Error("a bad range accepted")
	}
	if len(stored.Allow.Ranges) != 1 {
		t.Error("the stored setting was changed")
	}
}

// PreviewWebAllow shows a changed list and warns of what it widens, not of
// what it narrows; SetWebInterface keeps the list in its normal form.
func TestPreviewAndSetWebAllow(t *testing.T) {
	deployTestDir(t)
	saved := webCards
	t.Cleanup(func() { webCards = saved })
	webCards = func() []api.NetworkCard {
		return []api.NetworkCard{{Name: "eth0", Range: netip.MustParsePrefix("192.168.0.0/16")}}
	}
	a := &App{config: &Config{}}
	// Not on the network yet: same network (the default) is a widening.
	p, err := a.PreviewWebAllow(api.WebAllow{Ranges: []string{"81.2.3.4/16"}})
	if err != nil || len(p.Warnings) != 2 || !strings.HasPrefix(p.Warnings[1], "Not recommended") ||
		p.Allow.Ranges[0] != "81.2.0.0/16" || len(p.View.Cards) != 1 || !p.View.Cards[0].On {
		t.Fatalf("%+v %v", p, err)
	}
	// Network on with nothing chosen: the same network.
	st, err := a.SetWebInterface(api.WebSettings{Network: true})
	if err != nil || len(st.Allow.Lines) != 2 || !strings.Contains(st.Allow.Lines[1], "192.168.0.0/16: 192.168.0.0 to 192.168.255.255 (65,536 addresses)") {
		t.Fatalf("default: %v %v", err, st)
	}
	st, err = a.SetWebInterface(api.WebSettings{Network: true, Allow: api.WebAllow{Ranges: []string{"10.1.2.3/8"}}})
	if err != nil || a.config.WebInterface.Allow.Ranges[0] != "10.0.0.0/8" {
		t.Fatalf("set: %v %+v", err, a.config.WebInterface)
	}
	if len(st.Allow.Lines) != 3 || !strings.Contains(st.Allow.Lines[1], "192.168.0.0/16: 192.168.0.0 to 192.168.255.255 (65,536 addresses)") {
		t.Errorf("status lines %v", st.Allow.Lines)
	}
	if p, _ = a.PreviewWebAllow(api.WebAllow{SameNetworkOff: true, Ranges: []string{"10.0.0.0/8"}}); len(p.Warnings) != 0 {
		t.Errorf("narrowing warned: %v", p.Warnings)
	}
	if p, _ = a.PreviewWebAllow(api.WebAllow{Any: true}); len(p.Warnings) != 1 || !strings.Contains(p.Warnings[0], "every address") {
		t.Errorf("any: %v", p.Warnings)
	}
}

func TestWebPasswordFromEnv(t *testing.T) {
	f := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(f, []byte("from-the-file-123\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pw, err := webPasswordFromEnv(func(k string) string {
		return map[string]string{envWebPasswordFile: f, envWebPassword: "ignored"}[k]
	})
	if err != nil || pw != "from-the-file-123" {
		t.Errorf("file: %q %v", pw, err)
	}
	pw, _ = webPasswordFromEnv(func(k string) string { return map[string]string{envWebPassword: "plain-one-12345"}[k] })
	if pw != "plain-one-12345" {
		t.Errorf("variable: %q", pw)
	}
}

// The web password is the sign-in only in a container: on a computer with
// accounts of its own (whether this build can check them or not) turning it
// on is refused, turning the web interface off still works, and in a
// container nothing changes.
func TestWebPasswordOnlyInAContainer(t *testing.T) {
	deployTestDir(t)
	saved := webContainer
	t.Cleanup(func() { webContainer = saved })
	a := &App{config: &Config{}}
	pwOn := api.WebSettings{Enabled: true, Auth: api.WebAuthPassword}

	webContainer = func() string { return "" }
	if _, err := a.SetWebInterface(pwOn); !errors.Is(err, api.ErrWebPasswordNotHere) {
		t.Fatalf("outside a container: %v", err)
	}
	if a.config.WebInterface != nil {
		t.Fatalf("saved anyway: %+v", a.config.WebInterface)
	}
	if _, err := a.SetWebInterface(api.WebSettings{Enabled: false, Auth: api.WebAuthPassword}); err != nil {
		t.Fatalf("turning it off: %v", err)
	}
	if _, err := a.SetWebInterface(api.WebSettings{Enabled: true}); err != nil {
		t.Fatalf("the computer's accounts: %v", err)
	}

	webContainer = func() string { return "docker" }
	if _, err := a.SetWebInterface(pwOn); err == nil || errors.Is(err, api.ErrWebPasswordNotHere) {
		t.Fatalf("in a container without a password: %v", err)
	}
	if err := a.SetWebPassword("fake-test-password-123"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetWebInterface(pwOn); err != nil {
		t.Fatalf("in a container: %v", err)
	}
	if w := a.config.WebInterface; w == nil || !w.Enabled || w.AuthMode() != api.WebAuthPassword {
		t.Fatalf("container setting %+v", w)
	}
}

// SaveConfig waits for a change of the web setting in progress, then keeps
// it: the window's settings form cannot write the old one back.
func TestSaveConfigWaitsForWebSettingChange(t *testing.T) {
	deployTestDir(t)
	a := &App{config: &Config{WebInterface: &api.WebSettings{Enabled: false}}}
	webSettingsMu.Lock()
	done := make(chan error, 1)
	go func() {
		done <- a.SaveConfig(&Config{BaseURL: "https://pbs.example:8007", AuthID: "backup@pbs!tok", Secret: "s", Datastore: "ds"})
	}()
	select {
	case err := <-done:
		webSettingsMu.Unlock()
		t.Fatalf("SaveConfig did not wait for the web setting: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	a.config.WebInterface = &api.WebSettings{Enabled: true}
	webSettingsMu.Unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if a.config.WebInterface == nil || !a.config.WebInterface.Enabled {
		t.Errorf("the change made meanwhile was lost: %+v", a.config.WebInterface)
	}
}

// The settings form, and the web page, cannot change the web interface.
func TestSaveConfigKeepsWebInterface(t *testing.T) {
	c := &Config{WebInterface: &api.WebSettings{Enabled: true, PasswordHash: "h"}}
	if s := c.sanitized(); s.WebInterface.PasswordHash != "" || !s.WebInterface.PasswordSet || c.WebInterface.PasswordHash != "h" {
		t.Errorf("sanitized %+v, original %+v", s.WebInterface, c.WebInterface)
	}
}
