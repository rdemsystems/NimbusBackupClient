//go:build linux

package pbscommon

import (
	"os"
	"path/filepath"
	"strings"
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

	var log []string
	res, err := ApplyFileMeta(meta, files, FileMetaApplyOptions{ACLs: true, Log: func(s string) { log = append(log, s) }})
	if err != nil || res.Failed != 0 {
		t.Fatalf("ACLs only: %+v, %v", res, err)
	}
	if _, err := unix.Getxattr(p, "user.a", make([]byte, 8)); err == nil {
		t.Fatal("an extended attribute was set with xattrs switched off")
	}
	if len(log) == 0 || !strings.HasPrefix(log[len(log)-1], "NTFS ACLs/attributes: applied 1") {
		t.Fatalf("summary line: %q", log)
	}
	res, err = ApplyFileMeta(meta, files, FileMetaApplyOptions{Xattrs: true})
	if err != nil || res.Applied != 1 || res.Failed != 0 {
		t.Fatalf("xattrs: %+v, %v", res, err)
	}
	buf := make([]byte, 8)
	n, err := unix.Getxattr(p, "user.a", buf)
	if err != nil || string(buf[:n]) != "v" {
		t.Fatalf("user.a = %q, %v", buf[:n], err)
	}
	if !IsPOSIXACLXattr("system.posix_acl_default") || IsPOSIXACLXattr("user.a") {
		t.Fatal("IsPOSIXACLXattr")
	}

	// An entry restored with its details from the archive's own records
	// keeps from the side-car only what the archive cannot carry.
	_ = unix.Removexattr(p, "user.a")
	files[0].Meta = &EntryMeta{}
	items := FileMetaItems(meta, files)
	if len(items) != 1 || len(items[0].Entry.Xattrs) != 0 {
		t.Fatalf("items with archive records: %+v", items)
	}
}
