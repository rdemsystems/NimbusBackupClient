//go:build darwin

package pbscommon

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

// TestMacXattrsSidecar reads tags, quarantine and a resource fork larger
// than a pxar record, keeps the right ones in the side-car with and without
// the archive carrying attributes, and applies them keeping the mtime.
func TestMacXattrsSidecar(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	for _, p := range []string{src, dst} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	big := make([]byte, 200*1024)
	for i := range big {
		big[i] = byte(i * 7)
	}
	if err := os.WriteFile(src+"/..namedfork/rsrc", big, 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("xattr", "-w", "com.apple.quarantine", "0083;6751e0a0;Safari;", src).CombinedOutput(); err != nil {
		t.Fatalf("xattr: %v: %s", err, out)
	}
	if out, err := exec.Command("xattr", "-w", "com.apple.metadata:_kMDItemUserTags", "x", src).CombinedOutput(); err != nil {
		t.Fatalf("xattr: %v: %s", err, out)
	}
	xs, problems, err := readMacXattrs(src)
	if err != nil || len(problems) > 0 {
		t.Fatalf("readMacXattrs: %v %v", err, problems)
	}
	var names []string
	for _, x := range xs {
		names = append(names, x.name)
	}
	if strings.Join(names, " ") != "com.apple.ResourceFork com.apple.metadata:_kMDItemUserTags com.apple.quarantine" || len(xs[0].value) != len(big) {
		t.Fatalf("read %v (fork %d bytes)", names, len(xs[0].value))
	}
	defer func(v bool) { macXattrsInArchive = v }(macXattrsInArchive)
	for _, inArchive := range []bool{false, true} {
		macXattrsInArchive = inArchive
		var e FileMetaEntry
		budget := int64(MaxStreamBytesTotal)
		collectMacSidecarXattrs(&e, xs, &budget)
		want := 3
		if inArchive {
			want = 1 // only the fork, over the record size
		}
		if len(e.MacXattrs) != want || e.MacXattrs["com.apple.ResourceFork"] == nil || len(e.MacXattrsLeft) != 0 {
			t.Errorf("in archive %v: side-car %d attributes, left %v", inArchive, len(e.MacXattrs), e.MacXattrsLeft)
		}
	}
	var small FileMetaEntry
	tiny := int64(10)
	collectMacSidecarXattrs(&small, xs, &tiny)
	if len(small.MacXattrsLeft) != 1 || small.MacXattrsLeft[0] != "com.apple.ResourceFork" {
		t.Errorf("over budget: left %v", small.MacXattrsLeft)
	}

	mt := time.Date(2020, 1, 2, 3, 4, 5, 123456789, time.UTC)
	if err := os.Chtimes(dst, mt, mt); err != nil {
		t.Fatal(err)
	}
	m := map[string][]byte{}
	for _, x := range xs {
		m[x.name] = x.value
	}
	if notes := ApplyMacSidecarXattrs(dst, m); len(notes) > 0 {
		t.Fatalf("apply: %v", notes)
	}
	got, _, _ := readMacXattrs(dst)
	if len(got) != 3 || string(got[0].value) != string(big) {
		t.Errorf("applied: %d attributes", len(got))
	}
	if fi, _ := os.Lstat(dst); !fi.ModTime().Equal(mt) {
		t.Errorf("mtime changed to %v", fi.ModTime())
	}
	if rf, _ := os.ReadFile(dst + "/..namedfork/rsrc"); len(rf) != len(big) {
		t.Errorf("resource fork through ..namedfork: %d bytes", len(rf))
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
