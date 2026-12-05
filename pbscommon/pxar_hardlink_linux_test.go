//go:build linux

package pbscommon

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func inodeOf(t *testing.T, p string) uint64 {
	t.Helper()
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Sys().(*syscall.Stat_t).Ino
}

// Further names of a file are HARDLINK records pointing back at the first
// name's FILENAME record, listed by name in the catalog, and restored as
// links to the same file.
func TestHardlinksRoundTrip(t *testing.T) {
	src := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(src, "a1"), []byte("shared content"), 0o640))
	must(os.Link(filepath.Join(src, "a1"), filepath.Join(src, "a2")))
	must(os.Mkdir(filepath.Join(src, "sub"), 0o755))
	must(os.Link(filepath.Join(src, "a1"), filepath.Join(src, "sub", "a3")))
	must(os.WriteFile(filepath.Join(src, "single"), []byte("one"), 0o644))

	var buf, cat bytes.Buffer
	a := &PXARArchive{ArchiveName: "t.pxar.didx",
		WriteCB:        func(b []byte) error { buf.Write(b); return nil },
		CatalogWriteCB: func(b []byte) error { cat.Write(b); return nil }}
	a.Create()
	if _, err := a.WriteDir(src, "", true); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()

	// The HARDLINK record of a2: FILENAME "a2" then HARDLINK(offset, "a1").
	i := bytes.Index(raw, []byte("a2\x00"))
	if i < 16 {
		t.Fatal("no a2")
	}
	fnPos := i - 16
	rec := raw[i+3:]
	if binary.LittleEndian.Uint64(rec[0:8]) != PXAR_HARDLINK {
		t.Fatalf("a2 is followed by %x, not HARDLINK", binary.LittleEndian.Uint64(rec[0:8]))
	}
	size := binary.LittleEndian.Uint64(rec[8:16])
	off := binary.LittleEndian.Uint64(rec[16:24])
	if got := string(rec[24:size]); got != "a1\x00" {
		t.Errorf("hard link target %q", got)
	}
	a1Pos := bytes.Index(raw, []byte("a1\x00")) - 16
	if uint64(fnPos)-off != uint64(a1Pos) {
		t.Errorf("offset %d points at %d, a1's FILENAME is at %d", off, uint64(fnPos)-off, a1Pos)
	}

	entries, err := ParseCatalog(cat.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, e := range entries {
		names[e.Path] = true
	}
	if !names["t.pxar.didx/a2"] || !names["t.pxar.didx/sub/a3"] {
		t.Errorf("catalog lacks the hard links: %v", names)
	}

	list, err := NewPXARReader(raw).ListEntries()
	if err != nil {
		t.Fatal(err)
	}
	links := 0
	for _, e := range list {
		if e.IsHardlink {
			links++
			if e.HardlinkTarget != "a1" {
				t.Errorf("%s points at %q", e.Path, e.HardlinkTarget)
			}
		}
	}
	if links != 2 {
		t.Errorf("%d hard link entries, want 2", links)
	}

	for _, parallel := range []bool{false, true} {
		dest := t.TempDir()
		rw := func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) }
		var res []PXARExtractedFile
		if parallel {
			res, err = NewPXARReader(raw).ExtractWithRewriterParallel(rw, nil, false, 3)
		} else {
			res, err = NewPXARReader(raw).ExtractWithRewriter(rw, nil, false)
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range res {
			if f.Skipped {
				t.Errorf("parallel=%v skipped %s: %s", parallel, f.Path, f.SkipReason)
			}
		}
		ino := inodeOf(t, filepath.Join(dest, "a1"))
		for _, n := range []string{"a2", "sub/a3"} {
			if inodeOf(t, filepath.Join(dest, n)) != ino {
				t.Errorf("parallel=%v: %s is not a link to a1", parallel, n)
			}
		}
		if b, _ := os.ReadFile(filepath.Join(dest, "sub", "a3")); string(b) != "shared content" {
			t.Errorf("content through the link: %q", b)
		}
		// A second restore over it without overwrite leaves the links alone.
		res, err = NewPXARReader(raw).ExtractWithRewriter(rw, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range res {
			if f.Skipped && !f.Expected {
				t.Errorf("restore over the top: %s: %s", f.Path, f.SkipReason)
			}
		}
	}

	// A selected name whose file is outside the selection is not made and
	// fails with a clear reason, as the official client fails there; the
	// rest of the selection is restored.
	dest := t.TempDir()
	res, err := NewPXARReader(raw).ExtractFiltered(dest, []string{"sub"}, false)
	if err != nil {
		t.Fatal(err)
	}
	failed := 0
	for _, f := range res {
		if f.Skipped {
			failed++
			if f.Expected || !strings.Contains(f.SkipReason, "a1") {
				t.Errorf("reason for %s: %+v", f.Path, f)
			}
		}
	}
	if failed != 1 {
		t.Errorf("%d failed entries, want 1", failed)
	}
	// With its file selected too, it is made.
	dest = t.TempDir()
	if _, err := NewPXARReader(raw).ExtractFiltered(dest, []string{"sub", "a1"}, false); err != nil {
		t.Fatal(err)
	}
	if inodeOf(t, filepath.Join(dest, "sub", "a3")) != inodeOf(t, filepath.Join(dest, "a1")) {
		t.Error("selected link and file not linked")
	}
}
