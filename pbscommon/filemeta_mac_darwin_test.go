//go:build darwin

package pbscommon

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestMacBirthTimeAndFlags records a file's birth time and flags with the
// collector, applies them to another file, and checks stat agrees.
func TestMacBirthTimeAndFlags(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	for _, p := range []string{src, dst} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _ = exec.Command("chflags", "nouchg", src, dst).Run() })
	birth := int64(1420167845123456789) // 2015-01-02, with nanoseconds
	if err := SetMacBirthTime(src, birth); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("chflags", "hidden,nodump,uchg", src).CombinedOutput(); err != nil {
		t.Fatalf("chflags: %v: %s", err, out)
	}
	c := NewXattrCollector(dir, "h")
	fi, _ := os.Lstat(src)
	_ = c.Collect(src, fi, false)
	m, _ := c.FinalizeRaw()
	e := m.Entries[0]
	if got := CreatedToUnixNano(e.Created, e.CreatedNs); got != birth {
		t.Errorf("recorded birth %d, want %d", got, birth)
	}
	if want := uint32(UFHidden | UFNodump | UFImmutable); e.Flags != want {
		t.Errorf("recorded flags %s, want %s", MacFlagNames(e.Flags), MacFlagNames(want))
	}
	if err := SetMacBirthTime(dst, CreatedToUnixNano(e.Created, e.CreatedNs)); err != nil {
		t.Fatal(err)
	}
	if left, err := ApplyMacFlags(dst, e.Flags|UFCompressed); err != nil || left != UFCompressed {
		t.Fatalf("ApplyMacFlags: left %s, %v", MacFlagNames(left), err)
	}
	stat := func(p string) string {
		out, err := exec.Command("stat", "-t", "%s", "-f", "%FB %Sf", p).CombinedOutput()
		if err != nil {
			t.Fatalf("stat: %v: %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if a, b := stat(src), stat(dst); a != b || !strings.HasPrefix(a, "1420167845.123456789 ") {
		t.Errorf("stat differs or wrong: src %q, dst %q", a, b)
	}
}

// TestMacACLRoundTrip sets an ACL with chmod +a, reads it back through
// libSystem, applies it to a second file and compares what ls -le shows.
func TestMacACLRoundTrip(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	for _, p := range []string{src, dst} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// "deny delete" would stop the temporary folder's removal.
	t.Cleanup(func() { _ = exec.Command("chmod", "-N", src, dst).Run() })
	if txt, err := ReadMacACL(src); err != nil || txt != "" {
		t.Fatalf("no ACL yet: %q, %v", txt, err)
	}
	if out, err := exec.Command("chmod", "+a", "everyone deny delete", src).CombinedOutput(); err != nil {
		t.Skipf("chmod +a: %v: %s", err, out)
	}
	if out, err := exec.Command("chmod", "+a", "staff allow read,write,append", src).CombinedOutput(); err != nil {
		t.Fatalf("chmod +a: %v: %s", err, out)
	}
	txt, err := ReadMacACL(src)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(txt, "everyone") || !strings.Contains(txt, "deny") {
		t.Fatalf("ACL text: %q", txt)
	}
	if err := ApplyMacACL(dst, txt); err != nil {
		t.Fatal(err)
	}
	got, err := ReadMacACL(dst)
	if err != nil {
		t.Fatal(err)
	}
	if got != txt {
		t.Errorf("applied ACL differs:\n%s\nwant\n%s", got, txt)
	}
	ls := func(p string) string {
		out, err := exec.Command("ls", "-le", p).CombinedOutput()
		if err != nil {
			t.Fatalf("ls -le: %v: %s", err, out)
		}
		lines := strings.SplitN(string(out), "\n", 2)
		return lines[1] // the ACL lines, without the name line
	}
	if a, b := ls(src), ls(dst); a != b {
		t.Errorf("ls -le differs:\n%s\n%s", a, b)
	}
	// The collector records it.
	c := NewXattrCollector(dir, "h")
	fi, _ := os.Lstat(src)
	_ = c.Collect(src, fi, false)
	m, _ := c.FinalizeRaw()
	if m == nil || len(m.Entries) != 1 || m.Entries[0].MacACL != txt || m.Entries[0].Path != "src" {
		t.Errorf("collected: %+v", m)
	}
}
