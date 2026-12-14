package pbscommon

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

func TestNewKeyConfigPassphraseRoundTrip(t *testing.T) {
	raw, _ := GenerateEncryptionKey()
	want, _ := NewCryptConfig(raw)
	for _, kdf := range []string{"scrypt", "pbkdf2", "none"} {
		pass := []byte("passphrase-1")
		hint := "the usual"
		if kdf == "none" {
			pass, hint = nil, ""
		}
		cfg, err := NewKeyConfig(raw, kdf, pass, hint, "2020-01-02T03:04:05Z")
		if err != nil {
			t.Fatalf("%s: %v", kdf, err)
		}
		b, err := cfg.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		if kdf == "none" && !strings.HasPrefix(string(b), `{"kdf":null,"created":"2020-01-02T03:04:05Z"`) {
			t.Fatalf("none key file %s", b)
		}
		back, err := ParseKeyConfig(b)
		if err != nil {
			t.Fatal(err)
		}
		got, err := back.CryptConfig(pass)
		if err != nil {
			t.Fatalf("%s: unlock: %v", kdf, err)
		}
		if got.Fingerprint() != want.Fingerprint() || back.Fingerprint != want.Fingerprint() || back.KDFName() != kdf {
			t.Fatalf("%s: fingerprint %s kdf %s", kdf, got.Fingerprint(), back.KDFName())
		}
		if kdf != "none" {
			if _, err := back.CryptConfig([]byte("wrong-pass")); err == nil || !strings.Contains(err.Error(), "the usual") {
				t.Fatalf("%s: a wrong passphrase: %v", kdf, err)
			}
		}
	}
	if _, err := NewKeyConfig(raw, "scrypt", []byte("123"), "", ""); err == nil {
		t.Fatal("a short passphrase was taken")
	}
	if _, err := NewKeyConfig(raw, "none", nil, "hint", ""); err == nil {
		t.Fatal("a hint without a passphrase was taken")
	}
}

func TestPKCS8EncryptedRoundTripAndRSAKeyCopy(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	enc, err := encryptPKCS8(der, []byte("master-pass"))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := decryptPKCS8(enc, []byte("master-pass"))
	if err != nil || !bytes.Equal(plain, der) {
		t.Fatalf("decrypt: %v", err)
	}
	// One wrong password in 256 leaves padding that looks right; what comes out
	// is never the key.
	if p, err := decryptPKCS8(enc, []byte("wrong")); err == nil && bytes.Equal(p, der) {
		t.Fatal("a wrong password decrypted")
	}

	raw, _ := GenerateEncryptionKey()
	crypt, _ := NewCryptConfig(raw)
	blob, err := RSAEncryptKey(&key.PublicKey, crypt, "2021-05-06T07:08:09Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(blob) != 256 {
		t.Fatalf("blob is %d bytes, want the modulus size", len(blob))
	}
	cfg, err := RSADecryptKey(key, blob)
	if err != nil {
		t.Fatal(err)
	}
	got, err := cfg.CryptConfig(nil)
	if err != nil || got.Fingerprint() != crypt.Fingerprint() || cfg.Created != "2021-05-06T07:08:09Z" {
		t.Fatalf("recovered %v %v %s", got, err, cfg.Created)
	}
	var m map[string]any
	inner, _ := cfg.Marshal()
	_ = json.Unmarshal(inner, &m)
	if _, ok := m["kdf"]; !ok {
		t.Fatal("kdf missing from the key copy")
	}
}

func TestMasterKeyPEMs(t *testing.T) {
	if testing.Short() {
		t.Skip("4096 bit key")
	}
	pub, priv, key, err := GenerateMasterKey([]byte("master-pass"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(pub), "-----BEGIN PUBLIC KEY-----") || !strings.HasPrefix(string(priv), "-----BEGIN ENCRYPTED PRIVATE KEY-----") {
		t.Fatalf("PEM headers:\n%s\n%s", pub[:40], priv[:50])
	}
	p, err := ParseMasterPublicKey(pub)
	if err != nil || p.N.Cmp(key.N) != 0 {
		t.Fatalf("public: %v", err)
	}
	k, err := ParseMasterPrivateKey(priv, []byte("master-pass"))
	if err != nil || k.N.Cmp(key.N) != 0 {
		t.Fatalf("private: %v", err)
	}
	if info := PublicInfo(p); info.Length != 4096 || info.Exponent != "65537" {
		t.Fatalf("info %+v", info)
	}
}

func TestVerifyManifestSignature(t *testing.T) {
	raw, _ := GenerateEncryptionKey()
	c, _ := NewCryptConfig(raw)
	body := `{"backup-type":"host","backup-id":"a","backup-time":1,"files":[{"filename":"x.pxar.didx","crypt-mode":"sign-only","size":1,"csum":"00"}],"unprotected":{"z":1}}`
	canon, err := canonicalJSONBytes([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	sig := hex.EncodeToString(c.ComputeAuthTag(canon))
	signed := strings.Replace(body, `"unprotected"`, `"signature":"`+sig+`","unprotected"`, 1)
	if err := VerifyManifestSignature([]byte(signed), c); err != nil {
		t.Fatal(err)
	}
	raw[0] ^= 1
	other, _ := NewCryptConfig(raw)
	if err := VerifyManifestSignature([]byte(signed), other); err == nil {
		t.Fatal("another key passed")
	}
	if err := VerifyManifestSignature([]byte(strings.Replace(signed, `"a"`, `"b"`, 1)), c); err == nil {
		t.Fatal("a changed manifest passed")
	}
	if err := VerifyManifestSignature([]byte(body), c); err != nil {
		t.Fatal("an unsigned manifest failed")
	}
}

func TestEncodeBlobPlainAndEncrypted(t *testing.T) {
	b, err := EncodeBlob([]byte("log"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := DecodeEncryptedBlob(b, nil, nil); err != nil || string(got) != "log" {
		t.Fatalf("plain %q %v", got, err)
	}
	raw, _ := GenerateEncryptionKey()
	c, _ := NewCryptConfig(raw)
	b, _ = EncodeBlob([]byte("log"), c)
	if got, err := DecodeEncryptedBlob(b, c, nil); err != nil || string(got) != "log" {
		t.Fatalf("encrypted %q %v", got, err)
	}
}
