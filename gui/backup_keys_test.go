package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"

	"pbscommon"
)

func TestApplyKeyOptions(t *testing.T) {
	dir := t.TempDir()
	keyPath := writeKeyFile(t, dir, "key.json")
	rk, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKIXPublicKey(&rk.PublicKey)
	pubPath := filepath.Join(dir, "master-public.pem")
	_ = os.WriteFile(pubPath, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0o644)

	unlocked := func(mode, master string) *Config {
		c := &Config{EncryptionKeyFile: keyPath, CryptMode: mode, MasterPubkeyFile: master}
		if err := c.unlockCrypt(false); err != nil || c.Crypt == nil {
			t.Fatalf("unlock: %v", err)
		}
		return c
	}

	c := unlocked("", "")
	key := c.Crypt
	if err := c.applyKeyOptions(); err != nil || c.Crypt != key || c.signKey != nil || c.rsaEncryptedKey != nil {
		t.Fatalf("encrypt: %v", err)
	}
	c = unlocked("sign-only", "")
	if err := c.applyKeyOptions(); err != nil || c.Crypt != nil || c.signKey == nil {
		t.Fatalf("sign-only: %v", err)
	}
	c = unlocked("sign-only", pubPath)
	fp := c.Crypt.Fingerprint()
	if err := c.applyKeyOptions(); err != nil || c.Crypt != nil || c.signKey == nil || len(c.rsaEncryptedKey) != 256 {
		t.Fatalf("sign-only with a master key: %v", err)
	}
	got, err := pbscommon.RSADecryptKey(rk, c.rsaEncryptedKey)
	if err != nil || got.Fingerprint != fp {
		t.Fatalf("the key copy: %v", err)
	}
	c = unlocked("", filepath.Join(dir, "gone.pem"))
	if err := c.applyKeyOptions(); err == nil {
		t.Fatal("a missing master public key was not reported")
	}
	// No key: sign-only cannot run.
	c = &Config{CryptMode: "sign-only"}
	if err := c.applyKeyOptions(); err == nil {
		t.Fatal("sign-only without a key ran")
	}
}

func TestServiceKeyCallsStayInTheServiceFolder(t *testing.T) {
	home := keyTestHome(t)
	a := &App{config: &Config{}}
	outside := filepath.Join(home, "elsewhere.json")
	for _, name := range []string{"ChangeEncryptionKeyPassphrase", "InspectMasterPublicKey"} {
		args, _ := json.Marshal([]string{outside, "a-pass", "b-pass"})
		if _, err := a.CallForAPI(name, args); err == nil {
			t.Fatalf("%s took a path outside the service's folder", name)
		}
	}
}
