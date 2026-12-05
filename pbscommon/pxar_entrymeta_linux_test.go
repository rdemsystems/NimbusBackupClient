//go:build linux

package pbscommon

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// capNetBindService is a version 2 security.capability value giving
// cap_net_bind_service (bit 10) permitted and effective (linux/capability.h,
// struct vfs_cap_data).
func capNetBindService() []byte {
	b := make([]byte, 20)
	binary.LittleEndian.PutUint32(b[0:], 0x02000000|1) // VFS_CAP_REVISION_2 | VFS_CAP_FLAGS_EFFECTIVE
	binary.LittleEndian.PutUint32(b[4:], 1<<10)
	return b
}

// clearFlags removes every file attribute (a restore never clears any, as
// official apply_chattr, so tests clean up with this).
func clearFlags(path string) {
	fi, err := os.Lstat(path)
	if err != nil {
		return
	}
	f, err := openForIoctl(path, fi.IsDir())
	if err != nil {
		return
	}
	defer f.Close()
	_ = unix.IoctlSetPointerInt(int(f.Fd()), unix.FS_IOC_SETFLAGS, 0)
}

func xattrNamed(m *EntryMeta, name string) []byte {
	for _, x := range m.Xattrs {
		if x.Name == name {
			return x.Value
		}
	}
	return nil
}

func setFlagsForTest(t *testing.T, path string, dir bool, flags uint64) {
	t.Helper()
	if err := linuxApplyFlags(path, flags); err != nil {
		t.Skipf("file attributes not settable here: %v", err)
	}
}

