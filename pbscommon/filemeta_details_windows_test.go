//go:build windows

package pbscommon

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestHasShortName(t *testing.T) {
	for name, want := range map[string]bool{
		"README.TXT":           false, // fits 8.3: it is its own short name
		"readme.txt":           false,
		"a.b":                  false,
		"noext":                false,
		"longer file name.txt": true,
		"abcdefghi.txt":        true,
		"a.html":               true,
		"has space.c":          true,
		"two.dots.txt":         true,
		".gitignore":           true,
		"café.txt":             true,
	} {
		if got := hasShortName(name); got != want {
			t.Errorf("hasShortName(%q) = %v, want %v", name, got, want)
		}
	}
}

// Names with letters outside ASCII that fit 8.3 have no short name where
// Windows is set to use such letters in them: that says nothing about the
// volume. Names that must have one and do not are what ends the search.
func TestShortNameGuard(t *testing.T) {
	var g shortNameGuard
	for _, name := range []string{"café.txt", "übergröß.öäü", "ééé"} {
		for i := 0; i < 300; i++ {
			g.note(name, false)
		}
	}
	if !g.worth() {
		t.Error("gave up over names that need no short name")
	}
	for i, name := range []string{"übergrößen.txt", "é b.txt", "longer file name.txt", "a.html"} {
		for n := 0; n < 50; n++ {
			if !g.worth() {
				t.Fatalf("gave up after %d names", i*50+n)
			}
			g.note(name, false)
		}
	}
	if g.worth() {
		t.Error("still looking after 200 names that must have one and do not")
	}
	g.note("longer file name.txt", true)
	if !g.worth() {
		t.Error("a short name was found: the volume has them")
	}
}

func TestSettableAttrs(t *testing.T) {
	const (
		ro, hidden, system, archive = 0x1, 0x2, 0x4, 0x20
		dir, compressed, encrypted  = 0x10, 0x800, 0x4000
	)
	if g := settableAttrs(ro | hidden | system | archive | dir | compressed | encrypted | 0x200 | 0x400); g != ro|hidden|system|archive {
		t.Errorf("storage bits kept: %#x", g)
	}
	if g := settableAttrs(attrPinned | attrRecallData | attrRecallOpen); g != attrPinned {
		t.Errorf("pinned file: %#x", g)
	}
	if g := settableAttrs(attrUnpinned | attrRecallData); g != attrUnpinned {
		t.Errorf("unpinned file: %#x", g)
	}
	if g := settableAttrs(attrPinned | attrUnpinned); g != attrPinned {
		t.Errorf("both pinned and unpinned: %#x", g)
	}
}

