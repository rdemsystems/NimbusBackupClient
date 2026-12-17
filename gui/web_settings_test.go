package main

import (
	"os"
	"path/filepath"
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
