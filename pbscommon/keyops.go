package pbscommon

// Key operations shared by salvanza-cli, the app and the text window, so all
// three make and read keys, master keys and the key copies in snapshots the
// same way (proxmox-backup pbs-client/src/tools/key_source.rs and
// proxmox-backup-client/src/key.rs for what the official client does).

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

// ErrCryptModeNeedsKey: crypt mode encrypt or sign-only was asked for a
// backup that has no key.
var ErrCryptModeNeedsKey = errors.New("this crypt mode needs a key")

// ErrMasterKeyNeedsKey: a master public key was given for a backup without
// a key (crypt mode none, or no key at all).
var ErrMasterKeyNeedsKey = errors.New("a master public key only applies to a backup with a key")

// ErrNoKeyCopy: the snapshot holds no rsa-encrypted.key.blob.
var ErrNoKeyCopy = errors.New("this snapshot holds no copy of its key: it was not made with a master public key")

// ValidateCryptMode checks a crypt mode ("" means encrypt when there is a
// key, none when there is not) against whether the backup has a key.
func ValidateCryptMode(mode string, haveKey bool) error {
	switch mode {
	case "", CryptModeNone:
		return nil
	case CryptModeEncrypt, CryptModeSignOnly:
		if !haveKey {
			return fmt.Errorf("%w (%s)", ErrCryptModeNeedsKey, mode)
		}
		return nil
	}
	return fmt.Errorf("unknown crypt mode %q: use encrypt, sign-only or none", mode)
}

// BackupKeys is what a backup writes with: Crypt encrypts the chunks
// (crypt mode encrypt), SignKey only signs the manifest (sign-only, Crypt
// nil), and RSAEncryptedKey, when set, is stored as rsa-encrypted.key.blob
// (the key, encrypted with the master public key). They go into PBSClient's
// fields of the same names.
type BackupKeys struct {
	Crypt           *CryptConfig
	SignKey         *CryptConfig
	RSAEncryptedKey []byte
}

// BackupKeysFor applies a crypt mode and a master public key (PEM, nil for
// none) to a backup's key (nil for none), as proxmox-backup-client backup
// does with --crypt-mode and --master-pubkey-file. keyCreated is the key
// file's creation time, kept in the copy for the master key ("" for now).
func BackupKeysFor(key *CryptConfig, mode string, masterPubPEM []byte, keyCreated string) (BackupKeys, error) {
	if err := ValidateCryptMode(mode, key != nil); err != nil {
		return BackupKeys{}, err
	}
	var k BackupKeys
	switch mode {
	case CryptModeNone:
		key = nil
	case CryptModeSignOnly:
		k.SignKey = key
	default:
		k.Crypt = key
	}
	if len(masterPubPEM) == 0 {
		return k, nil
	}
	if key == nil {
		return BackupKeys{}, ErrMasterKeyNeedsKey
	}
	blob, err := MasterKeyCopy(masterPubPEM, key, keyCreated)
	if err != nil {
		return BackupKeys{}, err
	}
	k.RSAEncryptedKey = blob
	return k, nil
}

// MasterKeyCopy is the content of rsa-encrypted.key.blob: key, encrypted
// with the master public key in pubPEM.
func MasterKeyCopy(pubPEM []byte, key *CryptConfig, created string) ([]byte, error) {
	pub, err := ParseMasterPublicKey(pubPEM)
	if err != nil {
		return nil, fmt.Errorf("the master public key: %w", err)
	}
	blob, err := RSAEncryptKey(pub, key, created)
	if err != nil {
		return nil, fmt.Errorf("encrypting the key with the master public key: %w", err)
	}
	return blob, nil
}

