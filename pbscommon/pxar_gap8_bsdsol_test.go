//go:build freebsd || netbsd || solaris

package pbscommon

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// GAP-8 on FreeBSD, NetBSD and Solaris: extended attributes and POSIX ACLs go
// into the archive's own records, what those cannot hold into the side-car,
// and a restore on the same system puts all of it back. The folders the
// trees go in can be chosen, so each part runs on a file system that has the
// feature: SALVANZA_GAP8_DIR (extended attributes), SALVANZA_GAP8_ACL_DIR
// (POSIX ACLs: UFS mounted with acls, NetBSD FFS with posix1eacls, Solaris
// UFS) and SALVANZA_GAP8_NFS4_DIR (NFSv4 ACLs: ZFS). A part whose file system
// lacks the feature is skipped, and says so.

const envGap8ACLDir, envGap8NFS4Dir = "SALVANZA_GAP8_ACL_DIR", "SALVANZA_GAP8_NFS4_DIR"

func gap8Collect(t *testing.T, root string, rels ...string) map[string]*EntryMeta {
	t.Helper()
	out := map[string]*EntryMeta{}
	for _, rel := range rels {
		p := filepath.Join(root, filepath.FromSlash(rel))
		fi, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		m, err := collectEntryMeta(p, fi, filepath.Dir(p))
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		out[rel] = m
	}
	return out
}

func gap8SetXattrs(t *testing.T, path string, xs ...Xattr) {
	t.Helper()
	if notes := applyXattrsOS(path, xs); len(notes) > 0 {
		if strings.Contains(strings.Join(notes, " "), "does not support") {
			t.Skipf("extended attributes not supported here: %v", notes)
		}
		t.Fatalf("setting attributes: %v", notes)
	}
}

func TestGap8Xattrs(t *testing.T) {
	base := os.Getenv(envGap8Dir)
	src := gap8TempDir(t, base)
	f := filepath.Join(src, "f.txt")
	d := filepath.Join(src, "d")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(f, []byte("content"), 0o644))
	must(os.Mkdir(d, 0o755))
	must(os.WriteFile(filepath.Join(d, "inner"), []byte("x"), 0o644))
	big := bytes.Repeat([]byte("b"), 70000) // over pxar's record limit: side-car
	gap8SetXattrs(t, f, Xattr{Name: "user.alpha", Value: []byte("one")}, Xattr{Name: "user.beta", Value: []byte{0, 1, 2, 255}})
	// NetBSD's FFS keeps an attribute within one block: no large one there.
	if notes := applyXattrsOS(f, []Xattr{{Name: "user.big", Value: big}}); len(notes) > 0 {
		t.Logf("a %d-byte attribute is not settable here (%v): that part is left out", len(big), notes)
		big = nil
	}
	gap8SetXattrs(t, d, Xattr{Name: "user.dirattr", Value: []byte("folder")})
	sysAttr := nfs4KindHere == NFS4KindBSD && os.Geteuid() == 0 // the BSDs' system namespace
	if sysAttr {
		if notes := applyOSSidecarXattrs(f, []string{"system.salvanza"}, map[string][]byte{"system.salvanza": []byte("sys")}); len(notes) > 0 {
			t.Logf("system namespace not settable here (%v): that part is left out", notes)
			sysAttr = false
		}
	}

	want := gap8Collect(t, src, "f.txt", "d", "d/inner")
	if got := gap8UserXattrs(want["f.txt"]); got != "user.alpha=one\nuser.beta=\x00\x01\x02\xff" {
		t.Fatalf("archive records for f.txt: %q", got)
	}
	if got := gap8UserXattrs(want["d"]); got != "user.dirattr=folder" {
		t.Fatalf("archive records for d: %q", got)
	}
	if want["d/inner"] != nil {
		t.Fatalf("d/inner has records: %+v", want["d/inner"])
	}

	pxar, meta := gap8Archive(t, src)
	if big != nil || sysAttr {
		if meta == nil {
			t.Fatal("no side-car for the large or system attribute")
		}
		var side *FileMetaEntry
		for i := range meta.Entries {
			if meta.Entries[i].Path == "f.txt" {
				side = &meta.Entries[i]
			}
		}
		if side == nil || !bytes.Equal(side.OSXattrs["user.big"], big) || len(side.OSXattrs["user.alpha"]) != 0 {
			t.Fatalf("side-car for f.txt: %+v", side)
		}
		if sysAttr && string(side.OSXattrs["system.salvanza"]) != "sys" {
			t.Fatalf("system namespace not in the side-car: %+v", side.OSXattrs)
		}
	} else if meta != nil {
		t.Errorf("a side-car with nothing the archive could not hold: %+v", meta.Entries)
	}
	// The archive's reader hands the records back.
	entries, err := NewPXARReader(pxar).ListEntries()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Path == "f.txt" && gap8UserXattrs(e.Meta) != gap8UserXattrs(want["f.txt"]) {
			t.Errorf("listed records for f.txt: %q", gap8UserXattrs(e.Meta))
		}
	}

	dest := filepath.Join(gap8TempDir(t, base), "out")
	if notes := gap8Extract(t, pxar, meta, dest); len(notes) > 0 {
		t.Errorf("restore notes: %v", notes)
	}
	got := gap8Collect(t, dest, "f.txt", "d", "d/inner")
	for rel, w := range want {
		if !bytes.Equal(got[rel].Key(), w.Key()) {
			t.Errorf("%s restored %+v, want %+v", rel, got[rel], w)
		}
	}
	xs, _, _ := collectOSSidecar(filepath.Join(dest, "f.txt"), false)
	found := map[string][]byte{}
	for _, x := range xs {
		found[x.Name] = x.Value
	}
	if !bytes.Equal(found["user.big"], big) {
		t.Errorf("large attribute not restored from the side-car (%d bytes)", len(found["user.big"]))
	}
	if sysAttr && string(found["system.salvanza"]) != "sys" {
		t.Errorf("system namespace attribute not restored: %v", found)
	}
	gap8Save(t, "xattrs", pxar, want)
}

