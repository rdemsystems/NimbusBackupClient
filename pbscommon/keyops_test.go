package pbscommon

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"testing"
)

// testMasterPair is a small (2048 bit) master key pair in the PEM forms
// create-master-key writes, for tests that need no 4096 bit key.
func testMasterPair(t *testing.T, pass string) (pubPEM, privPEM []byte) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pubDER, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	privDER, _ := x509.MarshalPKCS8PrivateKey(key)
	enc, err := encryptPKCS8(privDER, []byte(pass))
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER}),
		pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: enc})
}

func testCrypt(t *testing.T) *CryptConfig {
	t.Helper()
	raw, _ := GenerateEncryptionKey()
	c, err := NewCryptConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestBackupKeysForModes(t *testing.T) {
	key := testCrypt(t)
	pub, priv := testMasterPair(t, "master-pass")

	k, err := BackupKeysFor(key, "", nil, "")
	if err != nil || k.Crypt != key || k.SignKey != nil || k.RSAEncryptedKey != nil {
		t.Fatalf("default with a key: %+v %v", k, err)
	}
	k, err = BackupKeysFor(key, CryptModeEncrypt, nil, "")
	if err != nil || k.Crypt != key || k.SignKey != nil {
		t.Fatalf("encrypt: %+v %v", k, err)
	}
	k, err = BackupKeysFor(key, CryptModeSignOnly, nil, "")
	if err != nil || k.Crypt != nil || k.SignKey != key {
		t.Fatalf("sign-only: %+v %v", k, err)
	}
	k, err = BackupKeysFor(key, CryptModeNone, nil, "")
	if err != nil || k.Crypt != nil || k.SignKey != nil {
		t.Fatalf("none: %+v %v", k, err)
	}
	k, err = BackupKeysFor(nil, "", nil, "")
	if err != nil || k.Crypt != nil || k.SignKey != nil {
		t.Fatalf("no key: %+v %v", k, err)
	}
	for _, mode := range []string{CryptModeEncrypt, CryptModeSignOnly} {
		if _, err := BackupKeysFor(nil, mode, nil, ""); !errors.Is(err, ErrCryptModeNeedsKey) {
			t.Fatalf("%s without a key: %v", mode, err)
		}
	}
	if _, err := BackupKeysFor(key, "sign", nil, ""); err == nil {
		t.Fatal("an unknown mode was taken")
	}
	if _, err := BackupKeysFor(key, CryptModeNone, pub, ""); !errors.Is(err, ErrMasterKeyNeedsKey) {
		t.Fatalf("none with a master key: %v", err)
	}
	if _, err := BackupKeysFor(nil, "", pub, ""); !errors.Is(err, ErrMasterKeyNeedsKey) {
		t.Fatalf("no key with a master key: %v", err)
	}
	if _, err := BackupKeysFor(key, "", []byte("not a key"), ""); err == nil {
		t.Fatal("a broken master public key was taken")
	}

	// Both modes with a master key: the copy reads back as the same key.
	for _, mode := range []string{"", CryptModeSignOnly} {
		k, err := BackupKeysFor(key, mode, pub, "2022-02-03T04:05:06Z")
		if err != nil || len(k.RSAEncryptedKey) != 256 {
			t.Fatalf("%q with a master key: %v (%d bytes)", mode, err, len(k.RSAEncryptedKey))
		}
		cfg, got, err := RecoverKeyWithMasterKey(priv, []byte("master-pass"), k.RSAEncryptedKey)
		if err != nil || got.Fingerprint() != key.Fingerprint() || cfg.Created != "2022-02-03T04:05:06Z" || cfg.KDF != nil {
			t.Fatalf("%q: recovered %v, %v", mode, got, err)
		}
	}
}

func TestRecoverKeyWithMasterKeyRefusals(t *testing.T) {
	key := testCrypt(t)
	pub, priv := testMasterPair(t, "master-pass")
	otherPub, _ := testMasterPair(t, "other-pass")
	blob, err := MasterKeyCopy(pub, key, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := RecoverKeyWithMasterKey(priv, []byte("wrong-pass"), blob); err == nil {
		t.Fatal("a wrong master password worked")
	}
	other, err := MasterKeyCopy(otherPub, key, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := RecoverKeyWithMasterKey(priv, []byte("master-pass"), other); err == nil {
		t.Fatal("a copy made for another master key was read")
	}
	if _, _, err := RecoverKeyWithMasterKey(pub, []byte("master-pass"), blob); err == nil {
		t.Fatal("a public key was taken as the private key")
	}
}

func TestMasterPublicKeyFingerprint(t *testing.T) {
	pub, _ := testMasterPair(t, "master-pass")
	fp, err := MasterPublicKeyFingerprint(pub)
	if err != nil || !regexp.MustCompile(`^([0-9a-f]{2}:){7}[0-9a-f]{2}$`).MatchString(fp) {
		t.Fatalf("fingerprint %q, %v", fp, err)
	}
	again, _ := MasterPublicKeyFingerprint(pub)
	other, _ := testMasterPair(t, "x-pass")
	otherFP, _ := MasterPublicKeyFingerprint(other)
	if again != fp || otherFP == fp {
		t.Fatalf("fingerprints %s %s %s", fp, again, otherFP)
	}
	if _, err := MasterPublicKeyFingerprint([]byte("junk")); err == nil {
		t.Fatal("junk had a fingerprint")
	}
}

func TestStoreMasterKeyPair(t *testing.T) {
	dir := t.TempDir()
	pubPath, privPath := filepath.Join(dir, "master-public.pem"), filepath.Join(dir, "master-private.pem")
	if err := StoreMasterKeyPair(pubPath, privPath, []byte("PUB"), []byte("PRIV"), false); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		for p, want := range map[string]os.FileMode{pubPath: 0o644, privPath: 0o600} {
			st, err := os.Stat(p)
			if err != nil || st.Mode().Perm() != want {
				t.Fatalf("%s: mode %v, want %v (%v)", p, st.Mode().Perm(), want, err)
			}
		}
	}
	if err := StoreMasterKeyPair(pubPath, privPath, []byte("PUB2"), []byte("PRIV2"), false); err == nil {
		t.Fatal("an existing pair was overwritten")
	}
	if b, _ := os.ReadFile(privPath); string(b) != "PRIV" {
		t.Fatalf("the private key changed: %q", b)
	}
	// Only the private half there: nothing is written, the public one is not left behind.
	pub2 := filepath.Join(dir, "p2.pem")
	if err := StoreMasterKeyPair(pub2, privPath, []byte("PUB"), []byte("PRIV"), false); err == nil {
		t.Fatal("wrote over the private key")
	}
	if _, err := os.Stat(pub2); err == nil {
		t.Fatal("the public half was left behind")
	}
	if err := StoreMasterKeyPair(pubPath, privPath, []byte("PUB3"), []byte("PRIV3"), true); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(privPath); string(b) != "PRIV3" {
		t.Fatalf("replace did not replace: %q", b)
	}
}

func TestChangeKeyPassphrase(t *testing.T) {
	dir := t.TempDir()
	raw, _ := GenerateEncryptionKey()
	want, _ := NewCryptConfig(raw)
	for _, kdf := range []string{"scrypt", "pbkdf2"} {
		path := filepath.Join(dir, kdf+".json")
		cfg, err := NewKeyConfig(raw, kdf, []byte("old-pass"), "old hint", "2020-01-02T03:04:05Z")
		if err != nil {
			t.Fatal(err)
		}
		if err := cfg.Store(path, false); err != nil {
			t.Fatal(err)
		}
		if _, err := ChangeKeyPassphrase(path, []byte("wrong-pass"), []byte("new-pass")); err == nil {
			t.Fatalf("%s: a wrong current passphrase worked", kdf)
		}
		if _, err := ChangeKeyPassphrase(path, []byte("old-pass"), []byte("123")); err == nil {
			t.Fatalf("%s: a short new passphrase was taken", kdf)
		}
		if _, err := ChangeKeyPassphrase(path, []byte("old-pass"), []byte("new-pass")); err != nil {
			t.Fatalf("%s: %v", kdf, err)
		}
		back, err := LoadKeyConfig(path)
		if err != nil {
			t.Fatal(err)
		}
		if back.KDFName() != kdf || back.Created != "2020-01-02T03:04:05Z" || back.Hint != "" || back.Fingerprint != want.Fingerprint() {
			t.Fatalf("%s: after the change %+v", kdf, back)
		}
		if _, err := back.CryptConfig([]byte("old-pass")); err == nil {
			t.Fatalf("%s: the old passphrase still works", kdf)
		}
		got, err := back.CryptConfig([]byte("new-pass"))
		if err != nil || got.Fingerprint() != want.Fingerprint() {
			t.Fatalf("%s: the new passphrase: %v", kdf, err)
		}
		if runtime.GOOS != "windows" {
			if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
				t.Fatalf("%s: mode %v", kdf, st.Mode().Perm())
			}
		}
	}
	plain := filepath.Join(dir, "plain.json")
	cfg, _ := NewKeyConfig(raw, "none", nil, "", "")
	_ = cfg.Store(plain, false)
	if _, err := ChangeKeyPassphrase(plain, nil, []byte("new-pass")); err == nil {
		t.Fatal("a passphrase was added to a key without one")
	}
}
