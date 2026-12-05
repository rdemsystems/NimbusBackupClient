//go:build windows

package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"machinebackuplib"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/salvanza/salvanza_client/gui/imagefs"
	"pbscommon"
)

// Opt-in (PBS_META_SRC, the folder on a test volume that was made by
// scripts\make-meta-volume.ps1 or the like, such as M:\meta, plus the
// PBS_LIVE_ variables of a test PBS; run elevated): backs up the disk of that
// volume as a machine backup (PBS_META_DISK, its number; or PBS_META_ID, a
// group made before), restores the folder from the disk image with the app's
// image restore code once for each of the restore choices on and off, and
// compares every file, folder and link with the source, element by element
// (permissions, owner, alternate data streams, extended attributes,
// attributes, compression, sparse files, times, links, EFS files).
func TestLiveImageMeta(t *testing.T) {
	src := os.Getenv("PBS_META_SRC")
	if src == "" {
		t.Skip("set PBS_META_SRC (and PBS_META_DISK or PBS_META_ID) and the PBS_LIVE_ variables")
	}
	liveServer(t)
	id := os.Getenv("PBS_META_ID")
	if id == "" {
		disk := os.Getenv("PBS_META_DISK")
		if disk == "" {
			t.Fatal("set PBS_META_DISK or PBS_META_ID")
		}
		setMetaEAs(t, src)
		id = fmt.Sprintf("win-image-meta-%d", time.Now().Unix())
		start := time.Now()
		_, err := machinebackuplib.Backup(&machinebackuplib.Config{
			BaseURL: e2eBaseURL, CertFingerprint: e2eFP, AuthID: e2eAuthID, Secret: e2eSecret,
			Datastore: e2eStore, BackupID: id, BackupType: "host", BackupDevices: []string{`\\.\PhysicalDrive` + disk},
		}, func(p float64, m string) bool { return false })
		if err != nil {
			t.Fatalf("machine backup: %v", err)
		}
		t.Logf("META_BACKUP_ID %s (backed up in %v)", id, time.Since(start).Round(time.Millisecond))
	}

	base := RestoreOptions{BaseURL: e2eBaseURL, CertFingerprint: e2eFP, AuthID: e2eAuthID, Secret: e2eSecret, Datastore: e2eStore, BackupID: id}
	snaps, err := ListSnapshotsInline(base.BaseURL, base.AuthID, base.Secret, "", "", base.Datastore, "", base.CertFingerprint, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range snaps {
		if s.BackupID == id && s.BackupTime.After(base.SnapshotTime) {
			base.SnapshotTime = s.BackupTime
		}
	}
	entries, err := ListSnapshotContentsInline(base, "", true)
	if err != nil {
		t.Fatal(err)
	}
	vol := ""
	for _, e := range entries {
		if strings.HasSuffix(e.Path, "/meta") && e.IsDir && strings.Count(e.Path, "/") == 1 {
			vol = strings.TrimSuffix(e.Path, "/meta")
		}
	}
	if vol == "" {
		t.Fatalf("no volume of snapshot %s has a folder named meta", id)
	}
	t.Logf("snapshot %s %v, volume %s", id, base.SnapshotTime, vol)

	root := filepath.Join(`C:\pbstest\agent-win-image`, "out-app")
	need := []string{"content", "link", "permissions (DACL)", "owner", "alternate data streams", "extended attributes", "attributes",
		"compression", "compression (on disk)", "sparse flag", "sparse holes", "modification time", "creation time", "efs file refused"}
	variants := []struct {
		name    string
		choices pbscommon.RestoreChoices
		picks   []string // volume-relative; none: the whole meta folder
	}{
		{name: "all on"},
		{name: "ACLs off", choices: pbscommon.RestoreChoices{IgnoreACLs: true}},
		{name: "owners off", choices: pbscommon.RestoreChoices{IgnoreOwnership: true}},
		{name: "streams and EAs off", choices: pbscommon.RestoreChoices{IgnoreXattrs: true}},
		{name: "attributes off", choices: pbscommon.RestoreChoices{IgnorePermissions: true}},
		{name: "times off", choices: pbscommon.RestoreChoices{NoTimes: true}},
		{name: "all off", choices: pbscommon.RestoreChoices{IgnoreACLs: true, IgnoreXattrs: true, IgnoreOwnership: true, IgnorePermissions: true, NoTimes: true}},
		{name: "picked files", picks: []string{"meta/acl/prot.txt", "meta/ads/withads.txt", "meta/sparse/sparse.bin", "meta/comp/compfile.txt", "meta/links/flink", "meta/efs/secret.txt"}},
	}
	for vi, v := range variants {
		dest := filepath.Join(root, fmt.Sprintf("v%d", vi))
		wipeDir(dest)
		if err := os.MkdirAll(dest, 0o755); err != nil {
			t.Fatal(err)
		}
		opts := base
		opts.DestPath = dest
		opts.Mode = RestoreModeAlternateAbs
		ch := v.choices
		restoreChoicesInto(&opts, &ch)
		if v.picks == nil {
			opts.IncludePaths = []string{vol + "/meta"}
		}
		for _, p := range v.picks {
			opts.IncludePaths = append(opts.IncludePaths, vol+"/"+p)
		}
		var extracted []pbscommon.PXARExtractedFile
		opts.OnExtracted = func(x []pbscommon.PXARExtractedFile) { extracted = x }
		rerr := RestoreSnapshotInline(opts)
		// The EFS file is the one file that may fail.
		for _, x := range extracted {
			if x.Skipped && !x.Expected {
				if strings.Contains(x.Path, "secret.txt") && x.SkipReason == imagefs.EFSReason {
					t.Logf("%s: %s refused: %s", v.name, filepath.Base(x.Path), x.SkipReason)
					continue
				}
				t.Errorf("%s: %s failed: %s", v.name, x.Path, x.SkipReason)
			}
		}
		if rerr != nil && !strings.Contains(rerr.Error(), "1 failed files") {
			t.Fatalf("%s: restore: %v", v.name, rerr)
		}
		restored := filepath.Join(dest, vol, "meta")
		w := metaWant{ACLs: !ch.IgnoreACLs, Owners: !ch.IgnoreOwnership, Streams: !ch.IgnoreXattrs, EAs: !ch.IgnoreXattrs, Attrs: !ch.IgnorePermissions, Times: !ch.NoTimes}
		tally := metaTally{}
		var keep func(string) bool
		if v.picks != nil {
			keep = func(rel string) bool {
				for _, p := range v.picks {
					if "meta/"+rel == p { // the folders above stay as new ones
						return true
					}
				}
				return false
			}
		}
		checkMeta(t, src, restored, w, tally, keep)
		if v.name == "all on" {
			tally.report(t, v.name, need...)
		} else {
			tally.report(t, v.name)
		}
	}
}

// setMetaEAs puts NTFS extended attributes on a file and a folder of the test
// volume (the setup script has no way to).
func setMetaEAs(t *testing.T, src string) {
	t.Helper()
	eas := []pbscommon.EAEntry{{Name: "USER.ONE", Value: []byte("alpha")}, {Name: "USER.TWO", Value: bytes.Repeat([]byte("b"), 300)}}
	for _, p := range []string{filepath.Join(src, "ea", "withea.txt"), filepath.Join(src, "ea", "eadir")} {
		if _, _, err := pbscommon.WriteStreamsAndEAs(p, nil, eas); err != nil {
			t.Fatalf("extended attributes on %s: %v", p, err)
		}
	}
}

// wipeDir removes a restored tree whatever permissions and attributes it was
// given (best effort).
func wipeDir(dir string) {
	if _, err := os.Lstat(dir); err != nil {
		return
	}
	// Links first (the restored junction points at the source folder: takeown
	// and icacls would follow it and change the source).
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && p != dir && d.Type()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			_ = os.Remove(p)
		}
		return nil
	})
	_ = exec.Command("takeown", "/f", dir, "/r", "/d", "y").Run()
	_ = exec.Command("icacls", dir, "/grant", "*S-1-5-32-544:F", "/t", "/c", "/q").Run()
	_ = exec.Command("attrib", "-r", "-h", "-s", dir+`\*`, "/s", "/d").Run()
	_ = exec.Command("cmd", "/c", "rd", "/s", "/q", dir).Run()
	_ = os.RemoveAll(dir)
}