func TestGap8PosixACL(t *testing.T) {
	base := os.Getenv(envGap8ACLDir)
	src := gap8TempDir(t, base)
	f := filepath.Join(src, "f.txt")
	d := filepath.Join(src, "d")
	if err := os.WriteFile(f, []byte("content"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(d, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "inner"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	four := uint64(4)
	opts := EntryMetaOptions{Xattrs: true}
	// Owner rw, user 1001 rw, owning group r, mask rw (the mode's group bits).
	fm := &EntryMeta{ACL: PosixACL{Users: []ACLEntry{{ID: 1001, Perm: 6}}, GroupObj: &four}}
	if err := os.Chmod(f, 0o660); err != nil {
		t.Fatal(err)
	}
	if notes := applySecurityOS(f, fm, opts); len(notes) > 0 {
		t.Skipf("POSIX ACLs not settable here (%v): set %s to a UFS or FFS folder mounted with ACLs", notes, envGap8ACLDir)
	}
	dm := &EntryMeta{ACL: PosixACL{
		Default:       &ACLDefault{UserObj: 7, GroupObj: 5, Other: 0, Mask: 7},
		DefaultUsers:  []ACLEntry{{ID: 1002, Perm: 5}},
		DefaultGroups: []ACLEntry{{ID: 2002, Perm: 7}},
	}}
	if notes := applySecurityOS(d, dm, opts); len(notes) > 0 {
		t.Fatalf("default ACL: %v", notes)
	}
	want := gap8Collect(t, src, "f.txt", "d", "d/inner")
	if m := want["f.txt"]; m == nil || len(m.ACL.Users) != 1 || m.ACL.Users[0] != (ACLEntry{ID: 1001, Perm: 6}) || m.ACL.GroupObj == nil || *m.ACL.GroupObj != 4 {
		t.Fatalf("collected for f.txt: %+v", m)
	}
	if m := want["d"]; m == nil || m.ACL.Default == nil || *m.ACL.Default != *dm.ACL.Default || len(m.ACL.DefaultUsers) != 1 || len(m.ACL.DefaultGroups) != 1 {
		t.Fatalf("collected for d: %+v", m)
	}
	if want["d/inner"] != nil && !want["d/inner"].ACL.IsEmpty() {
		t.Fatalf("d/inner has an ACL: %+v", want["d/inner"])
	}
	pxar, meta := gap8Archive(t, src)
	dest := filepath.Join(gap8TempDir(t, base), "out")
	if notes := gap8Extract(t, pxar, meta, dest); len(notes) > 0 {
		t.Errorf("restore notes: %v", notes)
	}
	got := gap8Collect(t, dest, "f.txt", "d", "d/inner")
	for rel, w := range want {
		if gap8ACL(got[rel]) != gap8ACL(w) {
			t.Errorf("%s restored ACL %s, want %s", rel, gap8ACL(got[rel]), gap8ACL(w))
		}
	}
	sfi, _ := os.Lstat(f)
	dfi, _ := os.Lstat(filepath.Join(dest, "f.txt"))
	if sfi.Mode() != dfi.Mode() {
		t.Errorf("mode %v, want %v", dfi.Mode(), sfi.Mode())
	}
	gap8Save(t, "acl", pxar, want)
}

func TestGap8NFS4ACL(t *testing.T) {
	base := os.Getenv(envGap8NFS4Dir)
	src := gap8TempDir(t, base)
	f := filepath.Join(src, "f.txt")
	if err := os.WriteFile(f, []byte("content"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := gap8AddNFS4User(f, 1001); err != nil {
		t.Skipf("NFSv4 ACLs not settable here (%v): set %s to a ZFS folder", err, envGap8NFS4Dir)
	}
	_, acl, _ := collectOSSidecar(f, false)
	if acl == nil || acl.Kind != nfs4KindHere {
		t.Fatalf("NFSv4 ACL not recorded: %+v", acl)
	}
	pxar, meta := gap8Archive(t, src)
	if meta == nil {
		t.Fatal("no side-car")
	}
	dest := filepath.Join(gap8TempDir(t, base), "out")
	if notes := gap8Extract(t, pxar, meta, dest); len(notes) > 0 {
		t.Errorf("restore notes: %v", notes)
	}
	_, got, _ := collectOSSidecar(filepath.Join(dest, "f.txt"), false)
	if got == nil || !nfs4Equal(got, acl) {
		t.Errorf("restored NFSv4 ACL %+v, want %+v", got, acl)
	}
	// The trivial ACL of an ordinary file is not recorded.
	plain := filepath.Join(src, "plain")
	if err := os.WriteFile(plain, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, a, _ := collectOSSidecar(plain, false); a != nil {
		t.Errorf("a plain file's ACL was recorded: %+v", a)
	}
}

func nfs4Equal(a, b *NFS4ACL) bool {
	if a.Kind != b.Kind || len(a.Entries) != len(b.Entries) {
		return false
	}
	for i := range a.Entries {
		if a.Entries[i] != b.Entries[i] {
			return false
		}
	}
	return true
}

var errGap8NoNFS4 = errors.New("no NFSv4 ACL on this file system")
