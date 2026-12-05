package main

// salvanza-cli key: proxmox-backup-client's key commands, in its file
// formats, so keys and master keys made by either program work with the
// other: create, change-passphrase, show, create-master-key,
// import-master-pubkey, show-master-pubkey and import-with-master-key.
//
// Passphrases are asked for on the terminal, twice for a new one. For
// scripts, where the official client refuses to run without a terminal, the
// passphrase of a key may also come from PBS_ENCRYPTION_PASSWORD (and its
// _FD, _FILE and _CMD forms), a new one from PBS_NEW_ENCRYPTION_PASSWORD and
// the master key's from PBS_MASTER_KEY_PASSWORD, in the same forms.

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"pbscommon"
)

func keyMain() {
	runGroup("key", "Encryption keys and the RSA master key, as proxmox-backup-client key.", []subCommand{
		{"create", "create a new encryption key", keyCreateMain},
		{"change-passphrase", "change a key's passphrase (or its kdf)", keyChangePassphraseMain},
		{"show", "show a key's details", keyShowMain},
		{"create-master-key", "create an RSA master key pair (master-public.pem, master-private.pem)", keyCreateMasterMain},
		{"import-master-pubkey", "make a master public key the default one", keyImportMasterPubMain},
		{"show-master-pubkey", "show a master public key's details", keyShowMasterPubMain},
		{"import-with-master-key", "recover a key from a snapshot's rsa-encrypted.key with the master private key", keyImportWithMasterMain},
	})
}

// configDir is where the official client keeps its default key and master
// public key ($XDG_CONFIG_HOME/proxmox-backup, ~/.config/proxmox-backup).
func configDir() (string, error) {
	d, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "proxmox-backup"), nil
}

func defaultKeyPath() (string, error) {
	d, err := configDir()
	return filepath.Join(d, "encryption-key.json"), err
}

func defaultMasterPubPath() (string, error) {
	d, err := configDir()
	return filepath.Join(d, "master-public.pem"), err
}

// keyPathArg is the key file argument, or the default key.
func keyPathArg(pos []string, mustExist bool) (string, error) {
	if len(pos) == 1 {
		return pos[0], nil
	}
	p, err := defaultKeyPath()
	if err != nil {
		return "", err
	}
	if mustExist {
		if _, err := os.Stat(p); err != nil {
			return "", errors.New("no encryption file provided and no default file found")
		}
	}
	return p, nil
}

// secretOrPrompt is the secret from the environment variable base (any
// form), or asked for on the terminal (twice when verify).
func secretOrPrompt(base, label string, verify bool) ([]byte, error) {
	if v, ok, err := pbscommon.SecretFromEnv(base, ""); err != nil {
		return nil, err
	} else if ok {
		return []byte(v), nil
	}
	pw, err := promptSecret(label + ": ")
	if err != nil {
		return nil, fmt.Errorf("unable to read the password (no terminal? %s can give it): %w", base, err)
	}
	if verify {
		again, err := promptSecret("Verify Password: ")
		if err != nil {
			return nil, err
		}
		if again != pw {
			return nil, errors.New("passwords do not match")
		}
	}
	if len(pw) < 5 {
		return nil, errors.New("password is too short (at least 5 characters)")
	}
	return []byte(pw), nil
}

// unlock reads a key's raw bytes: its passphrase from PBS_ENCRYPTION_PASSWORD
// (any form) or the terminal.
func unlock(cfg *pbscommon.KeyConfig, source string) (*pbscommon.CryptConfig, error) {
	if cfg.KDF == nil {
		return cfg.CryptConfig(nil)
	}
	pass, err := secretOrPrompt("PBS_ENCRYPTION_PASSWORD", "Encryption Key Password", false)
	if err != nil {
		return nil, err
	}
	c, err := cfg.CryptConfig(pass)
	if err != nil {
		return nil, fmt.Errorf("the key %s: %w", source, err)
	}
	return c, nil
}

// newKeyConfig wraps a raw key for kdf, asking for the new passphrase.
func newKeyConfig(raw []byte, kdf, hint, created, passEnv string) (*pbscommon.KeyConfig, error) {
	var pass []byte
	if kdf != "none" {
		var err error
		if pass, err = secretOrPrompt(passEnv, "Encryption Key Password", true); err != nil {
			return nil, err
		}
	}
	return pbscommon.NewKeyConfig(raw, kdf, pass, hint, created)
}

func kdfFlags(fs *flag.FlagSet, kdf, hint *string) {
	fs.StringVar(kdf, "kdf", "scrypt", "How the key is protected: scrypt or pbkdf2 (a passphrase), or none (stored as it is)")
	fs.StringVar(hint, "hint", "", "A hint for the passphrase, stored in the key file (not with -kdf none)")
}

