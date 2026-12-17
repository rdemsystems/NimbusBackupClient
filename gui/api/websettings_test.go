package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEditWebSettingsFileKeepsTheRest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	orig := `{"smtp_password":"sealed:abc","pbs_servers":{"a":{"secret":"sealed:x","n":12345678901234567890}},"theme":null}`
	if err := os.WriteFile(path, []byte("\xef\xbb\xbf"+orig), 0o600); err != nil {
		t.Fatal(err)
	}
	err := EditWebSettingsFile(path, func(w *WebSettings) error {
		w.Enabled, w.Network, w.Port = true, true, 9000
		w.PasswordSet = true // never stored
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if string(doc["smtp_password"]) != `"sealed:abc"` || !strings.Contains(string(doc["pbs_servers"]), "12345678901234567890") {
		t.Errorf("other settings changed: %s", b)
	}
	w, err := ReadWebSettingsFile(path)
	if err != nil || !w.Enabled || !w.Network || w.Port != 9000 || w.PasswordSet {
		t.Errorf("read back %+v %v", w, err)
	}
	// A bad change is refused and the file is left alone.
	before, _ := os.ReadFile(path)
	if err := EditWebSettingsFile(path, func(w *WebSettings) error { w.Port = 70000; return nil }); err == nil {
		t.Error("port 70000 accepted")
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Error("the file changed after a refused edit")
	}
	// No file yet: one is made.
	fresh := filepath.Join(t.TempDir(), "sub", "config.json")
	if err := EditWebSettingsFile(fresh, func(w *WebSettings) error { w.Enabled = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if w, _ := ReadWebSettingsFile(fresh); !w.Enabled {
		t.Error("new file not written")
	}
}

func TestWebSettingsValidateAndPublic(t *testing.T) {
	if err := (WebSettings{CertFile: "c"}).Validate(); err == nil {
		t.Error("a certificate without its key accepted")
	}
	if err := (WebSettings{Auth: "pam"}).Validate(); err == nil {
		t.Error("unknown sign-in accepted")
	}
	for _, h := range []string{"*.example.com", "proxy.example:443", "-bad.example", "a b", "192.168.0.5/24", ""} {
		if err := (WebSettings{ExtraHosts: []string{h}}).Validate(); err == nil {
			t.Errorf("host name %q accepted", h)
		}
	}
	if err := (WebSettings{ExtraHosts: []string{"backup.example.com", "nas", "pbs-1.lan."}}).Validate(); err != nil {
		t.Errorf("good host names refused: %v", err)
	}
	if got := ParseHostList(" Backup.Example.com, nas;nas  proxy "); len(got) != 3 || got[0] != "backup.example.com" || got[2] != "proxy" {
		t.Errorf("ParseHostList %q", got)
	}
	p := WebSettings{PasswordHash: "$argon2id$x"}.Public()
	if p.PasswordHash != "" || !p.PasswordSet {
		t.Errorf("public %+v", p)
	}
}