// Details survive a backup and restore through the archive's own records:
// user and trusted attributes, an access ACL with a mask, a folder's default
// ACL, file capabilities and file attributes (immutable last).
func TestLinuxEntryMetaRoundTrip(t *testing.T) {
	root := os.Geteuid() == 0
	src := t.TempDir()
	if err := unix.Lsetxattr(src, "user.probe", []byte("1"), 0); err != nil {
		t.Skipf("user extended attributes not supported here: %v", err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	f := filepath.Join(src, "f.txt")
	d := filepath.Join(src, "d")
	must(os.WriteFile(f, []byte("content"), 0o640))
	must(os.Mkdir(d, 0o750))
	must(os.WriteFile(filepath.Join(d, "inner"), []byte("x"), 0o600))
	must(unix.Lsetxattr(f, "user.b", []byte("second"), 0))
	must(unix.Lsetxattr(f, "user.a", []byte{0, 1, 2}, 0))
	// Access ACL: owner rw, user 1001 rw, owning group r, mask rw, other none.
	acl := buildKernelACL(aclEntryList(6, []ACLEntry{{ID: 1001, Perm: 6}}, 4, nil, 6, 0))
	if err := unix.Lsetxattr(f, xattrNameACLAccess, acl, 0); err != nil {
		t.Skipf("POSIX ACLs not supported here: %v", err)
	}
	def := buildKernelACL(aclEntryList(7, []ACLEntry{{ID: 1002, Perm: 5}}, 5, []ACLEntry{{ID: 2002, Perm: 7}}, 7, 0))
	must(unix.Lsetxattr(d, xattrNameACLDefault, def, 0))
	// The privileged parts run only where the privilege exists: root in a
	// container without CAP_SYS_ADMIN (the CI container) may not set trusted.*
	// attributes, and without CAP_LINUX_IMMUTABLE not the immutable attribute.
	priv := root
	if root {
		if err := unix.Lsetxattr(f, "trusted.t", []byte("root only"), 0); err != nil {
			t.Logf("trusted.* attributes not settable here (%v): that part is left out", err)
			priv = false
		}
		if err := unix.Lsetxattr(f, xattrNameFCaps, capNetBindService(), 0); err != nil {
			t.Logf("file capabilities not settable here (%v): that part is left out", err)
			priv = false
		}
	}
	setFlagsForTest(t, f, false, FlagNoDump)
	if priv {
		if err := linuxApplyFlags(filepath.Join(d, "inner"), FlagImmutable); err != nil {
			t.Logf("immutable not settable here (%v): that part is left out", err)
			priv = false
		}
		t.Cleanup(func() { clearFlags(filepath.Join(d, "inner")) })
	}

	want := map[string]*EntryMeta{}
	for _, rel := range []string{"f.txt", "d", "d/inner"} {
		p := filepath.Join(src, filepath.FromSlash(rel))
		fi, _ := os.Lstat(p)
		m, err := linuxCollectEntryMeta(p, fi, filepath.Dir(p))
		if err != nil {
			t.Fatal(err)
		}
		want[rel] = m
	}
	if m := want["f.txt"]; m == nil || string(xattrNamed(m, "user.b")) != "second" || len(xattrNamed(m, "user.a")) != 3 || len(m.ACL.Users) != 1 || m.ACL.GroupObj == nil || *m.ACL.GroupObj != 4 || m.Flags&FlagNoDump == 0 {
		t.Fatalf("collected for f.txt: %+v", m)
	}
	if m := want["d"]; m == nil || m.ACL.Default == nil || m.ACL.Default.Mask != 7 || len(m.ACL.DefaultUsers) != 1 || len(m.ACL.DefaultGroups) != 1 {
		t.Fatalf("collected for d: %+v", m)
	}
	if priv && (want["f.txt"].FCaps == nil || want["d/inner"].Flags&FlagImmutable == 0) {
		t.Fatalf("root details missing: %+v %+v", want["f.txt"], want["d/inner"])
	}

	var buf bytes.Buffer
	a := &PXARArchive{ArchiveName: "t.pxar.didx", WriteCB: func(b []byte) error { buf.Write(b); return nil }}
	a.Create()
	if _, err := a.WriteDir(src, "", true); err != nil {
		t.Fatal(err)
	}
	for _, parallel := range []bool{false, true} {
		dest := filepath.Join(t.TempDir(), "out")
		pr := NewPXARReader(buf.Bytes())
		pr.SetRestoreOwnership(root)
		pr.SetRestoreDetails(EntryMetaOptions{Xattrs: true, Attributes: true})
		var res []PXARExtractedFile
		var err error
		rw := func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) }
		if parallel {
			res, err = pr.ExtractWithRewriterParallel(rw, nil, false, 3)
		} else {
			res, err = pr.ExtractWithRewriter(rw, nil, false)
		}
		if err != nil {
			t.Fatal(err)
		}
		notes := MetaNotes(res)
		notes = append(notes, FinishDirs(res, root)...)
		notes = append(notes, ApplyEntryFlags(res)...)
		if priv && len(notes) > 0 {
			t.Errorf("notes as root: %v", notes)
		}
		t.Cleanup(func() { clearFlags(filepath.Join(dest, "d", "inner")) })
		for rel, w := range want {
			p := filepath.Join(dest, filepath.FromSlash(rel))
			fi, err := os.Lstat(p)
			if err != nil {
				t.Fatal(err)
			}
			got, _ := linuxCollectEntryMeta(p, fi, filepath.Dir(p))
			if !bytes.Equal(got.Key(), w.Key()) {
				t.Errorf("parallel=%v %s: restored %+v, want %+v", parallel, rel, got, w)
			}
		}
		// The ACL's mask is the mode's group bits, as on the source.
		sfi, _ := os.Lstat(f)
		dfi, _ := os.Lstat(filepath.Join(dest, "f.txt"))
		if sfi.Mode() != dfi.Mode() {
			t.Errorf("mode %v, want %v", dfi.Mode(), sfi.Mode())
		}
		// Files written into d before its default ACL was set did not
		// inherit it: inner has no access ACL of its own.
		if _, err := getXattr(filepath.Join(dest, "d", "inner"), xattrNameACLAccess); err == nil {
			t.Error("d/inner inherited the default ACL during the restore")
		}
	}
}

// Attributes are read and written on the entry itself, never through a link.
func TestLinuxXattrsNotThroughLinks(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := unix.Lsetxattr(target, "user.t", []byte("v"), 0); err != nil {
		t.Skipf("user extended attributes not supported here: %v", err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink("target", link); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Lstat(link)
	if m, _ := linuxCollectEntryMeta(link, fi, dir); m != nil {
		t.Errorf("a link got its target's details: %+v", m)
	}
	names, _ := listXattrNames(link)
	if len(names) != 0 {
		t.Errorf("listed the target's attributes through the link: %v", names)
	}
}
