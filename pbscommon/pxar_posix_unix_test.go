//go:build unix

package pbscommon

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A file's and a link's own owner when the test runs as root, to prove that a
// root restore puts back an owner other than its own.
const otherID = 4321

// linkTime is the source links' own mtime.
var linkTime = time.Unix(1_600_000_000, 987_654_321)

func buildPosixTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(root, "sub", "deep"), 0o750))
	must(os.WriteFile(filepath.Join(root, "plain.txt"), []byte("plain"), 0o640))
	must(os.Chmod(filepath.Join(root, "plain.txt"), 0o640))
	must(os.WriteFile(filepath.Join(root, "suid"), []byte("x"), 0o755))
	must(os.Chmod(filepath.Join(root, "suid"), os.ModeSetuid|0o755))
	must(os.WriteFile(filepath.Join(root, "sub", "deep", "f.txt"), []byte("deep"), 0o600))
	must(os.Chmod(filepath.Join(root, "sub"), 0o750))
	must(os.Symlink("plain.txt", filepath.Join(root, "link-rel")))
	must(os.Symlink("/etc/hostname", filepath.Join(root, "sub", "link-abs")))
	must(os.Symlink("does-not-exist", filepath.Join(root, "dangling")))
	must(unix.Mkfifo(filepath.Join(root, "fifo"), 0o644))
	mt := time.Unix(1_700_000_000, 123_456_789)
	must(os.Chtimes(filepath.Join(root, "plain.txt"), mt, mt))
	lt := []unix.Timespec{unix.NsecToTimespec(linkTime.UnixNano()), unix.NsecToTimespec(linkTime.UnixNano())}
	must(unix.UtimesNanoAt(unix.AT_FDCWD, filepath.Join(root, "link-rel"), lt, unix.AT_SYMLINK_NOFOLLOW))
	if os.Geteuid() == 0 {
		must(os.Lchown(filepath.Join(root, "plain.txt"), otherID, otherID))
		must(os.Lchown(filepath.Join(root, "link-rel"), otherID, otherID))
	}
	return root
}

// lstatT returns what the file system recorded for one path (some keep less
// than nanosecond precision, and the BSDs give a new file its folder's group).
func lstatT(t *testing.T, path string) (os.FileInfo, *syscall.Stat_t) {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi, fi.Sys().(*syscall.Stat_t)
}

func writePosixArchive(t *testing.T, root string) (pxar, catalog []byte, a *PXARArchive) {
	t.Helper()
	var pb, cb bytes.Buffer
	a = &PXARArchive{
		ArchiveName: "test.pxar.didx",
		WriteCB:     func(b []byte) error { pb.Write(b); return nil },
		CatalogWriteCB: func(b []byte) error {
			cb.Write(b)
			return nil
		},
	}
	a.Create()
	if _, err := a.WriteDir(root, "", true); err != nil {
		t.Fatal(err)
	}
	return pb.Bytes(), cb.Bytes(), a
}

