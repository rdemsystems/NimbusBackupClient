package main

import (
	"fmt"

	"pbscommon"
)

// applyKeyOptions applies the server's crypt mode and master public key
// (master_key.go) to the key a backup unlocked (Crypt), with the rules
// salvanza-cli backup-folder uses (pbscommon.BackupKeysFor): sign-only
// moves the key to signKey and leaves Crypt nil, so the data is stored
// unencrypted and only the snapshot is signed; a master public key makes
// rsaEncryptedKey, the key copy each snapshot stores. Called once the key is
// unlocked, before the run's options are built.
func (c *Config) applyKeyOptions() error {
	c.signKey, c.rsaEncryptedKey = nil, nil
	if c.CryptMode == "" && c.MasterPubkeyFile == "" {
		return nil
	}
	var pemData []byte
	if c.MasterPubkeyFile != "" {
		var err error
		// In the service a link in its place is refused, never followed.
		if pemData, err = readServiceKeyFile(c.MasterPubkeyFile); err != nil {
			return fmt.Errorf("reading the master public key %s: %w", c.MasterPubkeyFile, err)
		}
	}
	created := ""
	if c.EncryptionKeyFile != "" {
		if kc, err := loadServiceKeyConfig(c.EncryptionKeyFile); err == nil {
			created = kc.Created
		}
	}
	keys, err := pbscommon.BackupKeysFor(c.Crypt, c.CryptMode, pemData, created)
	if err != nil {
		return fmt.Errorf("the server's key settings: %w", err)
	}
	c.Crypt, c.signKey, c.rsaEncryptedKey = keys.Crypt, keys.SignKey, keys.RSAEncryptedKey
	return nil
}

// logKeyOptions says in a run's log what it does with the key (never the key).
func logKeyOptions(opts BackupOptions) {
	if opts.SignKey != nil && opts.Crypt == nil {
		runLog(opts.Ctx, fmt.Sprintf("Signing the backup with key fingerprint %s (sign-only: the data is not encrypted)", opts.SignKey.Fingerprint()))
	}
	if len(opts.RSAEncryptedKey) > 0 {
		runLog(opts.Ctx, fmt.Sprintf("The key is stored in the snapshot encrypted with the master public key (%s)", pbscommon.EncryptedKeyBlobName))
	}
}
