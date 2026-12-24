package main

// The master key and the other key tools salvanza-cli key has, for the app
// (and, through the service, the text window): an RSA master key pair whose
// public half each backup stores a copy of the encryption key with
// (rsa-encrypted.key.blob), recovering a lost key from such a copy with the
// private half, a backup's crypt mode (encrypt, or sign-only: the data stays
// unencrypted and only the snapshot is signed), and a new passphrase for a
// key that has one. Every rule is pbscommon's (keyops.go, keymgmt.go), the
// same code salvanza-cli runs.
//
// The private half of a master key never goes into the app's settings or
// keys folder: it is written where the user says, and only read when the
// user recovers a key with it. Key material and passwords are never logged.

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	"pbscommon"
	"security"
)

// The file names create-master-key writes.
const (
	masterPublicName  = "master-public.pem"
	masterPrivateName = "master-private.pem"
)

// MasterPublicKeyInfo describes a master public key file: never secret, so
// the window may show all of it.
type MasterPublicKeyInfo struct {
	Path        string `json:"path"`
	Exists      bool   `json:"exists"`
	Usable      bool   `json:"usable"`
	Reason      string `json:"reason,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Length      int    `json:"length,omitempty"`
	Exponent    string `json:"exponent,omitempty"`
	Modulus     string `json:"modulus,omitempty"`
}

// inspectMasterPublicKey reads the master public key at path.
func inspectMasterPublicKey(path string) MasterPublicKeyInfo {
	info := MasterPublicKeyInfo{Path: path}
	if path == "" {
		info.Usable = true // none: backups store no key copy
		return info
	}
	// In the service a link in its place is refused, never followed.
	data, err := readServiceKeyFile(path)
	if err != nil {
		info.Reason = fmt.Sprintf("cannot read the file: %v", err)
		return info
	}
	info.Exists = true
	return describeMasterPublicKey(info, data)
}

func describeMasterPublicKey(info MasterPublicKeyInfo, data []byte) MasterPublicKeyInfo {
	pub, err := pbscommon.ParseMasterPublicKey(data)
	if err != nil {
		info.Reason = fmt.Sprintf("not an RSA public key in PEM form: %v", err)
		return info
	}
	pi := pbscommon.PublicInfo(pub)
	info.Length, info.Exponent, info.Modulus = pi.Length, pi.Exponent, pi.Modulus
	info.Fingerprint, _ = pbscommon.MasterPublicKeyFingerprint(data)
	info.Usable = true
	return info
}

// InspectMasterPublicKey describes the master public key at path. Like
// InspectEncryptionKeyFile, a problem is reported in the answer, not as an
// error, as the window asks while the path is typed.
func (a *App) InspectMasterPublicKey(path string) MasterPublicKeyInfo {
	path = strings.TrimSpace(path)
	if a.keyInService(path) {
		var info MasterPublicKeyInfo
		err := a.apiClient.Call("InspectMasterPublicKey", &info, path)
		if err == nil {
			return info
		}
		if !isUnknownCall(err) {
			return MasterPublicKeyInfo{Path: path, Reason: err.Error()}
		}
		// A service from before this call: read it here if the app may.
	}
	return inspectMasterPublicKey(path)
}

// validateKeyOptions checks a server's crypt mode and master public key
// against its key file, when the server is saved.
func validateKeyOptions(keyFile, mode, masterPub string) error {
	switch mode {
	case "", pbscommon.CryptModeEncrypt, pbscommon.CryptModeSignOnly:
	default:
		return fmt.Errorf("unknown crypt mode %q: use encrypt or sign-only", mode)
	}
	if mode == pbscommon.CryptModeSignOnly && keyFile == "" {
		return errors.New("signing backups (sign-only) needs an encryption key: set the key file first")
	}
	if masterPub == "" {
		return nil
	}
	if keyFile == "" {
		return errors.New("a master public key needs an encryption key: set the key file first")
	}
	if err := security.ValidatePath(masterPub); err != nil {
		return fmt.Errorf("invalid master public key path: %w", err)
	}
	if info := inspectMasterPublicKey(masterPub); !info.Usable {
		return fmt.Errorf("the master public key %s: %s", masterPub, info.Reason)
	}
	return nil
}

// masterPublicFileName is the keys folder's name for a master public key:
// the same key always gets the same name.
func masterPublicFileName(data []byte) (string, error) {
	fp, err := pbscommon.MasterPublicKeyFingerprint(data)
	if err != nil {
		return "", err
	}
	return "master-public-" + strings.ReplaceAll(fp, ":", "") + ".pem", nil
}

// storeMasterPublicKey puts a copy of a master public key in the keys folder
// (the service's, when it holds the settings) and returns the copy's path.
// The same key there already is used as it is.
func (a *App) storeMasterPublicKey(data []byte) (string, error) {
	name, err := masterPublicFileName(data)
	if err != nil {
		return "", fmt.Errorf("not an RSA public key in PEM form: %w", err)
	}
	if a.delegated() {
		p, err := a.apiClient.SaveKey(name, data)
		if err != nil && strings.Contains(err.Error(), "already exists") {
			if dir, derr := serviceStateDir(); derr == nil {
				return filepath.Join(dir, "keys", name), nil
			}
		}
		return p, err
	}
	cfgDir, err := getConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cfgDir, "keys")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("creating the folder %s: %w", dir, err)
	}
	path := filepath.Join(dir, name)
	if err := serviceKeyFileCheck(path); err != nil {
		return "", err
	}
	if have, err := readServiceKeyFile(path); err == nil {
		if bytes.Equal(bytes.TrimSpace(have), bytes.TrimSpace(data)) {
			return path, nil
		}
		return "", fmt.Errorf("%s already exists with other contents: it is not overwritten", path)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) // #nosec G302 G304 G703 -- a public key, named from its hex fingerprint, in the keys folder
	if err != nil {
		return "", fmt.Errorf("creating %s: %w", path, err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(path) // #nosec G703 -- the file just made above, in the keys folder
		return "", fmt.Errorf("writing %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	return path, nil
}

// ImportMasterPublicKey checks the master public key at path (a
// master-public.pem from salvanza-cli key create-master-key, the official
// client, or Create master key) and stores a copy in the keys folder, as key
// import-master-pubkey does. The answer describes the copy; the window then
// sets it as the server's master public key.
func (a *App) ImportMasterPublicKey(path string) (MasterPublicKeyInfo, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return MasterPublicKeyInfo{}, errors.New("choose the master public key file")
	}
	if err := security.ValidatePath(path); err != nil {
		return MasterPublicKeyInfo{}, fmt.Errorf("invalid path: %w", err)
	}
	data, err := readServiceKeyFile(path)
	if err != nil {
		return MasterPublicKeyInfo{}, fmt.Errorf("reading %s: %w", path, err)
	}
	if bytes.Contains(data, []byte("PRIVATE KEY")) {
		return MasterPublicKeyInfo{}, errors.New("that is a master PRIVATE key: choose the public half (master-public.pem). Keep the private half away from the computers it serves")
	}
	stored, err := a.storeMasterPublicKey(data)
	if err != nil {
		return MasterPublicKeyInfo{}, err
	}
	info := describeMasterPublicKey(MasterPublicKeyInfo{Path: stored, Exists: true}, data)
	writeDebugLog(fmt.Sprintf("ImportMasterPublicKey: %s stored as %s (fingerprint %s)", path, stored, info.Fingerprint))
	return info, nil
}

// MasterKeyPairResult is what Create master key made.
type MasterKeyPairResult struct {
	PrivatePath string              `json:"private_path"`
	PublicPath  string              `json:"public_path"`
	Imported    MasterPublicKeyInfo `json:"imported"`
}

// CreateMasterKeyPair makes a 4096 bit RSA master key pair in dir, as key
// create-master-key: master-public.pem and master-private.pem, the private
// half protected by passphrase. The public half is also stored in the keys
// folder (Imported), ready to be the server's master public key. Files
// already in dir are never overwritten.
func (a *App) CreateMasterKeyPair(dir, passphrase string) (MasterKeyPairResult, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return MasterKeyPairResult{}, errors.New("choose a folder for the master key")
	}
	if err := security.ValidatePath(dir); err != nil {
		return MasterKeyPairResult{}, fmt.Errorf("invalid folder: %w", err)
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return MasterKeyPairResult{}, fmt.Errorf("%s is not a folder", dir)
	}
	pubPath, privPath := filepath.Join(dir, masterPublicName), filepath.Join(dir, masterPrivateName)
	for _, p := range []string{pubPath, privPath} {
		if _, err := os.Lstat(p); err == nil {
			return MasterKeyPairResult{}, fmt.Errorf("%s already exists: choose another folder, an existing master key is never overwritten", p)
		}
	}
	pub, priv, _, err := pbscommon.GenerateMasterKey([]byte(passphrase))
	if err != nil {
		return MasterKeyPairResult{}, err
	}
	if err := pbscommon.StoreMasterKeyPair(pubPath, privPath, pub, priv, false); err != nil {
		return MasterKeyPairResult{}, err
	}
	// 0600 is set already; on Windows the folder's permissions apply, so
	// limit it to this account as for an encryption key. Best effort: a USB
	// stick with FAT has no permissions, and is a fine place for it.
	if err := restrictKeyAccess(privPath, false); err != nil {
		writeDebugLog(fmt.Sprintf("CreateMasterKeyPair: could not restrict access to %s: %v", privPath, err))
	}
	stored, err := a.storeMasterPublicKey(pub)
	if err != nil {
		return MasterKeyPairResult{PrivatePath: privPath, PublicPath: pubPath}, fmt.Errorf("the master key was made in %s, but its public half could not be stored in the keys folder: %w", dir, err)
	}
	res := MasterKeyPairResult{
		PrivatePath: privPath,
		PublicPath:  pubPath,
		Imported:    describeMasterPublicKey(MasterPublicKeyInfo{Path: stored, Exists: true}, pub),
	}
	writeDebugLog(fmt.Sprintf("CreateMasterKeyPair: made %s and %s (fingerprint %s)", pubPath, privPath, res.Imported.Fingerprint))
	return res, nil
}

// KeyCopySnapshot is a snapshot that holds a copy of its key for a master
// key, to recover the key from.
type KeyCopySnapshot struct {
	BackupType string `json:"backup_type"`
	BackupID   string `json:"backup_id"`
	Unix       int64  `json:"unix"`
	Time       string `json:"time"`
}

// ListKeyCopySnapshots lists the snapshots on a server (pbsID, "" for the
// default) that hold a copy of their key for a master key, newest first.
func (a *App) ListKeyCopySnapshots(pbsID string) ([]KeyCopySnapshot, error) {
	cfg, err := a.resolvePBS(pbsID)
	if err != nil {
		return nil, err
	}
	snaps, err := a.pbsReader(cfg, "host", "", 0).ListSnapshots()
	if err != nil {
		return nil, fmt.Errorf("listing the snapshots: %w", err)
	}
	return keyCopySnapshots(snaps), nil
}

func keyCopySnapshots(snaps []pbscommon.BackupManifest) []KeyCopySnapshot {
	out := []KeyCopySnapshot{}
	for i := range snaps {
		if !pbscommon.ManifestHasKeyCopy(&snaps[i]) {
			continue
		}
		t := time.Unix(snaps[i].BackupTime, 0)
		out = append(out, KeyCopySnapshot{BackupType: snaps[i].BackupType, BackupID: snaps[i].BackupID, Unix: snaps[i].BackupTime, Time: t.Format("2006-01-02 15:04:05")})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Unix > out[j].Unix })
	return out
}

// pbsReader is a client for reading one snapshot on the server cfg names.
func (a *App) pbsReader(cfg *Config, backupType, backupID string, t int64) *pbscommon.PBSClient {
	return &pbscommon.PBSClient{
		BaseURL: cfg.BaseURL, CertFingerPrint: cfg.CertFingerprint,
		AuthID: cfg.AuthID, Secret: cfg.Secret, Ticket: cfg.Ticket, CSRFToken: cfg.CSRFToken,
		Datastore: cfg.Datastore, Namespace: cfg.Namespace, Insecure: cfg.CertFingerprint != "",
		Manifest: pbscommon.BackupManifest{BackupID: backupID, BackupType: backupType, BackupTime: t},
	}
}

// masterKeyMaxFile is the largest master private key or key copy file read.
const masterKeyMaxFile = 64 << 10

// RecoverKeyRequest says where a key copy is and how to read it: the master
// private key and its passphrase, and either a key copy saved as a file
// (KeyCopyFile, from salvanza-cli restore <snapshot> rsa-encrypted.key) or a
// snapshot on a server.
type RecoverKeyRequest struct {
	PrivateKeyFile   string `json:"private_key_file"`
	MasterPassphrase string `json:"master_passphrase"`
	KeyCopyFile      string `json:"key_copy_file,omitempty"`
	PBSID            string `json:"pbs_id,omitempty"`
	BackupType       string `json:"backup_type,omitempty"`
	BackupID         string `json:"backup_id,omitempty"`
	Unix             int64  `json:"unix,omitempty"`
}

// RecoverKeyWithMasterKey recovers a lost encryption key from a snapshot's
// copy of it with the master private key, as key import-with-master-key, and
// stores it (without a passphrase, as the keys the app makes) in the keys
// folder like an imported key. The window then sets it as the server's key.
func (a *App) RecoverKeyWithMasterKey(req RecoverKeyRequest) (ImportedKeyResult, error) {
	req.PrivateKeyFile = strings.TrimSpace(req.PrivateKeyFile)
	if req.PrivateKeyFile == "" {
		return ImportedKeyResult{}, errors.New("choose the master private key file (master-private.pem)")
	}
	if err := security.ValidatePath(req.PrivateKeyFile); err != nil {
		return ImportedKeyResult{}, fmt.Errorf("invalid path: %w", err)
	}
	// Both files are small (a 4096 bit private half is about 3.4 KiB, a key
	// copy 512 bytes): a large file picked by mistake is refused, not read
	// into memory whole.
	privPEM, err := readLimited(req.PrivateKeyFile, masterKeyMaxFile)
	if err != nil {
		return ImportedKeyResult{}, err
	}
	var enc []byte
	source := ""
	if p := strings.TrimSpace(req.KeyCopyFile); p != "" {
		if err := security.ValidatePath(p); err != nil {
			return ImportedKeyResult{}, fmt.Errorf("invalid path: %w", err)
		}
		if enc, err = readLimited(p, masterKeyMaxFile); err != nil {
			return ImportedKeyResult{}, err
		}
		source = p
	} else {
		if req.BackupID == "" || req.Unix == 0 {
			return ImportedKeyResult{}, errors.New("choose the snapshot to recover the key from, or a saved key copy")
		}
		cfg, err := a.resolvePBS(req.PBSID)
		if err != nil {
			return ImportedKeyResult{}, err
		}
		bt := req.BackupType
		if bt == "" {
			bt = "host"
		}
		c := a.pbsReader(cfg, bt, req.BackupID, req.Unix)
		c.Connect(true, bt)
		enc, err = pbscommon.FetchKeyCopy(c)
		c.Close()
		if err != nil {
			return ImportedKeyResult{}, err
		}
		source = fmt.Sprintf("%s/%s/%s", bt, req.BackupID, time.Unix(req.Unix, 0).UTC().Format(time.RFC3339))
	}
	recovered, crypt, err := pbscommon.RecoverKeyWithMasterKey(privPEM, []byte(req.MasterPassphrase), enc)
	if err != nil {
		return ImportedKeyResult{}, err
	}
	cfg, err := pbscommon.NewKeyConfig(crypt.RawKey(), "none", nil, "", recovered.Created)
	if err != nil {
		return ImportedKeyResult{}, err
	}
	text, err := cfg.Marshal()
	if err != nil {
		return ImportedKeyResult{}, err
	}
	// Stored as an imported key (key_store.go): by the service when it holds
	// the settings, never over a file, and found again if already there.
	var res ImportedKeyResult
	if a.delegated() {
		err = a.apiClient.Call("StoreImportedKey", &res, string(text))
	} else {
		res, err = a.storeKeyFromApp(string(text))
	}
	if err != nil {
		return ImportedKeyResult{}, err
	}
	writeDebugLog(fmt.Sprintf("RecoverKeyWithMasterKey: key with fingerprint %s recovered from %s into %s", crypt.Fingerprint(), source, res.Info.Path))
	return res, nil
}

// ChangeEncryptionKeyPassphrase gives a passphrase-protected key file a new
// passphrase, as key change-passphrase: the key itself, and so its
// fingerprint and every backup made with it, stay the same. A passphrase
// this computer remembers for the key is replaced by the new one, so
// scheduled backups go on. A key without a passphrase is refused.
func (a *App) ChangeEncryptionKeyPassphrase(path, oldPassphrase, newPassphrase string) (EncryptionKeyInfo, error) {
	path = strings.TrimSpace(path)
	if a.keyInService(path) {
		var info EncryptionKeyInfo
		err := a.apiClient.Call("ChangeEncryptionKeyPassphrase", &info, path, oldPassphrase, newPassphrase)
		if err == nil {
			forgetSessionPassphrase(path)
			if herr := a.hydrateFromService(); herr != nil {
				writeDebugLog(fmt.Sprintf("[Service] reading the settings back after a passphrase change: %v", herr))
			}
		}
		return info, err
	}
	return a.changeKeyPassphrase(path, oldPassphrase, newPassphrase)
}

// changeKeyPassphrase is ChangeEncryptionKeyPassphrase where the key is.
func (a *App) changeKeyPassphrase(path, oldPassphrase, newPassphrase string) (EncryptionKeyInfo, error) {
	if path == "" {
		return EncryptionKeyInfo{}, errors.New("no key file is set")
	}
	if err := security.ValidatePath(path); err != nil {
		return EncryptionKeyInfo{}, fmt.Errorf("invalid key file path: %w", err)
	}
	if _, err := pbscommon.ChangeKeyPassphrase(path, []byte(oldPassphrase), []byte(newPassphrase)); err != nil {
		return EncryptionKeyInfo{}, err
	}
	// The file was written again: limit it as a new key file.
	if err := restrictKeyAccess(path, false); err != nil {
		writeDebugLog(fmt.Sprintf("ChangeEncryptionKeyPassphrase: could not restrict access to %s: %v", path, err))
	}
	forgetSessionPassphrase(path)
	if n := a.replaceStoredPassphrase(path, newPassphrase); n > 0 {
		writeDebugLog(fmt.Sprintf("ChangeEncryptionKeyPassphrase: the remembered passphrase of %d server(s) was replaced", n))
	}
	info := inspectKeyFile(path)
	writeDebugLog(fmt.Sprintf("ChangeEncryptionKeyPassphrase: %s has a new passphrase (fingerprint %s)", path, info.Fingerprint))
	return info, nil
}

// replaceStoredPassphrase gives every server that remembers a passphrase for
// the key at path the new one, and saves the settings when one did.
func (a *App) replaceStoredPassphrase(path, passphrase string) int {
	if a.config == nil {
		return 0
	}
	id := keyCacheID(path)
	n := 0
	if a.config.EncryptionKeyFile != "" && keyCacheID(a.config.EncryptionKeyFile) == id && a.config.EncryptionKeyPassphrase != "" {
		a.config.EncryptionKeyPassphrase = passphrase
		n++
	}
	// The servers in use, written under the lock: a request from the web page
	// may be reading them (it reads copies made under the same lock).
	pbsServersMu.Lock()
	for _, s := range a.config.PBSServers {
		if s != nil && s.EncryptionKeyFile != "" && keyCacheID(s.EncryptionKeyFile) == id && s.EncryptionKeyPassphrase != "" {
			s.EncryptionKeyPassphrase = passphrase
			n++
		}
	}
	pbsServersMu.Unlock()
	if n > 0 {
		if err := a.config.Save(); err != nil {
			writeDebugLog(fmt.Sprintf("ChangeEncryptionKeyPassphrase: saving the new remembered passphrase: %v", err))
		}
	}
	return n
}

// ChooseMasterKeyFolder asks for the folder a new master key goes in.
func (a *App) ChooseMasterKeyFolder() (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("the window is not ready yet")
	}
	home, _ := os.UserHomeDir()
	return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title:            "Choose a folder for the master key (a USB stick you keep safe, for example)",
		DefaultDirectory: home,
	})
}

// OpenMasterKeyFileDialog asks for a master key file: kind "public" for
// master-public.pem, "private" for master-private.pem, "copy" for a saved
// key copy (rsa-encrypted.key). "" when cancelled.
func (a *App) OpenMasterKeyFileDialog(kind string) (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("the window is not ready yet")
	}
	home, _ := os.UserHomeDir()
	title, filters := "Choose the master public key (master-public.pem)", []runtime.FileFilter{{DisplayName: "PEM files (*.pem)", Pattern: "*.pem"}}
	switch kind {
	case "private":
		title = "Choose the master private key (master-private.pem)"
	case "copy":
		title, filters = "Choose the saved key copy (rsa-encrypted.key)", []runtime.FileFilter{{DisplayName: "Key copies (*.key)", Pattern: "*.key"}}
	}
	filters = append(filters, runtime.FileFilter{DisplayName: "All files (*.*)", Pattern: "*.*"})
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{Title: title, DefaultDirectory: home, Filters: filters})
}
