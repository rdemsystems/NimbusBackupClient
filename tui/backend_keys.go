package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"pbscommon"
)

// keyTools are the key jobs of salvanza-cli key the window needs from the
// service beyond Backend (whose interface stays as it is): a copy of a key
// file in the service's keys folder, a new passphrase for one, master public
// keys in that folder, and the snapshots holding a copy of their key for a
// master key. Both backends have them; a backend without (an older build)
// is told apart with a type assertion (keyToolsOf).
//
// Making a master key pair and opening a key copy with the private half
// happen in the window's own process (pbscommon), so the private half never
// reaches the service.
type keyTools interface {
	// KeyFileData is the key file at path (in the service's keys folder),
	// for a copy the user asked for. It is never shown.
	KeyFileData(path string) ([]byte, error)
	// ChangeKeyPassphrase gives a key with a passphrase a new one; a
	// passphrase the service remembers for it is replaced too.
	ChangeKeyPassphrase(path, oldPassphrase, newPassphrase string) (KeyInfo, error)
	// MasterKeyInfo describes a master public key file.
	MasterKeyInfo(path string) (MasterKeyInfo, error)
	// StoreMasterPublicKey puts a master public key (PEM) in the keys folder.
	StoreMasterPublicKey(data []byte) (MasterKeyInfo, error)
	// KeyCopySnapshots lists a server's snapshots that hold a key copy.
	KeyCopySnapshots(serverID string) ([]SnapshotInfo, error)
	// FetchKeyCopy downloads a snapshot's key copy (rsa-encrypted.key.blob).
	FetchKeyCopy(serverID string, s SnapshotInfo) ([]byte, error)
}

func keyToolsOf(be Backend) (keyTools, bool) {
	k, ok := be.(keyTools)
	return k, ok
}

// MasterKeyInfo describes a master public key (never secret).
type MasterKeyInfo struct {
	Path, Fingerprint, Reason string
	Usable                    bool
	Length                    int
}

// describeMasterKey reads a master public key's PEM.
func describeMasterKey(path string, data []byte) MasterKeyInfo {
	info := MasterKeyInfo{Path: path}
	pub, err := pbscommon.ParseMasterPublicKey(data)
	if err != nil {
		info.Reason = "not an RSA public key in PEM form: " + err.Error()
		return info
	}
	info.Length = pbscommon.PublicInfo(pub).Length
	info.Fingerprint, _ = pbscommon.MasterPublicKeyFingerprint(data)
	info.Usable = true
	return info
}

func masterKeyInfoFrom(m map[string]interface{}) MasterKeyInfo {
	return MasterKeyInfo{Path: str(m, "path"), Fingerprint: str(m, "fingerprint"), Reason: str(m, "reason"), Usable: boolean(m, "usable"), Length: int(num(m, "length"))}
}

// masterPublicName is the keys folder's name for a master public key, as the
// app names it (gui/master_key.go masterPublicFileName).
func masterPublicName(data []byte) (string, error) {
	fp, err := pbscommon.MasterPublicKeyFingerprint(data)
	if err != nil {
		return "", err
	}
	return "master-public-" + strings.ReplaceAll(fp, ":", "") + ".pem", nil
}

func keyCopySnapshotsOf(manifests []pbscommon.BackupManifest) []SnapshotInfo {
	out := []SnapshotInfo{}
	for i := range manifests {
		if pbscommon.ManifestHasKeyCopy(&manifests[i]) {
			out = append(out, manifestToInfo(manifests[i]))
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out
}

func (b *serviceBackend) KeyFileData(path string) ([]byte, error) {
	var raw []byte
	if err := b.c.Call("EncryptionKeyFileData", &raw, path); err != nil {
		return nil, err
	}
	return raw, nil
}

func (b *serviceBackend) ChangeKeyPassphrase(path, oldPassphrase, newPassphrase string) (KeyInfo, error) {
	var raw map[string]interface{}
	if err := b.c.Call("ChangeEncryptionKeyPassphrase", &raw, path, oldPassphrase, newPassphrase); err != nil {
		if strings.Contains(err.Error(), "unknown call") {
			return KeyInfo{}, fmt.Errorf("the service is older than this window and cannot change a passphrase: update it")
		}
		return KeyInfo{}, err
	}
	return keyInfoFrom(raw), nil
}

func (b *serviceBackend) MasterKeyInfo(path string) (MasterKeyInfo, error) {
	var raw map[string]interface{}
	err := b.c.Call("InspectMasterPublicKey", &raw, path)
	if err == nil {
		return masterKeyInfoFrom(raw), nil
	}
	if !strings.Contains(err.Error(), "unknown call") {
		return MasterKeyInfo{}, err
	}
	// An older service: read it here, if this account may.
	data, rerr := os.ReadFile(path) // #nosec G304 -- the master public key file the server names
	if rerr != nil {
		return MasterKeyInfo{Path: path, Reason: rerr.Error()}, nil
	}
	return describeMasterKey(path, data), nil
}

func (b *serviceBackend) StoreMasterPublicKey(data []byte) (MasterKeyInfo, error) {
	name, err := masterPublicName(data)
	if err != nil {
		return MasterKeyInfo{}, fmt.Errorf("not an RSA public key in PEM form: %w", err)
	}
	path, err := b.c.SaveKey(name, data)
	if err != nil {
		if !strings.Contains(err.Error(), "already exists") {
			return MasterKeyInfo{}, err
		}
		path = filepath.Join(b.keysDir, name) // the same key, stored before
	}
	return describeMasterKey(path, data), nil
}

func (b *serviceBackend) KeyCopySnapshots(serverID string) ([]SnapshotInfo, error) {
	acc, err := b.access(serverID)
	if err != nil {
		return nil, err
	}
	all, err := acc.client("host", "", time.Now()).ListSnapshots()
	if err != nil {
		return nil, err
	}
	return keyCopySnapshotsOf(all), nil
}

func (b *serviceBackend) FetchKeyCopy(serverID string, s SnapshotInfo) ([]byte, error) {
	acc, err := b.access(serverID)
	if err != nil {
		return nil, err
	}
	c := acc.client(s.Type, s.BackupID, s.Time)
	c.Connect(true, s.Type)
	defer c.Close()
	return pbscommon.FetchKeyCopy(c)
}
