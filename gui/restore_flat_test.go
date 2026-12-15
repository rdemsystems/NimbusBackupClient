package main

import (
	"path/filepath"
	"reflect"
	"testing"

	"pbscommon"
)

// A whole folder stays whole when something inside it is ticked too.
func TestFolderAndAnItemInsideTicked(t *testing.T) {
	for _, sel := range [][]string{{"Docs", "Docs/sub"}, {"Docs/sub", "Docs"}, {`Docs\sub`, "Docs"}} {
		own, use := archiveSelection(RestoreOptions{}, "Docs", "docs.pxar.didx", sel)
		if !use || !reflect.DeepEqual(own, []string{""}) {
			t.Errorf("%q gives %q, %v", sel, own, use)
		}
	}
	raw := RestoreOptions{ArchiveIncludes: map[string][]string{"docs.pxar.didx": {"sub", ""}}}
	if own, use := archiveSelection(raw, "Docs", "docs.pxar.didx", nil); !use || !reflect.DeepEqual(own, []string{""}) {
		t.Errorf("given per archive: %q, %v", own, use)
	}
}

// When a restore may say that nothing matched what was ticked.
func TestSelectionMatched(t *testing.T) {
	dest := t.TempDir()
	for _, mode := range []RestoreMode{RestoreModeAlternateAbs, RestoreModeAlternateFlat} {
		for _, c := range []struct {
			ticked   string
			restored string // an archive path, "" = nothing
			kept     bool
			want     bool
		}{
			{"Docs", "a.txt", false, true},
			{"Docs", "", false, true}, // an empty folder
			{"Docs/sub/a.txt", "sub/a.txt", false, true},
			{"Docs/sub", "sub/a.txt", false, true},
			{"Docs/sub/a.txt", "", true, true},
			{"Docs/sub/a.txt", "", false, false},
			{"Docs/sub/a.txt", "sub", false, false}, // only the folder above it
		} {
			opts := RestoreOptions{Mode: mode, DestPath: dest, IncludePaths: []string{c.ticked}}
			rw, err := buildPathRewriter(opts, nil)
			if err != nil {
				t.Fatal(err)
			}
			rw = archiveRewriterFor(rw, mode, opts.IncludePaths, "Docs", 1)
			own, _ := archiveSelection(opts, "Docs", "docs.pxar.didx", opts.IncludePaths)
			var files pbscommon.FileSlice
			if c.restored != "" {
				if p := rw(c.restored); p != "" {
					files = append(files, pbscommon.PXARExtractedFile{Path: p})
				}
			}
			if got, err := selectionMatched(own, rw, c.kept, files); err != nil || got != c.want {
				t.Errorf("%s, %+v: %v, %v", mode, c, got, err)
			}
		}
	}
}

func TestOwnFolder(t *testing.T) {
	for _, c := range []struct {
		mode    RestoreMode
		folders int
		own     bool
	}{
		{RestoreModeAlternateAbs, 1, true}, {RestoreModeAlternateAbs, 2, true},
		{RestoreModeAlternateFlat, 1, false}, {RestoreModeAlternateFlat, 2, true}, {RestoreModeOriginal, 2, false},
	} {
		want := ""
		if c.own {
			want = filepath.Join("dest", "Docs")
		}
		if got := ownFolder(c.mode, "dest", "Docs", c.folders); got != want {
			t.Errorf("%+v: %q", c, got)
		}
	}
}

// A folder of a disk image gets its permissions before what is in it.
func TestPermissionOrder(t *testing.T) {
	self := func(s string) string { return s }
	got := permissionOrder(self, []string{"d/sub/below", "d/sub", "d", "e"}, []string{"d/sub/file"}, []string{"d/link"})
	if want := [][]string{{"d", "e", "d/sub", "d/sub/below"}, {"d/sub/file"}, {"d/link"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

// Without the folder tree, what is ticked goes straight into the destination,
// and equal names out of two folders do not meet.
func TestFlatRestoreOfTickedItems(t *testing.T) {
	for _, c := range []struct {
		ticked  []string
		several bool
		entry   string // in the folder Docs
		want    string // below the destination; "" = left out
	}{
		{[]string{"Docs/sub/a.txt"}, false, "sub/a.txt", "a.txt"},
		{[]string{"Docs/sub/a.txt"}, false, "sub", ""},
		{[]string{"Docs/a.txt"}, false, "a.txt", "a.txt"},
		{[]string{`Docs\sub`}, false, "sub/below/a.txt", "sub/below/a.txt"},
		{[]string{"Docs/sub/a.txt", "Docs/other/b.txt"}, false, "other/b.txt", "other/b.txt"},
		{[]string{"Docs/sub/a.txt", "Docs/sub/b.txt"}, false, "sub/b.txt", "b.txt"},
		{[]string{"Docs"}, false, "sub/a.txt", "sub/a.txt"},
		{[]string{"Docs", "Docs/sub"}, false, "sub/a.txt", "sub/a.txt"},
		{nil, false, "sub/a.txt", "sub/a.txt"},
		{nil, true, "sub/a.txt", "Docs/sub/a.txt"},
		{[]string{"Docs/a.txt", "Pictures/a.txt"}, true, "a.txt", "Docs/a.txt"},
		{[]string{"Docs", "Pictures"}, true, "a.txt", "Docs/a.txt"},
	} {
		opts := RestoreOptions{Mode: RestoreModeAlternateFlat, DestPath: t.TempDir(), IncludePaths: c.ticked}
		rw, err := buildPathRewriter(opts, nil)
		if err != nil {
			t.Fatal(err)
		}
		folders := 1
		if c.several {
			folders = 2
		}
		rw = archiveRewriterFor(rw, opts.Mode, opts.IncludePaths, "Docs", folders)
		want := ""
		if c.want != "" {
			want = filepath.Join(opts.DestPath, filepath.FromSlash(c.want))
		}
		if got := rw(c.entry); got != want {
			t.Errorf("ticked %q: %s goes to %q, want %q", c.ticked, c.entry, got, want)
		}
	}
}
