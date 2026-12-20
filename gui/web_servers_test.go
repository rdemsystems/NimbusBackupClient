//go:build service

package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/salvanza/salvanza_client/gui/webui"
)

// Every change to a backup server, and every key call that makes or shows a
// key, needs the password typed again from the page; refused, nothing is
// changed and nothing logged as done. Done, it is logged with the server's
// name, address and user, or the key's file, never a password, a token's
// secret or the key.
func TestWebServerAndKeyCalls(t *testing.T) {
	r := newWebRig(t)
	// The new server's key file is one the settings use already (a key file
	// elsewhere: TestWebKeyFilesFromThePage).
	r.a.config = &Config{EncryptionKeyFile: `C:\keys\k.json`, PBSServers: map[string]*PBSServer{
		"pbs1": {ID: "pbs1", Name: "Main", BaseURL: "https://pbs.example:8007", AuthID: "backup@pbs!t", Secret: "stored-token-secret", Datastore: "store"},
	}}
	var done []string
	saved := []any{webAddServer, webUpdateServer, webDeleteServer, webDefaultServer, webPinServer, webKeyCall}
	t.Cleanup(func() {
		webAddServer = saved[0].(func(*App, *PBSServer) error)
		webUpdateServer = saved[1].(func(*App, *PBSServer) error)
		webDeleteServer = saved[2].(func(*App, string) error)
		webDefaultServer = saved[3].(func(*App, string) error)
		webPinServer = saved[4].(func(*App, string, string) error)
		webKeyCall = saved[5].(func(*App, string, []json.RawMessage) (any, error))
	})
	webAddServer = func(_ *App, p *PBSServer) error { done = append(done, "add "+p.ID); return nil }
	webUpdateServer = func(_ *App, p *PBSServer) error { done = append(done, "update "+p.ID); return nil }
	webDeleteServer = func(_ *App, id string) error { done = append(done, "delete "+id); return nil }
	webDefaultServer = func(_ *App, id string) error { done = append(done, "default "+id); return nil }
	webPinServer = func(_ *App, id, fp string) error { done = append(done, "pin "+id); return nil }
	webKeyCall = func(_ *App, name string, _ []json.RawMessage) (any, error) {
		done = append(done, name)
		return map[string]string{"paper": "PAPER-KEY-TEXT"}, nil
	}
	d, err := webui.NewDispatcher(r.a, webServerKeyCalls, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := webServerCalls(r.a, d); err != nil {
		t.Fatal(err)
	}
	fp := strings.Repeat("ab:", 31) + "ab"
	newServer := &PBSServer{ID: "pbs2", Name: "Second", BaseURL: "https://u:urlpass@pbs2.example:8007", AuthID: "root@pam!x",
		Secret: "new-token-secret", Datastore: "ds2", EncryptionKeyFile: `C:\keys\k.json`, EncryptionKeyPassphrase: "key-passphrase"}
	changed := &PBSServer{ID: "pbs1", Name: "Main", BaseURL: "https://pbs.example:8007", AuthID: "backup@pbs!t", Password: "", Datastore: "store2"}
	calls := []struct {
		name, why, event, want string
		args                   []json.RawMessage
	}{
		{"AddPBSServer", webWhyServerAdd, "pbs-server-changed", `server="pbs2"`, args(t, newServer)},
		{"UpdatePBSServer", webWhyServerChange, "pbs-server-changed", `datastore="store2"`, args(t, changed)},
		{"SetDefaultPBSServer", webWhyServerDefault, "pbs-server-changed", `url="https://pbs.example:8007"`, args(t, "pbs1")},
		{"PinPBSServerFingerprint", webWhyServerPin, "pbs-server-changed", `fingerprint="` + fp + `"`, args(t, "pbs1", fp)},
		{"DeletePBSServer", webWhyServerDelete, "pbs-server-changed", `user="backup@pbs!t"`, args(t, "pbs1")},
		{"GenerateEncryptionKeyFile", webWhyKeyGenerate, "encryption-key", `file="/keys/new.json"`, args(t, "/keys/new.json")},
		{"RestrictEncryptionKeyFileAccess", webWhyKeyRestrict, "encryption-key", `file="/keys/k.json"`, args(t, "/keys/k.json")},
		{"EncryptionPaperKey", webWhyKeyPaper, "encryption-key", `file="/keys/k.json"`, args(t, "/keys/k.json")},
	}
	for _, c := range calls {
		before := len(r.logged(c.event))
		if _, err := d.CallAs(r.none, c.name, c.args); !isConfirm(err, c.why) {
			t.Errorf("%s without the password: %v", c.name, err)
		}
		if _, err := d.CallAs(nil, c.name, c.args); err == nil {
			t.Errorf("%s with no caller done", c.name)
		}
		if _, err := d.CallAs(r.wrong, c.name, c.args); err == nil {
			t.Errorf("%s with an incorrect password done", c.name)
		}
		if len(done) != 0 || len(r.logged(c.event)) != before {
			t.Fatalf("%s done or logged without the password: %q", c.name, done)
		}
		if _, err := d.CallAs(r.right, c.name, c.args); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if len(done) != 1 {
			t.Errorf("%s: done %q", c.name, done)
		}
		done = nil
		l := r.logged(c.event)
		if len(l) != before+1 || !strings.Contains(l[len(l)-1], c.want) || !strings.Contains(l[len(l)-1], "mick") {
			t.Errorf("%s: log %q (want %s)", c.name, l, c.want)
		}
	}
	for _, line := range r.lines {
		for _, secret := range []string{"new-token-secret", "stored-token-secret", "urlpass", "key-passphrase", "PAPER-KEY-TEXT", "fake-typed"} {
			if strings.Contains(line, secret) {
				t.Errorf("%s is in the access log: %q", secret, line)
			}
		}
	}
}

// The service's web page has these as CallerFuncs: none of them can be
// called past the password.
func TestWebServerCallsOnTheList(t *testing.T) {
	for _, name := range webServerKeyCalls {
		found := false
		for _, n := range webCallNames {
			found = found || n == name
		}
		if !found {
			t.Errorf("%s is not on the web page's list", name)
		}
	}
}
