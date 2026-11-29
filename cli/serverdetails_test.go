package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testDetails() serverDetails {
	return serverDetails{
		Server: "https://pbs.example.com:8007", Username: "backup@pbs", Datastore: "store1/office",
		Fingerprint: "AA:BB:CC", Password: "s3cret pass",
	}
}

// A protected file opens with its password and gives back every value; the
// password, the server and the user name are nowhere in it as text.
func TestServerDetailsProtectedRoundTrip(t *testing.T) {
	d := testDetails()
	b, err := sealDetails(d, "file pass")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{d.Password, d.Server, d.Username, d.Datastore} {
		if bytes.Contains(b, []byte(s)) {
			t.Errorf("the protected file shows %q", s)
		}
	}
	got, err := openDetails(b, "file pass")
	if err != nil {
		t.Fatal(err)
	}
	if *got != d {
		t.Errorf("got %+v, want %+v", *got, d)
	}
}

func TestServerDetailsWrongPassword(t *testing.T) {
	b, _ := sealDetails(testDetails(), "file pass")
	if _, err := openDetails(b, "File pass"); err != errWrongPassword {
		t.Errorf("a wrong password gave %v", err)
	}
	if _, err := openDetails(b, ""); err != errNeedsPassword {
		t.Errorf("no password gave %v", err)
	}
}

// A changed byte anywhere in the encrypted part, or plain values added
// beside it, never pass as the details.
func TestServerDetailsTampered(t *testing.T) {
	b, _ := sealDetails(testDetails(), "file pass")
	var f map[string]any
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	data := []byte(f["data"].(string))
	data[10] ^= 1
	f["data"] = string(data)
	bad, _ := json.Marshal(f)
	if _, err := openDetails(bad, "file pass"); err == nil {
		t.Error("a changed file opened")
	}
	var g map[string]any
	_ = json.Unmarshal(b, &g)
	g["server"] = "https://evil.example.com:8007"
	added, _ := json.Marshal(g)
	got, err := openDetails(added, "file pass")
	if err != nil || got.Server != testDetails().Server {
		t.Errorf("a plain server beside the protected details was used: %+v %v", got, err)
	}
	// A file asking for far too much memory is refused before scrypt runs.
	var h map[string]any
	_ = json.Unmarshal(b, &h)
	h["kdf"].(map[string]any)["n"] = 1 << 30
	huge, _ := json.Marshal(h)
	if _, err := openDetails(huge, "file pass"); err == nil {
		t.Error("an over-large scrypt cost was accepted")
	}
}

// Without a file password the file is plain JSON, and holds the server
// password only when it was given to save.
func TestServerDetailsUnprotected(t *testing.T) {
	d := testDetails()
	d.Password = ""
	b, err := sealDetails(d, "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"password"`) || strings.Contains(string(b), `"protected": true`) {
		t.Errorf("unprotected file without a password: %s", b)
	}
	got, err := openDetails(b, "")
	if err != nil || *got != d {
		t.Errorf("got %+v %v", got, err)
	}
	// A file password given for a plain file does no harm.
	if got, err := openDetails(b, "anything"); err != nil || *got != d {
		t.Errorf("plain file with a password: %+v %v", got, err)
	}
}

func TestServerDetailsCheck(t *testing.T) {
	for name, change := range map[string]func(*serverDetails){
		"http":         func(d *serverDetails) { d.Server = "http://pbs:8007" },
		"no realm":     func(d *serverDetails) { d.Username = "backup" },
		"no datastore": func(d *serverDetails) { d.Datastore = "" },
		"slash":        func(d *serverDetails) { d.Datastore = "/ns" },
		"tab":          func(d *serverDetails) { d.Password = "a\tb" },
		"newline":      func(d *serverDetails) { d.Username = "a@pbs\nx" },
	} {
		d := testDetails()
		change(&d)
		if _, err := sealDetails(d, ""); err == nil {
			t.Errorf("%s: saved", name)
		}
	}
	if _, err := openDetails([]byte(`{"format":"other"}`), ""); err == nil {
		t.Error("another file was taken for a server details file")
	}
	if _, err := openDetails([]byte(`{"format":"salvanza-server-details","version":9}`), ""); err == nil {
		t.Error("a later version was read")
	}
}

// The subcommand: save through the environment, info, then load as the
// wizards do, with its exit codes.
func TestServerDetailsCommand(t *testing.T) {
	file := filepath.Join(t.TempDir(), "salvanza-server.json")
	env := map[string]string{
		"SALVANZA_SERVER_URL": "https://pbs.example.com:8007", "SALVANZA_SERVER_USER": "backup@pbs",
		"SALVANZA_SERVER_DATASTORE": "store1", "SALVANZA_SERVER_FINGERPRINT": "AA:BB",
		"SALVANZA_SERVER_PASSWORD": "pw", "SALVANZA_FILE_PASSWORD": "fp",
	}
	getenv := func(k string) string { return env[k] }
	var out, errb bytes.Buffer
	if rc := runServerDetails([]string{"save", "-file", file}, getenv, &out, &errb); rc != 0 {
		t.Fatalf("save: %d %s", rc, errb.String())
	}
	if rc := runServerDetails([]string{"info", "-file", file}, getenv, &out, &errb); rc != 0 || out.String() != "protected\n" {
		t.Fatalf("info: %d %q", rc, out.String())
	}
	out.Reset()
	if rc := runServerDetails([]string{"load", "-file", file}, getenv, &out, &errb); rc != 0 {
		t.Fatalf("load: %d %s", rc, errb.String())
	}
	want := "server\thttps://pbs.example.com:8007\nusername\tbackup@pbs\ndatastore\tstore1\nfingerprint\tAA:BB\npassword\tpw\n"
	if out.String() != want {
		t.Errorf("load printed %q", out.String())
	}
	env["SALVANZA_FILE_PASSWORD"] = "wrong"
	if rc := runServerDetails([]string{"load", "-file", file}, getenv, &out, &errb); rc != detailsExitWrongPassword {
		t.Errorf("wrong password: exit %d", rc)
	}
	env["SALVANZA_FILE_PASSWORD"] = ""
	if rc := runServerDetails([]string{"load", "-file", file}, getenv, &out, &errb); rc != detailsExitNeedsPassword {
		t.Errorf("no password: exit %d", rc)
	}
	if rc := runServerDetails([]string{"load", "-file", filepath.Join(t.TempDir(), "none.json")}, getenv, &out, &errb); rc != detailsExitError {
		t.Errorf("missing file: exit %d", rc)
	}
	if rc := runServerDetails([]string{"load", "-file", file, "extra"}, getenv, &out, &errb); rc != detailsExitError {
		t.Errorf("stray argument: exit %d", rc)
	}
	// No temporary file is left beside it.
	entries, _ := os.ReadDir(filepath.Dir(file))
	if len(entries) != 1 {
		t.Errorf("files beside the saved one: %v", entries)
	}
}
