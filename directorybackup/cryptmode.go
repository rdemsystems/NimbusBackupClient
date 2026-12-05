package directorybackup

import (
	"errors"
	"fmt"
	"os"

	"pbscommon"
)

// cryptModeAndMasterKey applies -crypt-mode and the master public key to the
// key a run loaded (*crypt, nil for none), as proxmox-backup-client backup
// does:
//
//   - encrypt (the default with a key): chunks encrypted, *crypt as it is;
//   - sign-only: chunks stored as they are with plain digests, only the
//     manifest signed with the key (returned as signKey; *crypt becomes nil);
//   - none: the key is not used.
//
// With -master-pubkey-file or -master-pubkey-fd, the key is also stored in the
// snapshot encrypted with that RSA public key (rsaKey, uploaded as
// rsa-encrypted.key.blob), so it can be recovered with salvanza-cli key
// import-with-master-key or the official client. The rules are
// pbscommon.BackupKeysFor, which the app and the text window use too.
func cryptModeAndMasterKey(cfg *Config, crypt **pbscommon.CryptConfig) (signKey *pbscommon.CryptConfig, rsaKey []byte, err error) {
	key := *crypt
	if err := pbscommon.ValidateCryptMode(cfg.CryptMode, key != nil); err != nil {
		if errors.Is(err, pbscommon.ErrCryptModeNeedsKey) {
			return nil, nil, fmt.Errorf("-crypt-mode %s needs a key: give -keyfile or -keyfd", cfg.CryptMode)
		}
		return nil, nil, fmt.Errorf("-crypt-mode is %q: use encrypt, sign-only or none", cfg.CryptMode)
	}
	if cfg.CryptMode == pbscommon.CryptModeSignOnly {
		fmt.Printf("Signing the backup with key fingerprint %s (sign-only: the data is not encrypted)\n", key.Fingerprint())
	}

	var pemData []byte
	switch {
	case cfg.MasterPubkeyFile != "" && cfg.MasterPubkeyFD != nil:
		return nil, nil, errors.New("-master-pubkey-file and -master-pubkey-fd both given: use one")
	case cfg.MasterPubkeyFile != "":
		if pemData, err = os.ReadFile(cfg.MasterPubkeyFile); err != nil {
			return nil, nil, fmt.Errorf("reading the master public key: %w", err)
		}
	case cfg.MasterPubkeyFD != nil:
		if pemData, err = pbscommon.ReadFD(*cfg.MasterPubkeyFD); err != nil {
			return nil, nil, fmt.Errorf("reading the master public key from file descriptor %d: %w", *cfg.MasterPubkeyFD, err)
		}
	}
	created := ""
	if len(pemData) > 0 && cfg.KeyFile != "" {
		if kc, err := pbscommon.LoadKeyConfig(cfg.KeyFile); err == nil {
			created = kc.Created
		}
	}
	keys, err := pbscommon.BackupKeysFor(key, cfg.CryptMode, pemData, created)
	if err != nil {
		if errors.Is(err, pbscommon.ErrMasterKeyNeedsKey) {
			return nil, nil, errors.New("a master public key only applies to a backup with a key (-keyfile or -keyfd)")
		}
		return nil, nil, err
	}
	*crypt = keys.Crypt
	if keys.RSAEncryptedKey != nil {
		fmt.Printf("The key is stored in each snapshot encrypted with the master public key (%s)\n", pbscommon.EncryptedKeyBlobName)
	}
	return keys.SignKey, keys.RSAEncryptedKey, nil
}