// MasterPublicKeyFingerprint is a short way to tell master public keys
// apart: the first 8 bytes of the SHA-256 of the key (DER, as in the PEM
// file), in hex with colons. The official client shows the modulus instead;
// this is only for display.
func MasterPublicKeyFingerprint(pubPEM []byte) (string, error) {
	pub, err := ParseMasterPublicKey(pubPEM)
	if err != nil {
		return "", err
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(der)
	parts := make([]string, 8)
	for i := range parts {
		parts[i] = fmt.Sprintf("%02x", sum[i])
	}
	return strings.Join(parts, ":"), nil
}

// StoreMasterKeyPair writes a master key pair made by GenerateMasterKey: the
// public half readable by all (0644), the private half by its owner only
// (0600). Without replace an existing file is never overwritten, and when
// the private half cannot be written the public half just written is
// removed again.
func StoreMasterKeyPair(pubPath, privPath string, pub, priv []byte, replace bool) error {
	if !replace {
		for _, p := range []string{pubPath, privPath} {
			if _, err := os.Lstat(p); err == nil {
				return fmt.Errorf("%s already exists: it is not overwritten", p)
			}
		}
	}
	if err := writeKeyFile(pubPath, pub, 0o644, replace); err != nil {
		return err
	}
	if err := writeKeyFile(privPath, priv, 0o600, replace); err != nil {
		if !replace {
			_ = os.Remove(pubPath)
		}
		return err
	}
	return nil
}

func writeKeyFile(path string, data []byte, perm os.FileMode, replace bool) error {
	if replace {
		if err := os.WriteFile(path, data, perm); err != nil {
			return err
		}
		return nil
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm) // #nosec G304 -- a path the user chose for the key
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

// RecoverKeyWithMasterKey reads a snapshot's key copy (encKey, the content of
// rsa-encrypted.key.blob) with the master private key (privPEM, unlocked
// with masterPass) and returns the key it holds, unprotected, as
// proxmox-backup-client key import-with-master-key does before it asks for a
// new passphrase.
func RecoverKeyWithMasterKey(privPEM, masterPass, encKey []byte) (*KeyConfig, *CryptConfig, error) {
	priv, err := ParseMasterPrivateKey(privPEM, masterPass)
	if err != nil {
		return nil, nil, err
	}
	recovered, err := RSADecryptKey(priv, encKey)
	if err != nil {
		return nil, nil, err
	}
	crypt, err := recovered.CryptConfig(nil)
	if err != nil {
		return nil, nil, fmt.Errorf("the recovered key cannot be read: %w", err)
	}
	return recovered, crypt, nil
}

// FetchKeyCopy downloads a snapshot's key copy (rsa-encrypted.key.blob) for
// RecoverKeyWithMasterKey. c is a reader of the snapshot (Connect(true, ...)
// done); no key is needed, the copy is stored unencrypted.
func FetchKeyCopy(c *PBSClient) ([]byte, error) {
	raw, err := c.DownloadBlob(ManifestBlobName)
	if err != nil {
		return nil, fmt.Errorf("reading the snapshot's manifest: %w", err)
	}
	var m BackupManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("the snapshot's manifest cannot be read: %w", err)
	}
	if !manifestHas(&m, EncryptedKeyBlobName) {
		return nil, ErrNoKeyCopy
	}
	data, err := c.DownloadBlob(EncryptedKeyBlobName)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", EncryptedKeyBlobName, err)
	}
	return data, nil
}

// ManifestHasKeyCopy reports whether a snapshot's manifest lists a key copy
// for the master key (rsa-encrypted.key.blob).
func ManifestHasKeyCopy(m *BackupManifest) bool { return manifestHas(m, EncryptedKeyBlobName) }

func manifestHas(m *BackupManifest, name string) bool {
	for _, f := range m.Files {
		if f.Filename == name {
			return true
		}
	}
	return false
}

// RewrapKeyFile stores the key crypt (unlocked from the key file at path,
// whose config is old) again at path, protected by kdf and newPass (as
// NewKeyConfig), keeping its creation time: what key change-passphrase does.
// The key, and so its fingerprint, stays the same.
func RewrapKeyFile(path string, old *KeyConfig, crypt *CryptConfig, kdf string, newPass []byte, hint string) (*KeyConfig, error) {
	cfg, err := NewKeyConfig(crypt.RawKey(), kdf, newPass, hint, old.Created)
	if err != nil {
		return nil, err
	}
	if err := cfg.Store(path, true); err != nil {
		return nil, err
	}
	return cfg, nil
}

// ChangeKeyPassphrase gives the passphrase-protected key file at path a new
// passphrase, keeping how it is protected (scrypt or PBKDF2). A key without a
// passphrase is refused: adding one is a separate decision. The hint is
// dropped, as key change-passphrase does without -hint, since it was for the
// old passphrase.
func ChangeKeyPassphrase(path string, oldPass, newPass []byte) (*KeyConfig, error) {
	old, err := LoadKeyConfig(path)
	if err != nil {
		return nil, err
	}
	if old.KDF == nil {
		return nil, errors.New("this key has no passphrase to change")
	}
	crypt, err := old.CryptConfig(oldPass)
	if err != nil {
		return nil, fmt.Errorf("the current passphrase does not unlock the key: %w", err)
	}
	return RewrapKeyFile(path, old, crypt, old.KDFName(), newPass, "")
}
