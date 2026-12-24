//go:build service

package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/salvanza/salvanza_client/gui/webui"
	"pbscommon"
)

func masterKeyDispatcher(t *testing.T, r *webRig) *webui.Dispatcher {
	t.Helper()
	special := map[string]webui.CallFunc{}
	for _, name := range webOnlyCalls {
		special[name] = func([]json.RawMessage) (any, error) { return nil, errWebOnlyCaller }
	}
	names := append([]string{"RecoverKeyWithMasterKey", "ChangeEncryptionKeyPassphrase", "ListKeyCopySnapshots"}, webOnlyCalls...)
	d, err := webui.NewDispatcher(r.a, names, special)
	if err != nil {
		t.Fatal(err)
	}
	if err := webMasterKeyCalls(r.a, d); err != nil {
		t.Fatal(err)
	}
	return d
}

// A master key made from the page: the passphrase rule first, then the
// password again; the private half goes back to the page only, never to a
// file on this computer, and the access log has the fingerprint, never the
// key or the passphrase.
func TestWebCreateMasterKey(t *testing.T) {
	r := newWebRig(t)
	d := masterKeyDispatcher(t, r)
	saved := webGenerateMasterKey
	t.Cleanup(func() { webGenerateMasterKey = saved })
	made := 0
	webGenerateMasterKey = func(pass []byte) ([]byte, []byte, error) {
		made++
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			return nil, nil, err
		}
		der, _ := x509.MarshalPKIXPublicKey(&k.PublicKey)
		pub := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
		return pub, []byte("-----BEGIN ENCRYPTED PRIVATE KEY-----\nfake for " + string(pass) + "\n-----END ENCRYPTED PRIVATE KEY-----\n"), nil
	}
	const pass = "copper lantern river moss"

	if _, err := d.CallAs(r.right, "CreateMasterKeyForWeb", args(t, "short1!A")); err == nil || r.checks != 0 {
		t.Fatalf("a passphrase under the rule: %v, password asked %d", err, r.checks)
	}
	if _, err := d.CallAs(r.none, "CreateMasterKeyForWeb", args(t, pass)); !isConfirm(err, webWhyMasterCreate) {
		t.Fatalf("without the password: %v", err)
	}
	if _, err := d.CallAs(r.wrong, "CreateMasterKeyForWeb", args(t, pass)); err == nil {
		t.Fatal("made with the password refused")
	}
	if made != 0 {
		t.Fatal("a key was made before the password")
	}
	out, err := d.CallAs(r.right, "CreateMasterKeyForWeb", args(t, pass))
	if err != nil {
		t.Fatal(err)
	}
	dl, ok := out.(webMasterKeyDownload)
	if !ok || !strings.HasPrefix(dl.Name, "master-private-") || !strings.HasSuffix(dl.Name, ".pem") || !strings.Contains(string(dl.Data), "fake for "+pass) {
		t.Fatalf("download %#v", out)
	}
	if !dl.Imported.Usable || dl.Imported.Fingerprint == "" || filepath.Base(filepath.Dir(dl.Imported.Path)) != "keys" {
		t.Fatalf("public half %+v", dl.Imported)
	}
	// No private half anywhere under the settings folder or the test's own.
	for _, root := range []string{filepath.Dir(filepath.Dir(dl.Imported.Path)), r.dir} {
		_ = filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return nil
			}
			if b, _ := os.ReadFile(p); strings.Contains(string(b), "PRIVATE KEY") {
				t.Errorf("%s holds a private key", p)
			}
			return nil
		})
	}
	l := r.logged(webui.EventKeyChanged)
	if len(l) != 1 || !strings.Contains(l[0], dl.Imported.Fingerprint) {
		t.Fatalf("log %q", l)
	}
	for _, line := range r.lines {
		if strings.Contains(line, pass) || strings.Contains(line, "PRIVATE") {
			t.Fatalf("the access log has the key or passphrase: %q", line)
		}
	}
}

