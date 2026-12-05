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
// import-with-master-key or the official client.
func cryptModeAndMasterKey(cfg *Config, crypt **pbscommon.CryptConfig) (signKey *pbscommon.CryptConfig, rsaKey []byte, err error) {
	key := *crypt
	switch cfg.CryptMode {
	case "", pbscommon.CryptModeEncrypt:
		if cfg.CryptMode != "" && key == nil {
			return nil, nil, errors.New("-crypt-mode encrypt needs a key: give -keyfile or -keyfd")
		}
	case pbscommon.CryptModeSignOnly:
		if key == nil {
			return nil, nil, errors.New("-crypt-mode sign-only needs a key: give -keyfile or -keyfd")
		}
		signKey, *crypt = key, nil
		fmt.Printf("Signing the backup with key fingerprint %s (sign-only: the data is not encrypted)\n", key.Fingerprint())
	case pbscommon.CryptModeNone:
		*crypt, key = nil, nil
	default:
		return nil, nil, fmt.Errorf("-crypt-mode is %q: use encrypt, sign-only or none", cfg.CryptMode)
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
	default:
		return signKey, nil, nil
	}
	if key == nil {
		return nil, nil, errors.New("a master public key only applies to a backup with a key (-keyfile or -keyfd)")
	}
	pub, err := pbscommon.ParseMasterPublicKey(pemData)
	if err != nil {
		return nil, nil, fmt.Errorf("the master public key: %w", err)
	}
	created := ""
	if cfg.KeyFile != "" {
		if kc, err := pbscommon.LoadKeyConfig(cfg.KeyFile); err == nil {
			created = kc.Created
		}
	}
	if rsaKey, err = pbscommon.RSAEncryptKey(pub, key, created); err != nil {
		return nil, nil, fmt.Errorf("encrypting the key with the master public key: %w", err)
	}
	fmt.Printf("The key is stored in each snapshot encrypted with the master public key (%s)\n", pbscommon.EncryptedKeyBlobName)
	return signKey, rsaKey, nil
}
