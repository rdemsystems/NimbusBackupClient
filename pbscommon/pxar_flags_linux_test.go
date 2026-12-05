//go:build linux

package pbscommon

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func flagsOf(t *testing.T, p string) uint64 {
	t.Helper()
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	m, _ := linuxCollectEntryMeta(p, fi, filepath.Dir(p))
	if m == nil {
		return 0
	}
	return m.Flags
}

// File attributes come back last: an immutable file with a second name, an
// immutable folder with files in it and an append-only folder all restore,
// and get their attributes once nothing more has to change them.
func TestImmutableAndAppendRestoredLast(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("immutable and append-only need root")
	}
	src := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(src, "imm"), []byte("x"), 0o644))
	must(os.Link(filepath.Join(src, "imm"), filepath.Join(src, "imm2")))
	must(os.Mkdir(filepath.Join(src, "dimm"), 0o755))
	must(os.WriteFile(filepath.Join(src, "dimm", "in"), []byte("y"), 0o644))
	must(os.Mkdir(filepath.Join(src, "dapp"), 0o755))
	must(os.WriteFile(filepath.Join(src, "dapp", "in"), []byte("z"), 0o644))
	must(os.WriteFile(filepath.Join(src, "nodump"), []byte("n"), 0o644))
	setFlagsForTest(t, filepath.Join(src, "imm"), false, FlagImmutable)
	setFlagsForTest(t, filepath.Join(src, "dimm"), true, FlagImmutable)
	setFlagsForTest(t, filepath.Join(src, "dapp"), true, FlagAppend)
	setFlagsForTest(t, filepath.Join(src, "nodump"), false, FlagNoDump|FlagNoAtime)
	for _, p := range []string{"imm", "dimm", "dapp"} {
		p := filepath.Join(src, p)
		t.Cleanup(func() { clearFlags(p) })
	}

	var buf bytes.Buffer
	a := &PXARArchive{ArchiveName: "t.pxar.didx", WriteCB: func(b []byte) error { buf.Write(b); return nil }}
	a.Create()
	if _, err := a.WriteDir(src, "", true); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	pr := NewPXARReader(buf.Bytes())
	pr.SetRestoreOwnership(true)
	pr.SetRestoreDetails(EntryMetaOptions{Xattrs: true, Attributes: true})
	res, err := pr.ExtractAll(dest)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"imm", "imm2", "dimm", "dapp"} {
		p := filepath.Join(dest, p)
		t.Cleanup(func() { clearFlags(p) })
	}
	for _, f := range res {
		if f.Skipped {
			t.Errorf("skipped %s: %s", f.Path, f.SkipReason)
		}
	}
	ApplyDirTimes(res)
	notes := FinishDirs(res, true)
	notes = append(notes, ApplyEntryFlags(res)...)
	if len(notes) > 0 {
		t.Errorf("notes: %v", notes)
	}
	for name, want := range map[string]uint64{"imm": FlagImmutable, "imm2": FlagImmutable, "dimm": FlagImmutable, "dapp": FlagAppend, "nodump": FlagNoDump | FlagNoAtime} {
		if got := flagsOf(t, filepath.Join(dest, name)); got != want {
			t.Errorf("%s flags %#x, want %#x", name, got, want)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dest, "dimm", "in")); string(b) != "y" {
		t.Error("file in the immutable folder not restored")
	}
	// The folder times were set before the attributes and are as recorded.
	s, _ := os.Lstat(filepath.Join(src, "dimm"))
	d, _ := os.Lstat(filepath.Join(dest, "dimm"))
	if !s.ModTime().Equal(d.ModTime()) {
		t.Errorf("dimm time %v, want %v", d.ModTime(), s.ModTime())
	}
	// With attributes off nothing is set.
	dest2 := t.TempDir()
	pr = NewPXARReader(buf.Bytes())
	pr.SetRestoreDetails(EntryMetaOptions{Xattrs: true})
	res, err = pr.ExtractAll(dest2)
	if err != nil {
		t.Fatal(err)
	}
	FinishDirs(res, true)
	if n := ApplyEntryFlags(res); len(n) != 0 || flagsOf(t, filepath.Join(dest2, "imm")) != 0 {
		t.Errorf("attributes set with the option off: %v", n)
	}
}
