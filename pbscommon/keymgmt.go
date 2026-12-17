package pbscommon

// Key management as proxmox-backup-client's "key" commands do it, in the
// formats of pbs-key-config (proxmox-backup pbs-key-config/src/lib.rs): keys
// protected by a passphrase (scrypt or PBKDF2), and the RSA master key that
// lets a lost key be recovered from the copy each backup stores, encrypted
// with the master key's public half, as rsa-encrypted.key.blob.

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// EncryptedKeyBlobName is the blob a backup with a master public key
// stores its key in (pbs-api-types ENCRYPTED_KEY_BLOB_NAME).
const EncryptedKeyBlobName = "rsa-encrypted.key.blob"

// The key derivation settings the official client writes.
const (
	scryptN    = 65536
	scryptR    = 8
	scryptP    = 1
	pbkdf2Iter = 65535
)

// RawKey returns a copy of the 32 byte key.
func (c *CryptConfig) RawKey() []byte { return append([]byte(nil), c.encKey...) }

// NewKeyConfig makes the key file content for rawKey: kdf "none" stores the
// key as it is; "scrypt" or "pbkdf2" encrypts it with a key derived from
// passphrase (AES-256-GCM, IV and tag first, as the official client). hint
// is only for a passphrase. created ("" for now) keeps an earlier key's time.
func NewKeyConfig(rawKey []byte, kdf string, passphrase []byte, hint, created string) (*KeyConfig, error) {
	crypt, err := NewCryptConfig(rawKey)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if created == "" {
		created = now
	}
	cfg := &KeyConfig{Created: created, Modified: now, Fingerprint: crypt.Fingerprint()}
	switch strings.ToLower(kdf) {
	case "", "none":
		if hint != "" {
			return nil, errors.New("password hint not allowed for kdf none")
		}
		cfg.Data = base64.StdEncoding.EncodeToString(rawKey)
		return cfg, nil
	case "scrypt":
		cfg.KDF = &KeyDerivationConfig{KDF: "scrypt", N: scryptN, R: scryptR, P: scryptP}
	case "pbkdf2":
		cfg.KDF = &KeyDerivationConfig{KDF: "PBKDF2", Iter: pbkdf2Iter}
	default:
		return nil, fmt.Errorf("unknown kdf %q: use none, scrypt or pbkdf2", kdf)
	}
	if len(passphrase) < 5 {
		return nil, errors.New("the passphrase must have at least 5 characters")
	}
	salt := make([]byte, 32)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	cfg.KDF.Salt = base64.StdEncoding.EncodeToString(salt)
	derived, err := cfg.KDF.deriveKey(passphrase)
	if err != nil {
		return nil, err
	}
	wrap, err := NewCryptConfig(derived)
	if err != nil {
		return nil, err
	}
	iv, ct, tag, err := wrap.Seal(rawKey)
	if err != nil {
		return nil, err
	}
	data := append(append(append([]byte(nil), iv...), tag...), ct...)
	cfg.Data = base64.StdEncoding.EncodeToString(data)
	cfg.Hint = hint
	return cfg, nil
}

// keyConfigJSON is a key file as the official client writes it: kdf first
// (null for none), then created, modified, data, fingerprint and hint.
type keyConfigJSON struct {
	KDF         *KeyDerivationConfig `json:"kdf"`
	Created     string               `json:"created"`
	Modified    string               `json:"modified"`
	Data        string               `json:"data"`
	Fingerprint string               `json:"fingerprint,omitempty"`
	Hint        string               `json:"hint,omitempty"`
}

// Marshal is the key file's content.
func (c *KeyConfig) Marshal() ([]byte, error) {
	return json.Marshal(keyConfigJSON{KDF: c.KDF, Created: c.Created, Modified: c.Modified, Data: c.Data, Fingerprint: c.Fingerprint, Hint: c.Hint})
}

// Store writes the key file with mode 0600; replace false refuses a file
// that is there already.
func (c *KeyConfig) Store(path string, replace bool) error {
	raw, err := c.Marshal()
	if err != nil {
		return err
	}
	if !replace {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return fmt.Errorf("unable to store key file %s: %w", path, err)
		}
		if _, err := f.Write(raw); err != nil {
			_ = f.Close()
			return err
		}
		return f.Close()
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return fmt.Errorf("unable to store key file %s: %w", path, err)
	}
	return replaceFile(tmp, path)
}

// KDFName is the key's key derivation as the official client names it
// (none, scrypt, pbkdf2).
func (c *KeyConfig) KDFName() string {
	if c.KDF == nil {
		return "none"
	}
	return strings.ToLower(c.KDF.KDF)
}

