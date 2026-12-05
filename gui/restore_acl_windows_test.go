//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
	"pbscommon"
)

// These tests use real files on NTFS and no server.

func currentUserSID(t *testing.T) string {
	t.Helper()
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	return u.User.Sid.String()
}

// setTestDACL puts the DACL of sddl on path, protected from inheritance or
// inheriting.
func setTestDACL(t *testing.T, path, sddl string, protected bool) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	var si windows.SECURITY_INFORMATION = windows.DACL_SECURITY_INFORMATION | windows.UNPROTECTED_DACL_SECURITY_INFORMATION
	if protected {
		si = windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, si, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
}

func daclOf(t *testing.T, path string) (sddl string, protected bool) {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	control, _, err := sd.Control()
	if err != nil {
		t.Fatal(err)
	}
	return sd.String(), control&windows.SE_DACL_PROTECTED != 0
}

// everyoneACE: an entry for Everyone, which none of the private DACLs has.
const everyoneACE = ";;;WD)"

func mkTree(t *testing.T, root string, dirs []string, files ...string) {
	t.Helper()
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(root, f), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// collectTree records root and everything below it as a backup does.
func collectTree(t *testing.T, root string) *BackupFileMeta {
	t.Helper()
	c := NewNTFSMetaCollector(root, "h")
	err := filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		return c.Collect(p, fi, fi.IsDir())
	})
	if err != nil {
		t.Fatal(err)
	}
	meta, err := c.FinalizeRaw()
	if err != nil || meta == nil {
		t.Fatalf("FinalizeRaw: %v %v", meta, err)
	}
	return meta
}

func applyACLItems(t *testing.T, meta *BackupFileMeta, files []pbscommon.PXARExtractedFile) {
	t.Helper()
	for _, it := range aclItems(meta, files) {
		if err := applyNTFSMetadata(it.Path, it.Entry, it.SDDLs); err != nil {
			t.Errorf("%s: %v", it.Path, err)
		}
	}
}

// A private folder restored into one open to everyone stays private, and so
// do its files, which only have inherited permissions.
func TestRestoreACLPrivateTopFolder(t *testing.T) {
	me := currentUserSID(t)
	src, base := filepath.Join(t.TempDir(), "private"), t.TempDir()
	mkTree(t, src, []string{"."})
	setTestDACL(t, src, "D:(A;OICI;FA;;;"+me+")", true)
	mkTree(t, src, []string{"sub"}, "f.txt", `sub\g.txt`)
	meta := collectTree(t, src)

	setTestDACL(t, base, "D:(A;OICI;FA;;;"+me+")(A;OICI;FR;;;WD)", true)
	dst := filepath.Join(base, "restored")
	mkTree(t, dst, []string{"sub"}, "f.txt", `sub\g.txt`)
	if s, _ := daclOf(t, filepath.Join(dst, "f.txt")); !strings.Contains(s, everyoneACE) {
		t.Fatalf("set-up: f.txt should inherit Everyone before the restore: %s", s)
	}
	applyACLItems(t, meta, []pbscommon.PXARExtractedFile{
		{Path: filepath.Join(dst, "f.txt"), ArchivePath: "f.txt"},
		{Path: filepath.Join(dst, "sub"), ArchivePath: "sub", IsDir: true},
		{Path: filepath.Join(dst, "sub", "g.txt"), ArchivePath: "sub/g.txt"},
		{Path: dst, ArchivePath: pbscommon.ArchiveTopPath, IsDir: true},
	})
	for _, p := range []string{".", "f.txt", "sub", `sub\g.txt`} {
		s, protected := daclOf(t, filepath.Join(dst, p))
		if strings.Contains(s, everyoneACE) {
			t.Errorf("%s is open to everyone: %s", p, s)
		}
		if p == "." && !protected {
			t.Errorf("the top folder inherits again: %s", s)
		}
	}
}

