package pbscommon

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"runtime"
	"testing"
)

// The choices map onto the reader's and the side-car's options as
// salvanza-cli restore always mapped its flags.
func TestRestoreChoicesMapping(t *testing.T) {
	var c RestoreChoices
	if m := c.EntryMeta(); !m.Xattrs || !m.Attributes || m.NoACLs || m.NoPlainXattrs {
		t.Errorf("defaults: %+v", m)
	}
	a := c.MetaApply()
	if !a.ACLs || !a.Xattrs || !a.Attrs || !a.Streams || a.KeepNewTimes {
		t.Errorf("defaults apply: %+v", a)
	}
	if want := runtime.GOOS == "windows" || runtime.GOOS == "darwin"; a.Created != want {
		t.Errorf("creation time %v, want %v", a.Created, want)
	}
	c = RestoreChoices{IgnoreACLs: true, IgnoreXattrs: true, IgnorePermissions: true, NoTimes: true, IgnoreOwnership: true}
	if m := c.EntryMeta(); !m.NoACLs || !m.NoPlainXattrs || !m.Xattrs {
		t.Errorf("ignore: %+v", m)
	}
	a = c.MetaApply()
	if a.ACLs || a.Xattrs || a.Attrs || a.Streams || a.Created || !a.KeepNewTimes {
		t.Errorf("ignore apply: %+v", a)
	}
	if c.Owners() {
		t.Error("owners put back although left out")
	}
}

func TestOverwriteKinds(t *testing.T) {
	cases := []struct {
		k               OverwriteKinds
		any, everything bool
	}{
		{OverwriteKinds{}, false, false},
		{OverwriteAll(), true, true},
		{OverwriteKinds{Files: true}, true, false},
		{OverwriteKinds{Files: true, Symlinks: true}, true, true},
		{OverwriteKinds{Hardlinks: true}, true, false},
	}
	for _, c := range cases {
		if c.k.Any() != c.any || c.k.Everything() != c.everything {
			t.Errorf("%+v: any %v everything %v", c.k, c.k.Any(), c.k.Everything())
		}
	}
	// The JSON the app sends.
	var k OverwriteKinds
	if err := json.Unmarshal([]byte(`{"files":true,"hardlinks":true}`), &k); err != nil || !k.Files || k.Symlinks || !k.Hardlinks {
		t.Fatalf("%+v %v", k, err)
	}
}

func TestCheckManifestKeyRaw(t *testing.T) {
	key := make([]byte, 32)
	c, _ := NewCryptConfig(key)
	fp := c.Fingerprint()
	var m BackupManifest
	m.Unprotected.KeyFingerprint = &fp
	raw, _ := json.Marshal(m)
	if err := CheckManifestKeyRaw(raw, c); err != nil {
		t.Fatal(err)
	}
	if err := CheckManifestKeyRaw(raw, nil); err != nil {
		t.Fatal("a restore without a key was refused")
	}
	key[0] = 1
	other, _ := NewCryptConfig(key)
	if err := CheckManifestKeyRaw(raw, other); err == nil {
		t.Fatal("a wrong key was taken")
	}
	// An encrypted snapshot: the same refusal as CheckArchiveKey gives.
	m.Files = []File{{Filename: "root.pxar.didx", CryptMode: CryptModeEncrypt}}
	raw, _ = json.Marshal(m)
	var ke *SnapshotKeyError
	if err := CheckManifestKeyRaw(raw, other); !errors.As(err, &ke) || ke.GivenKey != other.Fingerprint() || ke.SnapshotKey != fp {
		t.Fatalf("encrypted, wrong key: %v", err)
	}
	// A plain snapshot (no fingerprint, no signature) with a key: passes.
	if err := CheckManifestKeyRaw([]byte(`{"backup-id":"x"}`), other); err != nil {
		t.Fatal(err)
	}
	// A signed manifest whose signature is not this key's.
	if err := CheckManifestKeyRaw([]byte(`{"backup-id":"x","signature":"00"}`), other); err == nil {
		t.Fatal("a wrong signature was taken")
	}
}

func TestCheckRestoreTarget(t *testing.T) {
	dir := t.TempDir()
	if err := CheckRestoreTarget(dir+"/missing", false); err != nil {
		t.Fatal(err)
	}
	if err := CheckRestoreTarget(dir, false); err != nil {
		t.Fatal("an empty folder was refused")
	}
	if err := os.WriteFile(dir+"/x", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := CheckRestoreTarget(dir, false); err == nil {
		t.Fatal("a folder with something in it was taken")
	}
	if err := CheckRestoreTarget(dir, true); err != nil {
		t.Fatal(err)
	}
	if err := CheckRestoreTarget(dir+"/x", true); err == nil {
		t.Fatal("a file was taken as the target")
	}
}

func TestRestoreSelectionAndArchives(t *testing.T) {
	got, err := RestoreSelection([]string{"etc/hosts", "/var/"}, func() ([]RestoreEntry, error) {
		t.Fatal("plain paths listed the archive")
		return nil, nil
	})
	if err != nil || !reflect.DeepEqual(got, []string{"etc/hosts", "var"}) {
		t.Fatalf("plain: %q %v", got, err)
	}
	list := []RestoreEntry{{"etc", true}, {"etc/a.conf", false}, {"etc/b.txt", false}, {"x.conf", false}}
	got, _ = RestoreSelection([]string{"*.conf"}, func() ([]RestoreEntry, error) { return list, nil })
	if !reflect.DeepEqual(got, []string{"etc/a.conf", "x.conf"}) {
		t.Fatalf("pattern: %q", got)
	}
	if got, _ := RestoreSelection(nil, nil); got != nil {
		t.Fatal("no patterns should mean everything (nil)")
	}
	// Two folders of one snapshot, each its own archive root: an anchored
	// pattern matches from each folder's own root.
	tree := []RestoreEntry{
		{"Docs", true}, {"Docs/etc", true}, {"Docs/etc/a.conf", false}, {"Docs/b.txt", false},
		{"Home", true}, {"Home/etc", true}, {"Home/etc/c.conf", false},
	}
	got = SelectInArchives(tree, []string{"etc/*.conf"})
	if !reflect.DeepEqual(got, []string{"Docs/etc/a.conf", "Home/etc/c.conf"}) {
		t.Fatalf("per folder: %q", got)
	}
	got = SelectInArchives(tree, []string{"*.txt", "!b.txt"})
	if len(got) != 0 {
		t.Fatalf("excluded again: %q", got)
	}
	if SelectInArchives(tree, []string{" "}) != nil {
		t.Fatal("a blank pattern selected something")
	}
}