// RSAEncryptKey makes the content of rsa-encrypted.key.blob: the key file of
// the unprotected key (created kept), encrypted with the master public key
// (RSA PKCS#1 v1.5), as rsa_encrypt_key_config.
func RSAEncryptKey(pub *rsa.PublicKey, crypt *CryptConfig, created string) ([]byte, error) {
	cfg, err := NewKeyConfig(crypt.RawKey(), "none", nil, "", created)
	if err != nil {
		return nil, err
	}
	raw, err := cfg.Marshal()
	if err != nil {
		return nil, err
	}
	return rsa.EncryptPKCS1v15(rand.Reader, pub, raw)
}

// RSADecryptKey reads rsa-encrypted.key.blob with the master private key and
// returns the key file it holds.
func RSADecryptKey(priv *rsa.PrivateKey, blob []byte) (*KeyConfig, error) {
	raw, err := rsa.DecryptPKCS1v15(nil, priv, blob)
	if err != nil {
		return nil, fmt.Errorf("failed to decrypt the key with the master key: %w", err)
	}
	return ParseKeyConfig(raw)
}

// GenerateMasterKey makes a 4096 bit RSA master key pair: the public half as
// PEM (PUBLIC KEY) and the private half as encrypted PKCS#8 PEM (ENCRYPTED
// PRIVATE KEY, AES-256-CBC with PBKDF2), the files create-master-key writes.
func GenerateMasterKey(passphrase []byte) (pubPEM, privPEM []byte, key *rsa.PrivateKey, err error) {
	if len(passphrase) < 5 {
		return nil, nil, nil, errors.New("the passphrase must have at least 5 characters")
	}
	key, err = rsa.GenerateKey(rand.Reader, 4096)
	if err != nil {
		return nil, nil, nil, err
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return nil, nil, nil, err
	}
	privDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, nil, err
	}
	enc, err := encryptPKCS8(privDER, passphrase)
	if err != nil {
		return nil, nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER}),
		pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: enc}), key, nil
}

// ParseMasterPublicKey reads a PEM RSA public key (PUBLIC KEY or RSA PUBLIC
// KEY).
func ParseMasterPublicKey(data []byte) (*rsa.PublicKey, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("unable to decode PEM data")
	}
	switch block.Type {
	case "PUBLIC KEY":
		k, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, err
		}
		if rk, ok := k.(*rsa.PublicKey); ok {
			return rk, nil
		}
		return nil, errors.New("not an RSA public key")
	case "RSA PUBLIC KEY":
		return x509.ParsePKCS1PublicKey(block.Bytes)
	}
	return nil, fmt.Errorf("PEM block %q is not a public key", block.Type)
}

// ParseMasterPrivateKey reads the PEM master private key, encrypted PKCS#8
// (what create-master-key writes) or not.
func ParseMasterPrivateKey(data, passphrase []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("failed to read PEM-formatted private key")
	}
	der := block.Bytes
	switch block.Type {
	case "ENCRYPTED PRIVATE KEY":
		var err error
		if der, err = decryptPKCS8(der, passphrase); err != nil {
			return nil, err
		}
	case "RSA PRIVATE KEY":
		return x509.ParsePKCS1PrivateKey(der)
	case "PRIVATE KEY":
	default:
		return nil, fmt.Errorf("PEM block %q is not a private key", block.Type)
	}
	k, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, fmt.Errorf("failed to read the private key (incorrect password?): %w", err)
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("not a valid private RSA key")
	}
	return rk, nil
}

// VerifyManifestSignature checks a signed manifest (index.json as stored)
// against the key, as the official client's check_signature: the HMAC of
// its canonical JSON without "signature" and "unprotected". An unsigned
// manifest passes.
func VerifyManifestSignature(raw []byte, crypt *CryptConfig) error {
	var m struct {
		Signature *string `json:"signature"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return err
	}
	if m.Signature == nil || *m.Signature == "" || crypt == nil {
		return nil
	}
	canon, err := canonicalJSONBytes(raw)
	if err != nil {
		return err
	}
	if hex.EncodeToString(crypt.ComputeAuthTag(canon)) != strings.ToLower(*m.Signature) {
		return errors.New("invalid signature in manifest: the snapshot was not signed with this key, or it was changed")
	}
	return nil
}

// RSAPublicInfo is what show-master-pubkey prints: the modulus in hex (upper
// case, as OpenSSL), the exponent in decimal and the length in bits.
type RSAPublicInfo struct {
	Path     string `json:"path,omitempty"`
	Exponent string `json:"exponent"`
	Modulus  string `json:"modulus"`
	Length   int    `json:"length"`
}

// PublicInfo describes an RSA public key.
func PublicInfo(k *rsa.PublicKey) RSAPublicInfo {
	return RSAPublicInfo{
		Exponent: fmt.Sprint(k.E),
		Modulus:  strings.ToUpper(k.N.Text(16)),
		Length:   k.Size() * 8,
	}
}
