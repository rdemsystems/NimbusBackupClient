//go:build windows && !service

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"pbscommon"
)

// Symbolic links need rights a test run may not have; the overwrite test
// on Windows uses files only.
const haveLinkForTest = false

// choicesTree writes the test tree with the details the options are about:
// an alternate data stream, an explicit access entry for Guests, and the
// Hidden attribute.
func choicesTree(t *testing.T, src string) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(src, "sub"), 0o755))
	a := filepath.Join(src, "a.txt")
	b := filepath.Join(src, "sub", "b.conf")
	must(os.WriteFile(a, []byte("alpha\n"), 0o644))
	must(os.WriteFile(b, []byte("beta\n"), 0o644))
	must(os.WriteFile(a+":wpr", []byte("x"), 0o644))
	if out, err := exec.Command("icacls", a, "/grant", "*S-1-5-32-546:(R)").CombinedOutput(); err != nil {
		t.Fatalf("icacls: %v %s", err, out)
	}
	for _, p := range []string{a, b} {
		must(os.Chtimes(p, choicesTime, choicesTime))
	}
	p, _ := syscall.UTF16PtrFromString(b)
	must(syscall.SetFileAttributes(p, syscall.FILE_ATTRIBUTE_HIDDEN))
}

func hiddenForTest(p string) bool {
	ptr, _ := syscall.UTF16PtrFromString(p)
	attrs, err := syscall.GetFileAttributes(ptr)
	return err == nil && attrs&syscall.FILE_ATTRIBUTE_HIDDEN != 0
}

// choicesCheck checks a.txt and sub\b.conf as restored under root with
// choices c.
func choicesCheck(t *testing.T, label, root string, c pbscommon.RestoreChoices) {
	t.Helper()
	a := filepath.Join(root, "a.txt")
	b := filepath.Join(root, "sub", "b.conf")
	out, _ := exec.Command("icacls", a).CombinedOutput()
	if hasACE := strings.Contains(string(out), "Guests"); hasACE == c.IgnoreACLs {
		t.Errorf("%s: Guests entry present %v (ACLs left out: %v)\n%s", label, hasACE, c.IgnoreACLs, out)
	}
	v, err := os.ReadFile(a + ":wpr")
	if hasStream := err == nil && string(v) == "x"; hasStream == c.IgnoreXattrs {
		t.Errorf("%s: stream present %v (streams left out: %v)", label, hasStream, c.IgnoreXattrs)
	}
	if h := hiddenForTest(b); h == c.IgnorePermissions {
		t.Errorf("%s: b.conf hidden %v (attributes left out: %v)", label, h, c.IgnorePermissions)
	}
	checkTime(t, label, a, c.NoTimes)
	checkTime(t, label, b, c.NoTimes)
}
