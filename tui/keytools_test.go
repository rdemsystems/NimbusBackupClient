package tui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"pbscommon"
)

var (
	_ keyTools = (*serviceBackend)(nil)
	_ keyTools = (*demoBackend)(nil)
)

func TestSaveKeyCopyTo(t *testing.T) {
	d := newDemoBackend()
	kt, ok := keyToolsOf(d)
	if !ok {
		t.Fatal("the demo has no key tools")
	}
	dest := filepath.Join(t.TempDir(), "copy.json")
	fp, err := saveKeyCopyTo(kt, "keys/key.json", dest)
	if err != nil || fp != "ab:12:cd:34:ef:56:78:90" {
		t.Fatalf("copy: %q %v", fp, err)
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(dest); st.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v", st.Mode().Perm())
		}
	}
	if _, err := saveKeyCopyTo(kt, "keys/key.json", dest); err == nil {
		t.Fatal("a copy went over an existing file")
	}
	if _, err := saveKeyCopyTo(kt, "keys/key.json", ""); err == nil {
		t.Fatal("a copy without a path")
	}
}

func TestMasterKeyMakeImportRecover(t *testing.T) {
	if testing.Short() {
		t.Skip("4096 bit key")
	}
	d := newDemoBackend()
	kt, _ := keyToolsOf(d)
	dir := t.TempDir()
	if _, _, err := makeMasterKey(kt, filepath.Join(dir, "missing"), []byte("master-pass")); err == nil {
		t.Fatal("made a key in a folder that is not there")
	}
	priv, info, err := makeMasterKey(kt, dir, []byte("master-pass"))
	if err != nil {
		t.Fatal(err)
	}
	if priv != filepath.Join(dir, "master-private.pem") || !info.Usable || info.Length != 4096 || !strings.HasPrefix(info.Path, "keys/master-public-") {
		t.Fatalf("made %s %+v", priv, info)
	}
	if got, _ := kt.MasterKeyInfo(info.Path); got.Fingerprint != info.Fingerprint {
		t.Fatalf("stored info %+v", got)
	}
	if _, _, err := makeMasterKey(kt, dir, []byte("master-pass")); err == nil {
		t.Fatal("an existing master key was overwritten")
	}
	if _, err := importMasterKeyFile(kt, priv); err == nil {
		t.Fatal("the private half was taken as a public key")
	}
	again, err := importMasterKeyFile(kt, filepath.Join(dir, "master-public.pem"))
	if err != nil || again.Fingerprint != info.Fingerprint {
		t.Fatalf("import: %+v %v", again, err)
	}

	// A key copy made with the public half is recovered into the keys folder.
	raw, _ := pbscommon.GenerateEncryptionKey()
	crypt, _ := pbscommon.NewCryptConfig(raw)
	pub, _ := os.ReadFile(filepath.Join(dir, "master-public.pem"))
	blob, err := pbscommon.MasterKeyCopy(pub, crypt, "")
	if err != nil {
		t.Fatal(err)
	}
	cp := filepath.Join(dir, "rsa-encrypted.key")
	_ = os.WriteFile(cp, blob, 0o600)
	if _, err := recoverKeyWith(d, kt, "", priv, "wrong-pass", cp, nil); err == nil {
		t.Fatal("a wrong master passphrase worked")
	}
	k, err := recoverKeyWith(d, kt, "", priv, "master-pass", cp, nil)
	if err != nil || !strings.HasPrefix(k.Path, "keys/encryption-key-") || k.Fingerprint == "" {
		t.Fatalf("recovered %+v %v", k, err)
	}
	// Twice: a second name, never over the first.
	k2, err := recoverKeyWith(d, kt, "", priv, "master-pass", cp, nil)
	if err != nil || k2.Path == k.Path {
		t.Fatalf("again %+v %v", k2, err)
	}
}

func TestKeyCopySnapshotsOf(t *testing.T) {
	m := func(id string, at int64, files ...string) pbscommon.BackupManifest {
		b := pbscommon.BackupManifest{BackupType: "host", BackupID: id, BackupTime: at}
		for _, f := range files {
			b.Files = append(b.Files, pbscommon.File{Filename: f})
		}
		return b
	}
	got := keyCopySnapshotsOf([]pbscommon.BackupManifest{
		m("a", 100, "x.pxar.didx"),
		m("b", 200, "x.pxar.didx", pbscommon.EncryptedKeyBlobName),
		m("c", 300, "y.pxar.didx", pbscommon.EncryptedKeyBlobName),
	})
	if len(got) != 2 || got[0].BackupID != "c" || !got[1].Time.Equal(time.Unix(200, 0)) {
		t.Fatalf("%+v", got)
	}
}

func TestDemoChangeKeyPassphrase(t *testing.T) {
	d := newDemoBackend()
	if _, err := d.ChangeKeyPassphrase("keys/key.json", "wrong", "new-pass"); err == nil {
		t.Fatal("a wrong passphrase worked")
	}
	if _, err := d.ChangeKeyPassphrase("keys/key.json", "demo-pass", "new-pass"); err != nil {
		t.Fatal(err)
	}
}

func TestKeyToolsSaveACopyOnScreen(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "usb-copy.json")
	h := newHarness(t, 140, 44)
	h.typ('5')
	h.waitFor("Main PBS")
	h.key(tcell.KeyEnter, 0)
	h.waitFor("Edit server")
	h.key(tcell.KeyPgDn, 0)
	h.key(tcell.KeyPgDn, 0)
	h.waitFor("Master public key")
	// six fields, then Back, Generate key, Import key file, Inspect, Restrict access, Key tools
	for i := 0; i < 11; i++ {
		h.key(tcell.KeyTab, 0)
	}
	h.key(tcell.KeyEnter, 0)
	h.waitFor("Recover a lost key with the master key")
	h.typ('1')
	h.waitFor("Save the copy as")
	h.key(tcell.KeyCtrlU, 0) // clear the suggested path
	h.typeText(dest)
	h.key(tcell.KeyTab, 0) // Save
	h.key(tcell.KeyEnter, 0)
	h.waitFor("A copy of the key was saved")
	if _, err := os.Stat(dest); err != nil {
		t.Fatalf("no copy: %v", err)
	}
}

func TestCryptModeOption(t *testing.T) {
	if cryptModeOption("") != 0 || cryptModeOption("sign-only") != 1 || cryptModeOption("x") != 0 {
		t.Fatal("crypt mode options")
	}
}
