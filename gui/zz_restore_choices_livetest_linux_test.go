//go:build linux && !service

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
	"pbscommon"
)

const haveLinkForTest = true

// choicesTree writes the test tree with the details the options are about:
// a mode, a user extended attribute, a POSIX ACL (with setfacl) and, as
// root, an owner.
func choicesTree(t *testing.T, src string) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(src, "sub"), 0o750))
	a := filepath.Join(src, "a.txt")
	must(os.WriteFile(a, []byte("alpha\n"), 0o640))
	must(os.WriteFile(filepath.Join(src, "sub", "b.conf"), []byte("beta\n"), 0o600))
	must(os.Symlink("a.txt", filepath.Join(src, "lnk")))
	must(unix.Setxattr(a, "user.wpr", []byte("x"), 0))
	if out, err := exec.Command("setfacl", "-m", "u:12345:r", a).CombinedOutput(); err != nil {
		t.Fatalf("setfacl: %v %s", err, out)
	}
	if os.Geteuid() == 0 {
		must(os.Lchown(a, 1234, 1234))
	}
	must(os.Chmod(a, 0o640)) // after setfacl, which sets the group bits
	for _, p := range []string{a, filepath.Join(src, "sub", "b.conf")} {
		must(os.Chtimes(p, choicesTime, choicesTime))
	}
}

// choicesCheck checks a.txt as restored under root with choices c.
func choicesCheck(t *testing.T, label, root string, c pbscommon.RestoreChoices) {
	t.Helper()
	a := filepath.Join(root, "a.txt")
	_, aclErr := getxattrForTest(a, "system.posix_acl_access")
	if hasACL := aclErr == nil; hasACL == c.IgnoreACLs {
		t.Errorf("%s: POSIX ACL present %v (ACLs left out: %v)", label, hasACL, c.IgnoreACLs)
	}
	v, xerr := getxattrForTest(a, "user.wpr")
	if hasX := xerr == nil && string(v) == "x"; hasX == c.IgnoreXattrs {
		t.Errorf("%s: user.wpr present %v (attributes left out: %v)", label, hasX, c.IgnoreXattrs)
	}
	fi, err := os.Lstat(a)
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	mask := syscall.Umask(0)
	syscall.Umask(mask)
	switch {
	case c.IgnorePermissions && fi.Mode().Perm() != 0o666&^os.FileMode(mask):
		t.Errorf("%s: mode %04o, want the default %04o", label, fi.Mode().Perm(), 0o666&^os.FileMode(mask))
	case !c.IgnorePermissions && !c.IgnoreACLs && fi.Mode().Perm() != 0o640:
		t.Errorf("%s: mode %04o, want 0640", label, fi.Mode().Perm())
	}
	if os.Geteuid() == 0 {
		uid := fi.Sys().(*syscall.Stat_t).Uid
		if want := map[bool]uint32{true: 0, false: 1234}[c.IgnoreOwnership]; uid != want {
			t.Errorf("%s: owner %d, want %d", label, uid, want)
		}
	}
	checkTime(t, label, a, c.NoTimes)
	checkTime(t, label, filepath.Join(root, "sub", "b.conf"), c.NoTimes)
}