func keyCreateMain(name string, args []string) {
	var kdf, hint string
	spec := cmdSpec{name: name, args: "[path]", summary: "Creates a new encryption key, as proxmox-backup-client key create. Without a path it becomes the\ndefault key (~/.config/proxmox-backup/encryption-key.json). With a passphrase (the default, scrypt),\nit is asked for twice, or taken from PBS_ENCRYPTION_PASSWORD.", max: 1}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	kdfFlags(fs, &kdf, &hint)
	pos := spec.parse(fs, args)
	path, err := keyPathArg(pos, false)
	if err != nil {
		fail(name, err)
	}
	if len(pos) == 0 {
		fmt.Fprintf(os.Stderr, "creating default key at: %s\n", path)
		_ = os.MkdirAll(filepath.Dir(path), 0o700)
	}
	raw, err := pbscommon.GenerateEncryptionKey()
	if err != nil {
		fail(name, err)
	}
	cfg, err := newKeyConfig(raw, kdf, hint, "", "PBS_ENCRYPTION_PASSWORD")
	if err != nil {
		fail(name, err)
	}
	if err := cfg.Store(path, false); err != nil {
		fail(name, err)
	}
}

func keyChangePassphraseMain(name string, args []string) {
	var kdf, hint string
	spec := cmdSpec{name: name, args: "[path]", summary: "Changes a key's passphrase, or its protection with -kdf, as proxmox-backup-client key change-passphrase.\nThe current passphrase comes from PBS_ENCRYPTION_PASSWORD or the terminal, the new one from\nPBS_NEW_ENCRYPTION_PASSWORD or the terminal (twice). The key itself, and so its fingerprint, stays.", max: 1}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	kdfFlags(fs, &kdf, &hint)
	pos := spec.parse(fs, args)
	path, err := keyPathArg(pos, true)
	if err != nil {
		fail(name, err)
	}
	old, err := pbscommon.LoadKeyConfig(path)
	if err != nil {
		fail(name, err)
	}
	crypt, err := unlock(old, path)
	if err != nil {
		fail(name, err)
	}
	cfg, err := newKeyConfig(crypt.RawKey(), kdf, hint, old.Created, "PBS_NEW_ENCRYPTION_PASSWORD")
	if err != nil {
		fail(name, err)
	}
	if err := cfg.Store(path, true); err != nil {
		fail(name, err)
	}
}