// What the collector records of a file and a folder, and what a restore of
// that record puts back, on a real NTFS volume: the object ID, the pinned
// attribute, the last access time, the case-sensitive flag, a stream too large
// for the details file (noted for the stream store, not recorded as empty).
func TestWindowsDetailsCaptureAndApply(t *testing.T) {
	src := t.TempDir()
	f := filepath.Join(src, "file.txt")
	d := filepath.Join(src, "folder")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(f, []byte("content"), 0o644))
	must(os.Mkdir(d, 0o755))
	big := bytes.Repeat([]byte("B"), MaxStreamBytes+5)
	must(os.WriteFile(f+":bigstream", big, 0o644))
	must(os.WriteFile(f+":small", []byte("tiny"), 0o644))
	id := []byte{0xde, 0xad, 0xbe, 0xef, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	haveID := applyObjectID(f, id) == nil
	pp, _ := windows.UTF16PtrFromString(f)
	must(windows.SetFileAttributes(pp, windows.FILE_ATTRIBUTE_ARCHIVE|attrPinned))
	haveCS := setCaseSensitive(d, true) == nil

	c := NewNTFSMetaCollector(src, "h")
	for _, p := range []struct {
		path  string
		isDir bool
	}{{f, false}, {d, true}} {
		fi, err := os.Lstat(p.path)
		must(err)
		must(c.Collect(p.path, fi, p.isDir))
	}
	pend := c.PendingStreams()
	if len(pend) != 1 || pend[0].Entry.Name != "bigstream" || pend[0].Entry.Size != int64(len(big)) || !pend[0].Entry.pending {
		t.Fatalf("pending streams: %+v", pend)
	}
	meta, err := c.FinalizeRaw()
	must(err)
	// Not stored (no PBS session here): recorded by name only, never as empty.
	if s := meta.Entries[0].Streams; len(s) != 2 || (s[0].Name == "bigstream" && s[0].Skipped == "") || (s[1].Name == "bigstream" && s[1].Skipped == "") {
		t.Errorf("unstored large stream: %+v", s)
	}
	var fe, de FileMetaEntry
	for _, e := range meta.Entries {
		if e.IsDir {
			de = e
		} else {
			fe = e
		}
	}
	if fe.Accessed == 0 || de.Accessed == 0 {
		t.Errorf("last access time not captured: %d, %d", fe.Accessed, de.Accessed)
	}
	if fe.Attrs&attrPinned == 0 {
		t.Errorf("pinned attribute not captured: %#x", fe.Attrs)
	}
	if haveID && !bytes.Equal(fe.ObjectID, id) {
		t.Errorf("object ID captured as %x, want %x", fe.ObjectID, id)
	}
	if haveCS && !de.CaseSensitive {
		t.Errorf("case-sensitive folder not captured")
	}
	if !haveCS && de.CaseSensitive {
		t.Errorf("case-sensitive flag on a folder that is not")
	}

	// An object ID in use by another file of the volume is not put back.
	if haveID {
		dup := filepath.Join(t.TempDir(), "dup.txt")
		must(os.WriteFile(dup, []byte("x"), 0o644))
		if err := applyObjectID(dup, id); err == nil || !strings.Contains(err.Error(), "already in use") {
			t.Errorf("duplicate object ID: %v", err)
		}
		_ = os.Remove(dup)
		must(os.Remove(f)) // frees the ID for the restore below
	}

	// Restore the record onto fresh copies.
	dst := t.TempDir()
	df := filepath.Join(dst, "file.txt")
	dd := filepath.Join(dst, "folder")
	must(os.WriteFile(df, []byte("content"), 0o644))
	must(os.Mkdir(dd, 0o755))
	fe.Accessed, fe.Created = 132000000000000000, 131000000000000000
	fe.ShortName = "" // names are volume dependent: covered by the live test
	var logs []string
	res, err := ApplyFileMetaItems([]FileMetaItem{
		{Path: df, Entry: fe, File: PXARExtractedFile{Path: df, ArchivePath: "file.txt"}},
		{Path: dd, Entry: de, File: PXARExtractedFile{Path: dd, ArchivePath: "folder", IsDir: true}},
	}, FileMetaApplyOptions{Attrs: true, Created: true, Log: func(s string) { logs = append(logs, s) }})
	must(err)
	got := WindowsDetails(df)
	if got["atime"] != "132000000000000000" || got["ctime"] != "131000000000000000" {
		t.Errorf("times after restore: atime %s ctime %s", got["atime"], got["ctime"])
	}
	if a := attrsOf(t, df); a&attrPinned == 0 {
		t.Errorf("pinned attribute not restored: %#x", a)
	}
	if haveID {
		if res.ObjectIDs != 1 || got["oid"] != "deadbeef0102030405060708090a0b0c" {
			t.Errorf("object ID after restore: %q, result %+v", got["oid"], res)
		}
	}
	if haveCS {
		if g := WindowsDetails(dd); g["casesens"] != "true" && res.DirNotes == 0 {
			// The flag is put back while the folder is made (DirInitFor), which
			// this apply does not run: it is checked below.
			t.Log("case-sensitive flag is set by DirInitFor, not by the apply")
		}
		init := DirInitFor(meta)
		if init == nil {
			t.Fatal("no DirInitFor for a record with a case-sensitive folder")
		}
		fresh := filepath.Join(dst, "fresh")
		must(os.Mkdir(fresh, 0o755))
		if note := init("folder", fresh); note != "" {
			t.Errorf("case-sensitive flag not put back: %s", note)
		}
		if g := WindowsDetails(fresh); g["casesens"] != "true" {
			t.Errorf("case-sensitive flag after DirInitFor: %v", g)
		}
	}
	t.Log(logs)
}
