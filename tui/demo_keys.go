package tui

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// The demo's key tools (keyTools): made-up answers, no real keys. The demo
// key's passphrase is "demo-pass".

var demoMasters sync.Map // path -> MasterKeyInfo

func (d *demoBackend) KeyFileData(path string) ([]byte, error) {
	k, err := d.KeyInfo(path)
	if err != nil || !k.Usable {
		return nil, fmt.Errorf("not a usable key file: %s", k.Reason)
	}
	return []byte(`{"kdf":null,"created":"` + k.Created + `","modified":"` + k.Created + `","data":"ZGVtbw==","fingerprint":"` + k.Fingerprint + `"}`), nil
}

func (d *demoBackend) ChangeKeyPassphrase(path, oldPassphrase, newPassphrase string) (KeyInfo, error) {
	k, err := d.KeyInfo(path)
	if err != nil || !k.Usable {
		return KeyInfo{}, fmt.Errorf("not a usable key file: %s", k.Reason)
	}
	if !k.PassphraseProtected {
		return KeyInfo{}, errors.New("this key has no passphrase to change")
	}
	if oldPassphrase != "demo-pass" {
		return KeyInfo{}, errors.New("the current passphrase does not unlock the key: incorrect password")
	}
	if len(newPassphrase) < 5 {
		return KeyInfo{}, errors.New("the passphrase must have at least 5 characters")
	}
	return k, nil
}

func (d *demoBackend) MasterKeyInfo(path string) (MasterKeyInfo, error) {
	if v, ok := demoMasters.Load(path); ok {
		return v.(MasterKeyInfo), nil
	}
	return MasterKeyInfo{Path: path, Reason: "file not found or not readable"}, nil
}

func (d *demoBackend) StoreMasterPublicKey(data []byte) (MasterKeyInfo, error) {
	name, err := masterPublicName(data)
	if err != nil {
		return MasterKeyInfo{}, fmt.Errorf("not an RSA public key in PEM form: %w", err)
	}
	info := describeMasterKey("keys/"+name, data)
	demoMasters.Store(info.Path, info)
	return info, nil
}

func (d *demoBackend) KeyCopySnapshots(serverID string) ([]SnapshotInfo, error) {
	now := time.Now().Truncate(time.Hour)
	return []SnapshotInfo{
		{Type: "host", BackupID: "DESKTOP-01", Time: now.Add(-2 * time.Hour), Archives: []string{"backup.pxar.didx"}, Encrypted: true},
		{Type: "host", BackupID: "DESKTOP-01", Time: now.Add(-26 * time.Hour), Archives: []string{"backup.pxar.didx"}, Encrypted: true},
	}, nil
}

func (d *demoBackend) FetchKeyCopy(serverID string, s SnapshotInfo) ([]byte, error) {
	if !strings.HasPrefix(s.BackupID, "DESKTOP") {
		return nil, errors.New("this snapshot holds no copy of its key")
	}
	return nil, errors.New("the demo has no real key copies: try this with the service")
}