func TestPosixArchiveRoundTrip(t *testing.T) {
	root := buildPosixTree(t)
	pxar, catalog, a := writePosixArchive(t, root)

	// The FIFO is never opened (the backup does not hang): on Linux it is
	// recorded as the official client records it, elsewhere skipped and
	// reported.
	foundFifo := false
	for _, s := range a.SkippedFiles {
		if filepath.Base(s) == "fifo" {
			foundFifo = true
		}
	}
	if foundFifo == recordsLinuxKinds {
		t.Errorf("fifo reported as skipped: %v, want %v: %v", foundFifo, !recordsLinuxKinds, a.SkippedFiles)
	}

	// Catalog lists the symlinks (by name), and the fifo only on Linux.
	cat, err := ParseCatalog(catalog)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, e := range cat {
		have[e.Path] = true
	}
	for _, p := range []string{"test.pxar.didx/link-rel", "test.pxar.didx/dangling", "test.pxar.didx/sub/link-abs", "test.pxar.didx/plain.txt"} {
		if !have[p] {
			t.Errorf("catalog missing %s (have %v)", p, have)
		}
	}
	if have["test.pxar.didx/fifo"] != recordsLinuxKinds {
		t.Errorf("catalog lists the fifo: %v", have["test.pxar.didx/fifo"])
	}

	// Reader sees real modes, symlink targets and nanosecond mtime.
	pr := NewPXARReader(pxar)
	entries, err := pr.ListEntries()
	if err != nil {
		t.Fatal(err)
	}
	byPath := map[string]PXARTreeEntry{}
	for _, e := range entries {
		byPath[e.Path] = e
	}
	srcPlain, srcPlainSt := lstatT(t, filepath.Join(root, "plain.txt"))
	if e := byPath["plain.txt"]; e.Mode&0o7777 != 0o640 || e.ModTime != srcPlain.ModTime().Unix() ||
		e.ModNanos != uint32(srcPlain.ModTime().Nanosecond()) {
		t.Errorf("plain.txt: mode %o mtime %d.%d, source mtime %v", e.Mode&0o7777, e.ModTime, e.ModNanos, srcPlain.ModTime())
	}
	if e := byPath["suid"]; e.Mode&0o7777 != 0o4755 {
		t.Errorf("suid mode %o", e.Mode&0o7777)
	}
	if e := byPath["sub"]; e.Mode&0o7777 != 0o750 {
		t.Errorf("sub mode %o", e.Mode&0o7777)
	}
	if e := byPath["link-rel"]; !e.IsSymlink || e.LinkTarget != "plain.txt" {
		t.Errorf("link-rel: %+v", e)
	}
	if e := byPath["sub/link-abs"]; !e.IsSymlink || e.LinkTarget != "/etc/hostname" {
		t.Errorf("link-abs: %+v", e)
	}
	if e := byPath["dangling"]; !e.IsSymlink || e.LinkTarget != "does-not-exist" {
		t.Errorf("dangling: %+v", e)
	}
	if e, ok := byPath["fifo"]; ok != recordsLinuxKinds || (ok && (uint64(e.Mode)&IFMT != IFIFO || e.Mode&0o7777 != 0o644 || !e.IsSpecial())) {
		t.Errorf("fifo archived: %v %+v", ok, e)
	}
	if e := byPath["plain.txt"]; e.UID != srcPlainSt.Uid || e.GID != srcPlainSt.Gid {
		t.Errorf("owner %d:%d, want %d:%d", e.UID, e.GID, srcPlainSt.Uid, srcPlainSt.Gid)
	}

	// Extract with ownership/mode restore and compare.
	dest := t.TempDir()
	pr = NewPXARReader(pxar)
	pr.SetRestoreOwnership(true)
	res, err := pr.ExtractAll(dest)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res {
		if r.Skipped {
			t.Errorf("skipped %s: %s", r.Path, r.SkipReason)
		}
	}
	if tgt, err := os.Readlink(filepath.Join(dest, "link-rel")); err != nil || tgt != "plain.txt" {
		t.Errorf("link-rel restored as %q, %v", tgt, err)
	}
	if tgt, err := os.Readlink(filepath.Join(dest, "dangling")); err != nil || tgt != "does-not-exist" {
		t.Errorf("dangling restored as %q, %v", tgt, err)
	}
	if fi, _ := os.Stat(filepath.Join(dest, "plain.txt")); fi == nil || fi.Mode().Perm() != 0o640 ||
		!fi.ModTime().Equal(srcPlain.ModTime()) {
		t.Errorf("plain.txt restored wrong: %v", fi)
	}
	// A link's own time, and with root the file's and the link's own owner.
	srcLink, srcLinkSt := lstatT(t, filepath.Join(root, "link-rel"))
	dstLink, dstLinkSt := lstatT(t, filepath.Join(dest, "link-rel"))
	if !dstLink.ModTime().Equal(srcLink.ModTime()) {
		t.Errorf("link-rel time %v, want %v", dstLink.ModTime(), srcLink.ModTime())
	}
	if os.Geteuid() == 0 {
		_, dstPlainSt := lstatT(t, filepath.Join(dest, "plain.txt"))
		if dstPlainSt.Uid != otherID || dstPlainSt.Gid != otherID {
			t.Errorf("plain.txt owner %d:%d, want %d:%d", dstPlainSt.Uid, dstPlainSt.Gid, otherID, otherID)
		}
		if dstLinkSt.Uid != srcLinkSt.Uid || dstLinkSt.Gid != srcLinkSt.Gid {
			t.Errorf("link-rel owner %d:%d, want %d:%d", dstLinkSt.Uid, dstLinkSt.Gid, srcLinkSt.Uid, srcLinkSt.Gid)
		}
	}
	if fi, _ := os.Stat(filepath.Join(dest, "suid")); fi == nil || fi.Mode()&os.ModeSetuid == 0 {
		t.Errorf("setuid lost: %v", fi)
	}
	if fi, err := os.Lstat(filepath.Join(dest, "fifo")); (err == nil) != recordsLinuxKinds || (err == nil && fi.Mode()&os.ModeNamedPipe == 0) {
		t.Errorf("fifo restored: %v %v", fi, err)
	}

	// Without the ownership switch the old 0777-masked behaviour applies.
	dest2 := t.TempDir()
	if _, err := NewPXARReader(pxar).ExtractAll(dest2); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(filepath.Join(dest2, "suid")); fi == nil || fi.Mode()&os.ModeSetuid != 0 {
		t.Errorf("setuid applied without SetRestoreOwnership: %v", fi)
	}
}

func TestSelectiveSymlinkRestoreViaBST(t *testing.T) {
	root := buildPosixTree(t)
	pxar, _, _ := writePosixArchive(t, root)
	dest := t.TempDir()
	pr := NewPXARReader(pxar)
	if _, err := pr.ExtractFiltered(dest, []string{"sub"}, false); err != nil {
		t.Fatal(err)
	}
	if tgt, err := os.Readlink(filepath.Join(dest, "sub", "link-abs")); err != nil || tgt != "/etc/hostname" {
		t.Errorf("link-abs: %q %v", tgt, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "sub", "deep", "f.txt")); err != nil {
		t.Error(err)
	}
}

func TestUnderCreatedLink(t *testing.T) {
	pr := &PXARReader{createdLinks: map[string]struct{}{"/r/a": {}}}
	if !pr.underCreatedLink("/r/a/passwd") || !pr.underCreatedLink("/r/a/b/c") {
		t.Error("path through created link not detected")
	}
	if pr.underCreatedLink("/r/a") || pr.underCreatedLink("/r/ab/c") {
		t.Error("false positive")
	}
}

func TestApplyDirMetadata(t *testing.T) {
	d := filepath.Join(t.TempDir(), "d")
	if err := os.Mkdir(d, 0o755); err != nil {
		t.Fatal(err)
	}
	ApplyDirMetadata(d, uint32(IFDIR|0o1750), uint32(os.Getuid()), uint32(os.Getgid()))
	fi, err := os.Stat(d)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSticky == 0 || fi.Mode().Perm() != 0o750 {
		t.Fatalf("dir mode %v, want sticky 0750", fi.Mode())
	}
}
