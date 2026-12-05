//go:build !service

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"pbscommon"
)

// Opt-in end-to-end test of the server key settings (PBS_E2E=1, the test
// server of zz_e2e_directory_livetest_test.go): a backup with a master
// public key, its key recovered from the snapshot with the master private
// key through the app's own Recover and the snapshot restored with it; and
// a sign-only backup, stored unencrypted and signed, restored with the key.
// With PK_OUT set, the keys and snapshot names are left there for a check
// with the official client (the master key's passphrase is a test value).
func TestMasterKeyAndSignOnlyLive(t *testing.T) {
	if os.Getenv("PBS_E2E") == "" {
		t.Skip("set PBS_E2E=1")
	}
	liveServer(t)
	home := keyTestHome(t)
	base := t.TempDir()
	out := os.Getenv("PK_OUT")
	if out == "" {
		out = filepath.Join(base, "out")
	}
	if err := os.MkdirAll(out, 0o700); err != nil {
		t.Fatal(err)
	}
	server := &PBSServer{ID: "live", Name: "live", BaseURL: e2eBaseURL, AuthID: e2eAuthID, Secret: e2eSecret, Datastore: e2eStore, CertFingerprint: e2eFP}
	a := &App{config: &Config{PBSServers: map[string]*PBSServer{"live": server}, DefaultPBSID: "live"}}

	keyPath := filepath.Join(out, "encryption-key.json")
	if _, err := a.GenerateEncryptionKeyFile(keyPath); err != nil {
		t.Fatal(err)
	}
	pair, err := a.CreateMasterKeyPair(out, "pk-master-pass")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("master key %s, public half in %s", pair.Imported.Fingerprint, pair.Imported.Path)

	src := filepath.Join(base, "src")
	e2eBuildTree(t, src)
	want := e2eSnapshotState(t, src)
	stamp := time.Now().Unix()

	backup := func(id, mode, master string) *BackupStatus {
		c := &Config{EncryptionKeyFile: keyPath, CryptMode: mode, MasterPubkeyFile: master}
		if err := c.unlockCrypt(false); err != nil {
			t.Fatal(err)
		}
		if err := c.applyKeyOptions(); err != nil {
			t.Fatal(err)
		}
		var rs *BackupStatus
		err := RunBackupInline(BackupOptions{
			BaseURL: e2eBaseURL, AuthID: e2eAuthID, Secret: e2eSecret, Datastore: e2eStore, CertFingerprint: e2eFP,
			BackupObjects: []string{src}, BackupID: id, BackupType: "host", Kind: "directory",
			Compression: "fastest", Crypt: c.Crypt, SignKey: c.signKey, RSAEncryptedKey: c.rsaEncryptedKey,
			OnResult: func(s *BackupStatus) { rs = s },
		})
		if err != nil || rs == nil || !rs.Success() {
			t.Fatalf("backup %s: %v %+v", id, err, rs)
		}
		return rs
	}
	manifest := func(id string, at int64) (*pbscommon.BackupManifest, []byte) {
		c := a.pbsReader(server.ToConfig(), "host", id, at)
		c.Connect(true, "host")
		defer c.Close()
		raw, err := c.DownloadBlob(pbscommon.ManifestBlobName)
		if err != nil {
			t.Fatal(err)
		}
		var m pbscommon.BackupManifest
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		return &m, raw
	}
	restore := func(id string, at int64, label string, crypt *pbscommon.CryptConfig) {
		dest := filepath.Join(base, label)
		_ = os.MkdirAll(dest, 0o755)
		var verified int
		var fails []string
		err := RestoreSnapshotInline(RestoreOptions{
			BaseURL: e2eBaseURL, AuthID: e2eAuthID, Secret: e2eSecret, Datastore: e2eStore, CertFingerprint: e2eFP,
			BackupID: id, SnapshotTime: time.Unix(at, 0).UTC(), DestPath: dest,
			Mode: RestoreModeAlternateAbs, Overwrite: true, VerifyAfterRestore: true, Crypt: crypt,
			OnVerifySummary: func(v int, f []string) { verified, fails = v, f },
		})
		if err != nil || verified == 0 || len(fails) > 0 {
			t.Fatalf("restore %s: %v (%d verified, %v)", label, err, verified, fails)
		}
		e2eCompare(t, label, want, e2eSnapshotState(t, e2eFindRoot(t, dest)), "")
		t.Logf("%s: restored and compared, %d entries", label, len(want))
	}
	orig, err := pbscommon.LoadKeyFile(keyPath, nil)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Encrypted, with a key copy for the master key.
	masterID := fmt.Sprintf("pk-master-%d", stamp)
	rs := backup(masterID, "", pair.Imported.Path)
	m, _ := manifest(masterID, rs.BackupTime)
	if !pbscommon.ManifestHasKeyCopy(m) {
		t.Fatalf("no key copy in %s: %+v", masterID, m.Files)
	}
	snaps, err := a.ListKeyCopySnapshots("live")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range snaps {
		found = found || (s.BackupID == masterID && s.Unix == rs.BackupTime)
	}
	if !found {
		t.Fatalf("%s is not listed with a key copy", masterID)
	}
	rec, err := a.RecoverKeyWithMasterKey(RecoverKeyRequest{PrivateKeyFile: pair.PrivatePath, MasterPassphrase: "pk-master-pass", PBSID: "live", BackupType: "host", BackupID: masterID, Unix: rs.BackupTime})
	if err != nil {
		t.Fatal(err)
	}
	if rec.Info.Fingerprint != orig.Fingerprint() || filepath.Dir(rec.Info.Path) != filepath.Join(home, ".salvanza", "keys") {
		t.Fatalf("recovered %+v, want fingerprint %s", rec.Info, orig.Fingerprint())
	}
	recovered, err := pbscommon.LoadKeyFile(rec.Info.Path, nil)
	if err != nil {
		t.Fatal(err)
	}
	restore(masterID, rs.BackupTime, "restore-recovered-key", recovered)

	// 2. Sign-only.
	signID := fmt.Sprintf("pk-sign-%d", stamp)
	rs2 := backup(signID, "sign-only", "")
	m2, raw2 := manifest(signID, rs2.BackupTime)
	for _, f := range m2.Files {
		if f.Filename != pbscommon.ManifestBlobName && f.CryptMode != pbscommon.CryptModeSignOnly {
			t.Fatalf("%s in the sign-only snapshot has crypt mode %q", f.Filename, f.CryptMode)
		}
	}
	if m2.Unprotected.KeyFingerprint == nil || *m2.Unprotected.KeyFingerprint != orig.Fingerprint() {
		t.Fatalf("the sign-only manifest names key %v", m2.Unprotected.KeyFingerprint)
	}
	if err := pbscommon.VerifyManifestSignature(raw2, orig); err != nil {
		t.Fatalf("signature: %v", err)
	}
	otherRaw, _ := pbscommon.GenerateEncryptionKey()
	other, _ := pbscommon.NewCryptConfig(otherRaw)
	if err := pbscommon.VerifyManifestSignature(raw2, other); err == nil {
		t.Fatal("another key verified the signature")
	}
	restore(signID, rs2.BackupTime, "restore-sign-only", orig)
	restore(signID, rs2.BackupTime, "restore-sign-only-without-key", nil)

	names := fmt.Sprintf("MASTER=host/%s/%s\nSIGN=host/%s/%s\n", masterID, time.Unix(rs.BackupTime, 0).UTC().Format("2006-01-02T15:04:05Z"),
		signID, time.Unix(rs2.BackupTime, 0).UTC().Format("2006-01-02T15:04:05Z"))
	if err := os.WriteFile(filepath.Join(out, "snapshots.env"), []byte(names), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "want.txt"), []byte(fmt.Sprint(len(want))), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("left for the official client in %s:\n%s", out, names)
}
