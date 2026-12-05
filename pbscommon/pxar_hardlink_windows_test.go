//go:build windows

package pbscommon

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func winSetAttrs(t *testing.T, p string, a uint32) {
	t.Helper()
	w, err := windows.UTF16PtrFromString(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetFileAttributes(w, a); err != nil {
		t.Fatal(err)
	}
}

func winAttrsOf(t *testing.T, p string) uint32 {
	t.Helper()
	w, err := windows.UTF16PtrFromString(p)
	if err != nil {
		t.Fatal(err)
	}
	a, err := windows.GetFileAttributes(w)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// Hard links, a 100 ns modification time and the hidden, system and archive
// attributes make the round trip through a classic archive on Windows.
func TestWindowsLinksTimesAttributesRoundTrip(t *testing.T) {
	src := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	mt := time.Unix(1700000000, 123456700)
	a1 := filepath.Join(src, "a1")
	must(os.WriteFile(a1, []byte("shared content"), 0o644))
	must(os.Link(a1, filepath.Join(src, "a2")))
	must(os.Mkdir(filepath.Join(src, "sub"), 0o755))
	must(os.Link(a1, filepath.Join(src, "sub", "a3")))
	must(os.WriteFile(filepath.Join(src, "single"), []byte("one"), 0o644))
	must(os.Chtimes(a1, mt, mt))
	must(os.Chtimes(filepath.Join(src, "single"), mt, mt))
	winSetAttrs(t, a1, windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM|windows.FILE_ATTRIBUTE_ARCHIVE)
	must(os.Mkdir(filepath.Join(src, "hiddendir"), 0o755))
	winSetAttrs(t, filepath.Join(src, "hiddendir"), windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_DIRECTORY)

	var buf, cat bytes.Buffer
	a := &PXARArchive{ArchiveName: "t.pxar.didx",
		WriteCB:        func(b []byte) error { buf.Write(b); return nil },
		CatalogWriteCB: func(b []byte) error { cat.Write(b); return nil }}
	a.Create()
	if _, err := a.WriteDir(src, "", true); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()

	list, err := NewPXARReader(raw).ListEntries()
	if err != nil {
		t.Fatal(err)
	}
	links := 0
	for _, e := range list {
		switch {
		case e.IsHardlink:
			links++
			if e.HardlinkTarget != "a1" {
				t.Errorf("%s points at %q, want a1", e.Path, e.HardlinkTarget)
			}
		case e.Path == "a1":
			if e.ModTime != mt.Unix() || e.ModNanos != 123456700 {
				t.Errorf("a1 time %d.%09d, want %d.%09d", e.ModTime, e.ModNanos, mt.Unix(), mt.Nanosecond())
			}
			if e.Meta == nil || e.Meta.Flags != FlagHidden|FlagSystem|FlagArchive {
				t.Errorf("a1 flags %+v", e.Meta)
			}
		case e.Path == "hiddendir":
			if e.Meta == nil || e.Meta.Flags&FlagHidden == 0 {
				t.Errorf("hiddendir flags %+v", e.Meta)
			}
		}
	}
	if links != 2 {
		t.Errorf("%d hard link entries, want 2", links)
	}

	for _, parallel := range []bool{false, true} {
		dest := t.TempDir()
		rw := func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) }
		r := NewPXARReader(raw)
		r.SetRestoreDetails(EntryMetaOptions{Xattrs: true, Attributes: true})
		var res []PXARExtractedFile
		if parallel {
			res, err = r.ExtractWithRewriterParallel(rw, nil, false, 3)
		} else {
			res, err = r.ExtractWithRewriter(rw, nil, false)
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range res {
			if f.Skipped {
				t.Errorf("parallel=%v skipped %s: %s", parallel, f.Path, f.SkipReason)
			}
		}
		if notes := ApplyEntryFlags(res); len(notes) != 0 {
			t.Errorf("flag notes %v", notes)
		}
		k1, ok1 := hardlinkKey(filepath.Join(dest, "a1"), winMustStat(t, filepath.Join(dest, "a1")))
		for _, n := range []string{"a2", filepath.Join("sub", "a3")} {
			p := filepath.Join(dest, n)
			k, ok := hardlinkKey(p, winMustStat(t, p))
			if !ok1 || !ok || k != k1 {
				t.Errorf("parallel=%v: %s is not a link to a1", parallel, n)
			}
			if b, _ := os.ReadFile(p); string(b) != "shared content" {
				t.Errorf("content through %s: %q", n, b)
			}
		}
		if fi := winMustStat(t, filepath.Join(dest, "single")); fi.ModTime().UnixNano() != mt.UnixNano() {
			t.Errorf("parallel=%v: single time %v, want %v", parallel, fi.ModTime(), mt)
		}
		if _, ok := hardlinkKey(filepath.Join(dest, "single"), winMustStat(t, filepath.Join(dest, "single"))); ok {
			t.Error("single file taken for a hard linked one")
		}
		want := uint32(windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_SYSTEM | windows.FILE_ATTRIBUTE_ARCHIVE)
		if got := winAttrsOf(t, filepath.Join(dest, "a1")); got&want != want {
			t.Errorf("parallel=%v: a1 attributes %#x", parallel, got)
		}
		if got := winAttrsOf(t, filepath.Join(dest, "hiddendir")); got&windows.FILE_ATTRIBUTE_HIDDEN == 0 {
			t.Errorf("parallel=%v: hiddendir attributes %#x", parallel, got)
		}
	}
}

func winMustStat(t *testing.T, p string) os.FileInfo {
	t.Helper()
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi
}
