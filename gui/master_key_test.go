package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"pbscommon"
)

// keyTestHome points the app's settings folder at a temporary home.
func keyTestHome(t *testing.T) string {
	t.Helper()
	if serviceBuild {
		t.Skip("the service keeps its settings in ProgramData")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

func TestValidateKeyOptions(t *testing.T) {
	dir := t.TempDir()
	key := writeKeyFile(t, dir, "key.json")
	rk, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKIXPublicKey(&rk.PublicKey)
	pub := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	pubPath := filepath.Join(dir, "master-public.pem")
	if err := os.WriteFile(pubPath, pub, 0o644); err != nil {
		t.Fatal(err)
	}
	junk := filepath.Join(dir, "junk.pem")
	_ = os.WriteFile(junk, []byte("not a key"), 0o644)
	cases := []struct {
		name, key, mode, pub string
		ok                   bool
	}{
		{"nothing", "", "", "", true},
		{"encrypt", key, "", "", true},
		{"encrypt said", key, "encrypt", "", true},
		{"sign-only", key, "sign-only", "", true},
		{"sign-only without a key", "", "sign-only", "", false},
		{"unknown mode", key, "sign", "", false},
		{"none is not a server choice", key, "none", "", false},
		{"master key", key, "", pubPath, true},
		{"master key with sign-only", key, "sign-only", pubPath, true},
		{"master key without a key", "", "", pubPath, false},
		{"master key missing", key, "", filepath.Join(dir, "gone.pem"), false},
		{"master key broken", key, "", junk, false},
	}
	for _, c := range cases {
		err := validateKeyOptions(c.key, c.mode, c.pub)
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	// The server's own check runs it.
	s := &PBSServer{ID: "p", Name: "p", BaseURL: "https://pbs.example.com:8007", AuthID: "a@pbs!t", Secret: "s", Datastore: "d", CryptMode: "sign-only"}
	if err := s.Validate(); err == nil {
		t.Fatal("a sign-only server without a key was valid")
	}
}

func TestPBSServerCarriesKeyOptions(t *testing.T) {
	s := &PBSServer{ID: "p", Name: "p", BaseURL: "https://pbs.example.com:8007", EncryptionKeyFile: "/k.json", CryptMode: "sign-only", MasterPubkeyFile: "/m.pem"}
	if c := s.ToConfig(); c.CryptMode != "sign-only" || c.MasterPubkeyFile != "/m.pem" {
		t.Fatalf("ToConfig: %q %q", c.CryptMode, c.MasterPubkeyFile)
	}
	cfg := &Config{PBSServers: map[string]*PBSServer{"p": s}, DefaultPBSID: "p"}
	if c := cfg.EffectivePBS(); c.CryptMode != "sign-only" || c.MasterPubkeyFile != "/m.pem" {
		t.Fatalf("EffectivePBS: %q %q", c.CryptMode, c.MasterPubkeyFile)
	}
	if san := s.sanitized(); san.CryptMode != "sign-only" || san.MasterPubkeyFile != "/m.pem" {
		t.Fatal("the window must see the key options")
	}
}

func TestMasterKeyPairImportAndRecover(t *testing.T) {
	if testing.Short() {
		t.Skip("4096 bit key")
	}
	home := keyTestHome(t)
	a := &App{config: &Config{}}
	dir := filepath.Join(home, "usb")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := a.CreateMasterKeyPair(dir, "1234"); err == nil {
		t.Fatal("a short master passphrase was taken")
	}
	res, err := a.CreateMasterKeyPair(dir, "master-pass")
	if err != nil {
		t.Fatal(err)
	}
	if res.PrivatePath != filepath.Join(dir, "master-private.pem") || res.PublicPath != filepath.Join(dir, "master-public.pem") {
		t.Fatalf("paths %+v", res)
	}
	keys := filepath.Join(home, ".salvanza", "keys")
	if filepath.Dir(res.Imported.Path) != keys || !res.Imported.Usable || res.Imported.Length != 4096 || res.Imported.Fingerprint == "" {
		t.Fatalf("imported %+v", res.Imported)
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(res.PrivatePath); st.Mode().Perm() != 0o600 {
			t.Fatalf("private key mode %v", st.Mode().Perm())
		}
	}
	// The private half never goes into the keys folder.
	entries, _ := os.ReadDir(keys)
	for _, e := range entries {
		b, _ := os.ReadFile(filepath.Join(keys, e.Name()))
		if strings.Contains(string(b), "PRIVATE KEY") {
			t.Fatalf("%s in the keys folder holds a private key", e.Name())
		}
	}
	if _, err := a.CreateMasterKeyPair(dir, "master-pass"); err == nil {
		t.Fatal("an existing master key was overwritten")
	}

	// Importing the same public key again finds the copy; the private key is refused.
	again, err := a.ImportMasterPublicKey(res.PublicPath)
	if err != nil || again.Path != res.Imported.Path || again.Fingerprint != res.Imported.Fingerprint {
		t.Fatalf("import again: %+v %v", again, err)
	}
	if _, err := a.ImportMasterPublicKey(res.PrivatePath); err == nil || !strings.Contains(err.Error(), "PRIVATE") {
		t.Fatalf("a private key was imported as the public one: %v", err)
	}
	if info := a.InspectMasterPublicKey(res.Imported.Path); !info.Usable || info.Fingerprint != res.Imported.Fingerprint {
		t.Fatalf("inspect %+v", info)
	}
	if info := a.InspectMasterPublicKey(filepath.Join(dir, "gone.pem")); info.Usable {
		t.Fatal("a missing file was usable")
	}

	// A key copy made with the public half is recovered with the private half.
	raw, _ := pbscommon.GenerateEncryptionKey()
	crypt, _ := pbscommon.NewCryptConfig(raw)
	pub, _ := os.ReadFile(res.PublicPath)
	blob, err := pbscommon.MasterKeyCopy(pub, crypt, "2023-04-05T06:07:08Z")
	if err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(home, "rsa-encrypted.key")
	if err := os.WriteFile(copyPath, blob, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.RecoverKeyWithMasterKey(RecoverKeyRequest{PrivateKeyFile: res.PrivatePath, MasterPassphrase: "wrong-pass", KeyCopyFile: copyPath}); err == nil {
		t.Fatal("a wrong master passphrase recovered the key")
	}
	if _, err := a.RecoverKeyWithMasterKey(RecoverKeyRequest{PrivateKeyFile: res.PrivatePath, MasterPassphrase: "master-pass"}); err == nil {
		t.Fatal("recovered without a key copy or a snapshot")
	}
	got, err := a.RecoverKeyWithMasterKey(RecoverKeyRequest{PrivateKeyFile: res.PrivatePath, MasterPassphrase: "master-pass", KeyCopyFile: copyPath})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Info.Usable || got.Info.Fingerprint != crypt.Fingerprint() || got.Info.PassphraseProtected || filepath.Dir(got.Info.Path) != keys {
		t.Fatalf("recovered %+v", got.Info)
	}
	if kc, _ := pbscommon.LoadKeyConfig(got.Info.Path); kc == nil || kc.Created != "2023-04-05T06:07:08Z" {
		t.Fatalf("the creation time was not kept: %+v", kc)
	}
	// Recovering it twice finds the same file.
	twice, err := a.RecoverKeyWithMasterKey(RecoverKeyRequest{PrivateKeyFile: res.PrivatePath, MasterPassphrase: "master-pass", KeyCopyFile: copyPath})
	if err != nil || twice.Info.Path != got.Info.Path || !twice.AlreadyThere {
		t.Fatalf("twice: %+v %v", twice, err)
	}
}

func TestChangeEncryptionKeyPassphraseReplacesStored(t *testing.T) {
	home := keyTestHome(t)
	raw, _ := pbscommon.GenerateEncryptionKey()
	want, _ := pbscommon.NewCryptConfig(raw)
	path := filepath.Join(home, "key.json")
	cfg, _ := pbscommon.NewKeyConfig(raw, "scrypt", []byte("old-pass"), "", "")
	if err := cfg.Store(path, false); err != nil {
		t.Fatal(err)
	}
	other := writeKeyFile(t, home, "other.json")
	a := &App{config: &Config{PBSServers: map[string]*PBSServer{
		"p": {ID: "p", EncryptionKeyFile: path, EncryptionKeyPassphrase: "old-pass"},
		"q": {ID: "q", EncryptionKeyFile: path},
		"r": {ID: "r", EncryptionKeyFile: other, EncryptionKeyPassphrase: "keep-me"},
	}}}
	if _, err := a.ChangeEncryptionKeyPassphrase(path, "wrong-pass", "new-pass"); err == nil {
		t.Fatal("a wrong passphrase changed it")
	}
	info, err := a.ChangeEncryptionKeyPassphrase(path, "old-pass", "new-pass")
	if err != nil {
		t.Fatal(err)
	}
	if !info.Usable || !info.PassphraseProtected || info.Fingerprint != want.Fingerprint() {
		t.Fatalf("after: %+v", info)
	}
	s := a.config.PBSServers
	if s["p"].EncryptionKeyPassphrase != "new-pass" || s["q"].EncryptionKeyPassphrase != "" || s["r"].EncryptionKeyPassphrase != "keep-me" {
		t.Fatalf("stored passphrases: %q %q %q", s["p"].EncryptionKeyPassphrase, s["q"].EncryptionKeyPassphrase, s["r"].EncryptionKeyPassphrase)
	}
	if err := verifyKeyPassphrase(path, "new-pass"); err != nil {
		t.Fatalf("the new passphrase: %v", err)
	}
	if _, err := a.ChangeEncryptionKeyPassphrase(other, "", "new-pass"); err == nil {
		t.Fatal("a passphrase was added to a key without one")
	}
}

func TestKeyCopySnapshots(t *testing.T) {
	m := func(id string, at int64, files ...string) pbscommon.BackupManifest {
		b := pbscommon.BackupManifest{BackupType: "host", BackupID: id, BackupTime: at}
		for _, f := range files {
			b.Files = append(b.Files, pbscommon.File{Filename: f})
		}
		return b
	}
	got := keyCopySnapshots([]pbscommon.BackupManifest{
		m("a", 100, "x.pxar.didx", "index.json.blob"),
		m("b", 200, "x.pxar.didx", pbscommon.EncryptedKeyBlobName),
		m("c", 300, pbscommon.EncryptedKeyBlobName),
	})
	if len(got) != 2 || got[0].BackupID != "c" || got[1].BackupID != "b" || got[1].Unix != 200 {
		t.Fatalf("%+v", got)
	}
}