// Restoring one file leaves the permissions of the folder it goes into, and
// of the other files there, as they are now.
func TestRestoreACLKeepsExistingParents(t *testing.T) {
	me := currentUserSID(t)
	root := t.TempDir()
	dir := filepath.Join(root, "dir")
	mkTree(t, root, []string{"dir"})
	setTestDACL(t, dir, "D:(A;OICI;FA;;;"+me+")(A;OICI;FR;;;WD)", true)
	mkTree(t, root, nil, `dir\f.txt`, `dir\other.txt`)
	meta := collectTree(t, root)

	// Closed since the backup.
	setTestDACL(t, dir, "D:(A;OICI;FA;;;"+me+")", true)
	before, _ := daclOf(t, dir)
	applyACLItems(t, meta, []pbscommon.PXARExtractedFile{
		{Path: dir, ArchivePath: "dir", IsDir: true, Existed: true, KeepOwnTime: true},
		{Path: filepath.Join(dir, "f.txt"), ArchivePath: "dir/f.txt"},
	})
	if after, _ := daclOf(t, dir); after != before {
		t.Errorf("the folder's permissions changed:\n  before %s\n  after  %s", before, after)
	}
	for _, f := range []string{"f.txt", "other.txt"} {
		if s, _ := daclOf(t, filepath.Join(dir, f)); strings.Contains(s, everyoneACE) {
			t.Errorf("%s is open to everyone again: %s", f, s)
		}
	}
}

// TestACLGaps records what is not handled yet. Like TestRestoreGaps it
// passes either way: it is a record, not a check.
func TestACLGaps(t *testing.T) {
	me := currentUserSID(t)
	report := func(open bool, what string) {
		if open {
			t.Logf("GAP: %s", what)
		} else {
			t.Logf("closed, make it a check: %s", what)
		}
	}

	// An account of this computer recorded as an alias ("LA", its built-in
	// Administrator) means another account on another computer.
	t.Run("aliases", func(t *testing.T) {
		if !strings.HasPrefix(me, "S-1-5-21-") {
			t.Skip("not run as an ordinary account: ", me)
		}
		admin := me[:strings.LastIndexByte(me, '-')] + "-500"
		root := t.TempDir()
		mkTree(t, root, nil, "f.txt")
		setTestDACL(t, filepath.Join(root, "f.txt"), "D:(A;;FA;;;"+me+")(A;;FR;;;"+admin+")", true)
		meta := collectTree(t, root)
		s := meta.SDDLs[buildFileMetaIndex(meta)["f.txt"].SDDLIdx]
		report(!strings.Contains(s, admin), "accounts are recorded as aliases: "+s)
	})

	// Inheritance cut since the backup.
	t.Run("unprotect", func(t *testing.T) {
		root := t.TempDir()
		f := filepath.Join(root, "f.txt")
		mkTree(t, root, nil, "f.txt")
		meta := collectTree(t, root)
		setTestDACL(t, f, "D:(A;;FA;;;"+me+")", true)
		applyACLItems(t, meta, []pbscommon.PXARExtractedFile{{Path: f, ArchivePath: "f.txt"}})
		s, protected := daclOf(t, f)
		report(protected, "a file that inherited does not inherit again: "+s)
	})

	// A top folder that is private only through the folder above it, which is
	// not in the backup: its own inherited entries are not put back.
	t.Run("inherited top", func(t *testing.T) {
		parent, base := t.TempDir(), t.TempDir()
		setTestDACL(t, parent, "D:(A;OICI;FA;;;"+me+")", true)
		src := filepath.Join(parent, "src")
		mkTree(t, src, []string{"."}, "f.txt")
		meta := collectTree(t, src)
		setTestDACL(t, base, "D:(A;OICI;FA;;;"+me+")(A;OICI;FR;;;WD)", true)
		dst := filepath.Join(base, "dst")
		mkTree(t, dst, []string{"."}, "f.txt")
		applyACLItems(t, meta, []pbscommon.PXARExtractedFile{
			{Path: dst, ArchivePath: pbscommon.ArchiveTopPath, IsDir: true},
			{Path: filepath.Join(dst, "f.txt"), ArchivePath: "f.txt"},
		})
		s, _ := daclOf(t, filepath.Join(dst, "f.txt"))
		report(strings.Contains(s, everyoneACE), "permissions inherited from above the backed up folder are lost: "+s)
	})
}
