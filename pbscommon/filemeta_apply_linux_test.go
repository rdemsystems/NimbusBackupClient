//go:build linux

package pbscommon

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestApplyFileMetaXattrsAndSwitches(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := unix.Setxattr(p, "user.probe", []byte("1"), 0); err != nil {
		t.Skipf("no user extended attributes here: %v", err)
	}
	_ = unix.Removexattr(p, "user.probe")
	meta := &BackupFileMeta{Entries: []FileMetaEntry{{Path: "f", Xattrs: map[string][]byte{"user.a": []byte("v")}}}}
	files := []PXARExtractedFile{{Path: p, ArchivePath: "f"}, {Path: filepath.Join(dir, "gone"), ArchivePath: "gone", Skipped: true}}

	res := ApplyFileMeta(meta, files, FileMetaApplyOptions{ACLs: true})
	if res.Applied != 0 || res.Failed != 0 {
		t.Fatalf("ACLs only: %+v", res)
	}
	if _, err := unix.Getxattr(p, "user.a", make([]byte, 8)); err == nil {
		t.Fatal("an extended attribute was set with xattrs switched off")
	}
	res = ApplyFileMeta(meta, files, FileMetaApplyOptions{Xattrs: true})
	if res.Applied != 1 || res.Failed != 0 {
		t.Fatalf("xattrs: %+v", res)
	}
	buf := make([]byte, 8)
	n, err := unix.Getxattr(p, "user.a", buf)
	if err != nil || string(buf[:n]) != "v" {
		t.Fatalf("user.a = %q, %v", buf[:n], err)
	}
	if !IsPOSIXACLXattr("system.posix_acl_default") || IsPOSIXACLXattr("user.a") {
		t.Fatal("IsPOSIXACLXattr")
	}
}