// A key recovered from the page: the master private key and the key copy
// are files of this computer, picked on the page (one on a share, or not a
// plain file, is refused before the password); then as the app.
func TestWebRecoverKeyWithMasterKey(t *testing.T) {
	if testing.Short() {
		t.Skip("4096 bit key")
	}
	r := newWebRig(t)
	d := masterKeyDispatcher(t, r)
	const pass = "copper lantern river moss"
	pub, priv, _, err := pbscommon.GenerateMasterKey([]byte(pass))
	if err != nil {
		t.Fatal(err)
	}
	privPath := filepath.Join(r.dir, "master-private.pem")
	if err := os.WriteFile(privPath, priv, 0o600); err != nil {
		t.Fatal(err)
	}
	raw, _ := pbscommon.GenerateEncryptionKey()
	crypt, _ := pbscommon.NewCryptConfig(raw)
	blob, err := pbscommon.MasterKeyCopy(pub, crypt, "2023-04-05T06:07:08Z")
	if err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(r.dir, "rsa-encrypted.key")
	if err := os.WriteFile(copyPath, blob, 0o600); err != nil {
		t.Fatal(err)
	}
	req := func(p, c string) RecoverKeyRequest {
		return RecoverKeyRequest{PrivateKeyFile: p, MasterPassphrase: pass, KeyCopyFile: c}
	}
	for _, bad := range []RecoverKeyRequest{
		req(r.dir, copyPath), req(filepath.Join(r.dir, "gone.pem"), copyPath), req(" ", copyPath),
		req(privPath, r.dir), req(privPath, filepath.Join(r.dir, "gone.key")),
	} {
		if _, err := d.CallAs(r.right, "RecoverKeyWithMasterKey", args(t, bad)); err == nil {
			t.Fatalf("%+v went ahead", bad)
		}
	}
	if r.checks != 0 {
		t.Fatalf("the password was asked for files refused (%d)", r.checks)
	}
	if _, err := d.CallAs(r.none, "RecoverKeyWithMasterKey", args(t, req(privPath, copyPath))); !isConfirm(err, webWhyMasterRecover) {
		t.Fatalf("without the password: %v", err)
	}
	out, err := d.CallAs(r.right, "RecoverKeyWithMasterKey", args(t, req(privPath, copyPath)))
	if err != nil {
		t.Fatal(err)
	}
	res, ok := out.(ImportedKeyResult)
	if !ok || res.Info.Fingerprint != crypt.Fingerprint() || !res.Info.Usable {
		t.Fatalf("recovered %#v", out)
	}
	l := r.logged(webui.EventKeyChanged)
	if len(l) != 1 || !strings.Contains(l[0], crypt.Fingerprint()) || !strings.Contains(l[0], "recovered") {
		t.Fatalf("log %q", l)
	}
	for _, line := range r.lines {
		if strings.Contains(line, pass) {
			t.Fatalf("the passphrase is in the access log: %q", line)
		}
	}

	// A large file picked by mistake is refused before the password, and is
	// not read whole.
	big := filepath.Join(r.dir, "big.pem")
	if err := os.WriteFile(big, append(append([]byte(nil), priv...), make([]byte, masterKeyMaxFile)...), 0o600); err != nil {
		t.Fatal(err)
	}
	asked := r.checks
	for _, bad := range []RecoverKeyRequest{req(big, copyPath), req(privPath, big)} {
		if _, err := d.CallAs(r.right, "RecoverKeyWithMasterKey", args(t, bad)); err == nil || !strings.Contains(err.Error(), "too large") {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
	if r.checks != asked {
		t.Fatalf("the password was asked for a file too large (%d)", r.checks-asked)
	}
	if _, err := r.a.RecoverKeyWithMasterKey(req(big, copyPath)); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("the app read a file too large: %v", err)
	}
}

// The three calls are for administrators only: anyone else is refused before
// the password is asked or anything is made, read or changed.
func TestWebMasterKeyCallsAdminOnly(t *testing.T) {
	r := newWebRig(t)
	d := masterKeyDispatcher(t, r)
	saved, savedKey := webGenerateMasterKey, webKeyCall
	t.Cleanup(func() { webGenerateMasterKey, webKeyCall = saved, savedKey })
	made := 0
	webGenerateMasterKey = func([]byte) ([]byte, []byte, error) { made++; return nil, nil, nil }
	webKeyCall = func(*App, string, []json.RawMessage) (any, error) { made++; return EncryptionKeyInfo{}, nil }
	user := webui.NewCaller("standard", "10.0.0.8", func() (string, error) { r.checks++; return "fake-typed", nil }, webui.NewAccessLog(func(l string) { r.lines = append(r.lines, l) }))
	user.Admin = false
	dir, err := getConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(dir, "keys", "k.json")
	for name, a := range map[string][]json.RawMessage{
		"CreateMasterKeyForWeb":         args(t, "copper lantern river moss"),
		"RecoverKeyWithMasterKey":       args(t, RecoverKeyRequest{PrivateKeyFile: filepath.Join(r.dir, "m.pem"), MasterPassphrase: "x", KeyCopyFile: filepath.Join(r.dir, "c.key")}),
		"ChangeEncryptionKeyPassphrase": args(t, key, "old-pass", "new-pass-long"),
	} {
		_, err := d.CallAs(user, name, a)
		if err == nil || err.Error() != errWebAdminSignIn.Error() {
			t.Errorf("%s for a standard user: %v", name, err)
		}
	}
	if r.checks != 0 || made != 0 {
		t.Fatalf("password asked %d, work done %d for a standard user", r.checks, made)
	}
}

// Changing a key's passphrase from the page asks for the password again, and
// is logged with the file.
func TestWebChangeKeyPassphraseAsks(t *testing.T) {
	r := newWebRig(t)
	d := masterKeyDispatcher(t, r)
	saved := webKeyCall
	t.Cleanup(func() { webKeyCall = saved })
	called := 0
	webKeyCall = func(_ *App, name string, a []json.RawMessage) (any, error) {
		called++
		return EncryptionKeyInfo{Path: "k.json", Fingerprint: "cc:dd"}, nil
	}
	dir, err := getConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(dir, "keys", "k.json")
	if err := os.MkdirAll(filepath.Dir(key), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A key outside the service's folder, or no new passphrase: refused
	// before the password is asked.
	for _, bad := range [][]json.RawMessage{
		args(t, filepath.Join(r.dir, "k.json"), "old-pass", "new-pass-long"),
		args(t, key, "old-pass", ""),
	} {
		if _, err := d.CallAs(r.right, "ChangeEncryptionKeyPassphrase", bad); err == nil || isConfirm(err, webWhyKeyPassphrase) {
			t.Fatalf("went ahead: %v", err)
		}
	}
	if r.checks != 0 || called != 0 {
		t.Fatalf("asked %d, called %d for calls refused", r.checks, called)
	}
	a := args(t, key, "old-pass", "new-pass-long")
	if _, err := d.CallAs(r.none, "ChangeEncryptionKeyPassphrase", a); !isConfirm(err, webWhyKeyPassphrase) || called != 0 {
		t.Fatalf("without the password: %v, called %d", err, called)
	}
	if _, err := d.CallAs(r.right, "ChangeEncryptionKeyPassphrase", a); err != nil || called != 1 {
		t.Fatalf("with it: %v, called %d", err, called)
	}
	l := r.logged(webui.EventKeyChanged)
	if len(l) != 1 || !strings.Contains(l[0], "k.json") || !strings.Contains(l[0], "cc:dd") || strings.Contains(l[0], "new-pass-long") {
		t.Fatalf("log %q", l)
	}
}
