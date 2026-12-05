//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Opt-in (PBS_WINEFS=1) live test of the Windows file details, on a folder
// the Administrator prepared (see the scripts that go with it): encrypted (EFS)
// files, a sparse file with holes, a compressed file and folder, a file the
// administrators are denied, and an ordinary file.
//
//	PBS_EFS_SRC   the prepared folder
//	PBS_EFS_DEST  an empty folder for the restores
//	PBS_EFS_CLI   the salvanza-cli.exe that restores "with the command line"
//	PBS_EFS_TAG   names the backup group (win-efs-<tag>-<time>)
//
// It backs the folder up (classic format, and metadata change detection twice)
// and restores it through the app's code, with the command line to another
// folder, and with the command line in place over a damaged copy. The checks
// that need to open the files as the Administrator (content, certificate) are
// made afterwards by verify.ps1.
func TestWinEFSLive(t *testing.T) {
	if os.Getenv("PBS_WINEFS") == "" {
		t.Skip("set PBS_WINEFS=1")
	}
	liveServer(t)
	src := os.Getenv("PBS_EFS_SRC")
	dest := os.Getenv("PBS_EFS_DEST")
	cli := os.Getenv("PBS_EFS_CLI")
	tag := os.Getenv("PBS_EFS_TAG")
	if src == "" || dest == "" || tag == "" {
		t.Skip("set PBS_EFS_SRC, PBS_EFS_DEST and PBS_EFS_TAG")
	}
	os.RemoveAll(dest)
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	attrs := func(p string) uint32 {
		pp, _ := windows.UTF16PtrFromString(p)
		a, err := windows.GetFileAttributes(pp)
		if err != nil {
			t.Errorf("attributes of %s: %v", p, err)
		}
		return a
	}
	const (
		attrSparseBit     = 0x200
		attrCompressedBit = 0x800
		attrEncryptedBit  = 0x4000
	)
	efsFiles := []string{"efs1.txt", "efs-big.bin", filepath.Join("efsdir", "efs2.txt")}

	stamp := time.Now().Unix()
	backup := func(mode string) (*BackupStatus, string) {
		id := fmt.Sprintf("win-efs-%s-%s-%d", tag, mode, stamp) // one group per mode: the second metadata run has a previous snapshot
		var rs *BackupStatus
		err := RunBackupInline(BackupOptions{
			BaseURL: e2eBaseURL, AuthID: e2eAuthID, Secret: e2eSecret, Datastore: e2eStore, CertFingerprint: e2eFP,
			BackupObjects: []string{src}, BackupID: id, BackupType: "host", Kind: "directory",
			Compression: "fastest", ChangeDetectionMode: mode, UseVSS: os.Getenv("PBS_EFS_VSS") != "",
			OnResult: func(s *BackupStatus) { rs = s },
		})
		if err != nil || rs == nil || !rs.Success() {
			t.Fatalf("%s backup: %v %+v", mode, err, rs)
		}
		if len(rs.SkippedReadError) != 0 {
			t.Errorf("%s backup: files not read: %+v", mode, rs.SkippedReadError)
		}
		if rs.EFSFiles != uint64(len(efsFiles)) {
			t.Errorf("%s backup: EFSFiles = %d, want %d", mode, rs.EFSFiles, len(efsFiles))
		}
		t.Logf("%s backup %s: outcome=%s efs_files=%d", mode, id, rs.Outcome, rs.EFSFiles)
		time.Sleep(1100 * time.Millisecond)
		return rs, id
	}
	legacy, legacyID := backup("legacy")
	backup("metadata")
	meta2, metaID2 := backup("metadata") // the second run reuses what it may, never an EFS file
	if meta2.ReusedFiles == 0 {
		t.Errorf("the second metadata run reused no file: the reuse path was not exercised")
	}
	t.Logf("second metadata run reused %d files", meta2.ReusedFiles)

	guiRestore := func(label, id string, snap int64) string {
		out := filepath.Join(dest, label)
		if err := os.MkdirAll(out, 0o755); err != nil {
			t.Fatal(err)
		}
		err := RestoreSnapshotInline(RestoreOptions{
			BaseURL: e2eBaseURL, AuthID: e2eAuthID, Secret: e2eSecret, Datastore: e2eStore, CertFingerprint: e2eFP,
			BackupID: id, SnapshotTime: time.Unix(snap, 0).UTC(), DestPath: out,
			Mode: RestoreModeAlternateAbs, Overwrite: true, RestoreACLs: true,
		})
		if err != nil {
			t.Errorf("%s: restore: %v", label, err)
		}
		// The folder the restore made: the one that holds plain.txt.
		root := out
		filepath.Walk(out, func(p string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() && info.Name() == "plain.txt" {
				root = filepath.Dir(p)
			}
			return nil
		})
		return root
	}
	cliRestore := func(label, id string, snap int64, target string, extra ...string) {
		if cli == "" {
			t.Log("PBS_EFS_CLI not set: command line restore skipped")
			return
		}
		args := []string{"restore", "-baseurl", e2eBaseURL, "-datastore", e2eStore, "-authid", e2eAuthID, "-certfingerprint", e2eFP}
		args = append(args, extra...)
		args = append(args, "host/"+id+"/"+time.Unix(snap, 0).UTC().Format("2006-01-02T15:04:05Z"), "c__pbstest_win-efs_src.pxar", target)
		cmd := exec.Command(cli, args...)
		cmd.Env = append(os.Environ(), "PBS_PASSWORD="+e2eSecret)
		out, err := cmd.CombinedOutput()
		t.Logf("%s: salvanza-cli restore: err=%v\n%s", label, err, strings.TrimSpace(string(out)))
		if err != nil {
			t.Errorf("%s: command line restore failed: %v", label, err)
		}
		if !strings.Contains(string(out), "encrypted (EFS) files restored in their encrypted form") {
			t.Errorf("%s: the restore did not report the encrypted files", label)
		}
	}

	check := func(label, root string) {
		t.Helper()
		for _, rel := range []string{"plain.txt", "comp.txt", "sparse.bin", "locked.txt", filepath.Join("compdir", "inside.txt")} {
			if _, err := os.Stat(filepath.Join(root, rel)); err != nil && !os.IsPermission(err) {
				t.Errorf("%s: %s missing: %v", label, rel, err)
			}
		}
		if a := attrs(filepath.Join(root, "comp.txt")); a&attrCompressedBit == 0 {
			t.Errorf("%s: comp.txt not compressed (attrs %#x)", label, a)
		}
		if a := attrs(filepath.Join(root, "compdir")); a&attrCompressedBit == 0 {
			t.Errorf("%s: compdir not compressed (attrs %#x)", label, a)
		}
		if a := attrs(filepath.Join(root, "compdir", "inside.txt")); a&attrCompressedBit == 0 {
			t.Errorf("%s: compdir\\inside.txt not compressed (attrs %#x)", label, a)
		}
		if a := attrs(filepath.Join(root, "sparse.bin")); a&attrSparseBit == 0 {
			t.Errorf("%s: sparse.bin not sparse (attrs %#x)", label, a)
		}
		for _, rel := range efsFiles {
			if a := attrs(filepath.Join(root, rel)); a&attrEncryptedBit == 0 {
				t.Errorf("%s: %s is not encrypted (attrs %#x)", label, rel, a)
			}
			if _, err := os.Stat(filepath.Join(root, rel) + ".efs"); err == nil {
				t.Errorf("%s: %s.efs written next to a file restored encrypted", label, rel)
			}
		}
		t.Logf("%s: checked %s", label, root)
	}

	check("gui-legacy", guiRestore("gui-legacy", legacyID, legacy.BackupTime))
	check("gui-metadata", guiRestore("gui-metadata", metaID2, meta2.BackupTime))
	cliDir := filepath.Join(dest, "cli-other")
	cliRestore("cli-other", legacyID, legacy.BackupTime, cliDir)
	check("cli-other", cliDir)

	// In place: damage the folder, then restore over it with the command line.
	for _, rel := range []string{"efs1.txt", filepath.Join("efsdir", "efs2.txt"), "comp.txt"} {
		if err := os.Remove(filepath.Join(src, rel)); err != nil {
			t.Fatalf("damage %s: %v", rel, err)
		}
	}
	if err := os.WriteFile(filepath.Join(src, "plain.txt"), []byte("changed after the backup"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliRestore("cli-inplace", legacyID, legacy.BackupTime, src, "-overwrite", "-allow-existing-dirs")
	check("cli-inplace", src)
	if b, err := os.ReadFile(filepath.Join(src, "plain.txt")); err != nil || string(b) != "plain file content\r\n" {
		t.Errorf("in place: plain.txt = %q, %v", b, err)
	}
	// Left for the checks made as the Administrator and the Linux restore.
	if err := os.WriteFile(filepath.Join(dest, "snapshot.txt"),
		[]byte(fmt.Sprintf("host/%s/%s\n", legacyID, time.Unix(legacy.BackupTime, 0).UTC().Format("2006-01-02T15:04:05Z"))), 0o644); err != nil {
		t.Error(err)
	}
}