// keyInfo is what key show prints, as the official client's KeyInfo.
type keyInfo struct {
	Path        string `json:"path,omitempty"`
	KDF         string `json:"kdf"`
	Created     int64  `json:"created"`
	Modified    int64  `json:"modified"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Hint        string `json:"hint,omitempty"`
}

func epochOf(s string) int64 {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.Unix()
	}
	return 0
}

func keyShowMain(name string, args []string) {
	var format string
	spec := cmdSpec{name: name, args: "[path]", summary: "Shows a key's details (kdf, dates, fingerprint, hint), as proxmox-backup-client key show. No passphrase is needed.", max: 1}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.StringVar(&format, "output-format", "text", "text, json or json-pretty")
	pos := spec.parse(fs, args)
	path, err := keyPathArg(pos, true)
	if err != nil {
		fail(name, err)
	}
	cfg, err := pbscommon.LoadKeyConfig(path)
	if err != nil {
		fail(name, err)
	}
	info := keyInfo{Path: fmt.Sprintf("%q", path), KDF: cfg.KDFName(), Created: epochOf(cfg.Created), Modified: epochOf(cfg.Modified), Fingerprint: cfg.Fingerprint, Hint: cfg.Hint}
	if format != "text" {
		if err := printJSON(stdout, info, format); err != nil {
			fail(name, err)
		}
		return
	}
	t := table{headers: []string{"path", "kdf", "created", "modified", "fingerprint", "hint"}}
	t.add(info.Path, info.KDF, epochText(info.Created), epochText(info.Modified), info.Fingerprint, info.Hint)
	t.write(stdout)
}

func keyCreateMasterMain(name string, args []string) {
	spec := cmdSpec{name: name, summary: "Creates an RSA master key pair in this folder, as proxmox-backup-client key create-master-key:\nmaster-public.pem, to give backups (-master-pubkey-file), and master-private.pem, protected by a\npassword (asked twice, or PBS_MASTER_KEY_PASSWORD), to keep safe and away from the computers it serves.", max: 0}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	spec.parse(fs, args)
	pass, err := secretOrPrompt("PBS_MASTER_KEY_PASSWORD", "Master Key Password", true)
	if err != nil {
		fail(name, err)
	}
	fmt.Fprintln(os.Stderr, "Generating 4096-bit RSA key..")
	pub, priv, key, err := pbscommon.GenerateMasterKey(pass)
	if err != nil {
		fail(name, err)
	}
	info := pbscommon.PublicInfo(&key.PublicKey)
	fmt.Fprintf(os.Stderr, "Modulus: %s\nExponent: %s\n\n", info.Modulus, info.Exponent)
	fmt.Fprintln(os.Stderr, "Writing public master key to master-public.pem")
	if err := os.WriteFile("master-public.pem", pub, 0o644); err != nil {
		fail(name, err)
	}
	fmt.Fprintln(os.Stderr, "Writing private master key to master-private.pem")
	if err := os.WriteFile("master-private.pem", priv, 0o600); err != nil {
		fail(name, err)
	}
}

func keyImportMasterPubMain(name string, args []string) {
	spec := cmdSpec{name: name, args: "<path>", summary: "Makes an RSA public key (PEM) the default master public key (~/.config/proxmox-backup/master-public.pem),\nas proxmox-backup-client key import-master-pubkey.", min: 1, max: 1}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	pos := spec.parse(fs, args)
	data, err := os.ReadFile(pos[0])
	if err != nil {
		fail(name, err)
	}
	pub, err := pbscommon.ParseMasterPublicKey(data)
	if err != nil {
		fail(name, fmt.Errorf("Unable to decode PEM data - %w", err))
	}
	info := pbscommon.PublicInfo(pub)
	fmt.Fprintf(os.Stderr, "Found following key at %q\nModulus: %s\nExponent: %s\nLength: %d\n", pos[0], info.Modulus, info.Exponent, info.Length)
	target, err := defaultMasterPubPath()
	if err != nil {
		fail(name, err)
	}
	_ = os.MkdirAll(filepath.Dir(target), 0o700)
	if err := os.WriteFile(target, data, 0o644); err != nil {
		fail(name, err)
	}
	fmt.Fprintf(os.Stderr, "Imported public master key to %q\n", target)
}

func keyShowMasterPubMain(name string, args []string) {
	var format string
	spec := cmdSpec{name: name, args: "[path]", summary: "Shows a master public key's details (default: the imported one), as proxmox-backup-client key show-master-pubkey.", max: 1}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.StringVar(&format, "output-format", "text", "text, json or json-pretty")
	pos := spec.parse(fs, args)
	var path string
	if len(pos) == 1 {
		path = pos[0]
	} else {
		var err error
		if path, err = defaultMasterPubPath(); err != nil {
			fail(name, err)
		}
		if _, err := os.Stat(path); err != nil {
			fail(name, errors.New("No path specified and no default master key available."))
		}
	}
	abs, _ := filepath.Abs(path)
	data, err := os.ReadFile(path)
	if err != nil {
		fail(name, err)
	}
	pub, err := pbscommon.ParseMasterPublicKey(data)
	if err != nil {
		fail(name, err)
	}
	info := pbscommon.PublicInfo(pub)
	info.Path = abs
	if format != "text" {
		if err := printJSON(stdout, info, format); err != nil {
			fail(name, err)
		}
		return
	}
	t := table{headers: []string{"path", "modulus", "exponent", "length"}}
	t.add(info.Path, info.Modulus, info.Exponent, fmt.Sprint(info.Length))
	t.write(stdout)
}

func keyImportWithMasterMain(name string, args []string) {
	var kdf, hint, masterFile, encFile string
	spec := cmdSpec{name: name, args: "[path]", summary: "Recovers a key from a snapshot's copy of it, as proxmox-backup-client key import-with-master-key.\nGet the copy with: salvanza-cli restore <snapshot> rsa-encrypted.key rsa-encrypted.key\n(no key needed). The master key's password comes from PBS_MASTER_KEY_PASSWORD or the terminal.\nThe recovered key is written to path (default: the default key, which must not exist yet).", max: 1}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	kdfFlags(fs, &kdf, &hint)
	fs.StringVar(&masterFile, "master-keyfile", "", "The master private key (master-private.pem)")
	fs.StringVar(&encFile, "encrypted-keyfile", "", "The snapshot's rsa-encrypted.key")
	pos := spec.parse(fs, args)
	if masterFile == "" || encFile == "" {
		fail(name, errors.New("give -master-keyfile and -encrypted-keyfile"))
	}
	path, err := keyPathArg(pos, false)
	if err != nil {
		fail(name, err)
	}
	if len(pos) == 0 {
		if _, err := os.Stat(path); err == nil {
			fail(name, fmt.Errorf("please remove default encryption key at %q before importing to default location (or choose a non-default one)", path))
		}
		_ = os.MkdirAll(filepath.Dir(path), 0o700)
	}
	enc, err := os.ReadFile(encFile)
	if err != nil {
		fail(name, err)
	}
	privPEM, err := os.ReadFile(masterFile)
	if err != nil {
		fail(name, err)
	}
	pass, err := secretOrPrompt("PBS_MASTER_KEY_PASSWORD", "Master Key Password", false)
	if err != nil {
		fail(name, err)
	}
	priv, err := pbscommon.ParseMasterPrivateKey(privPEM, pass)
	if err != nil {
		fail(name, err)
	}
	recovered, err := pbscommon.RSADecryptKey(priv, enc)
	if err != nil {
		fail(name, err)
	}
	crypt, err := unlock(recovered, encFile)
	if err != nil {
		fail(name, err)
	}
	cfg, err := newKeyConfig(crypt.RawKey(), kdf, hint, recovered.Created, "PBS_NEW_ENCRYPTION_PASSWORD")
	if err != nil {
		fail(name, err)
	}
	if err := cfg.Store(path, true); err != nil {
		fail(name, err)
	}
	fmt.Fprintf(os.Stderr, "Recovered the key with fingerprint %s to %s\n", crypt.Fingerprint(), path)
}
