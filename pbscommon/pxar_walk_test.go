package pbscommon

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// writeWalkTree makes files (path -> contents, a path ending in / a folder).
func writeWalkTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if strings.HasSuffix(name, "/") {
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// archiveListing writes root with the settings of a and lists the paths in
// the archive (classic format), with the archive's bytes.
func archiveListing(t *testing.T, a *PXARArchive, root string) ([]string, []byte) {
	t.Helper()
	var out bytes.Buffer
	a.WriteCB = func(b []byte) error { out.Write(b); return nil }
	a.Create()
	if _, err := a.WriteDir(root, "", true); err != nil {
		t.Fatalf("WriteDir: %v", err)
	}
	es, err := NewPXARReader(out.Bytes()).ListEntries()
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, e := range es {
		if e.Path != "" && e.Path != "." {
			paths = append(paths, e.Path)
		}
	}
	sort.Strings(paths)
	return paths, out.Bytes()
}

// lost+found is left out at any depth with SkipLostAndFound, as the official
// client's unanchored lost+found pattern does, and the walk without a backup
// (Survey) leaves out the same.
func TestWalkSkipLostAndFound(t *testing.T) {
	root := t.TempDir()
	writeWalkTree(t, root, map[string]string{
		"a.txt":                "a",
		"lost+found/x":         "x",
		"sub/lost+found/y":     "y",
		"sub/keep/lost+found2": "z",
	})
	a := &PXARArchive{SkipLostAndFound: true}
	got, _ := archiveListing(t, a, root)
	for _, p := range got {
		if strings.Contains(p, "lost+found/") || strings.HasSuffix(p, "lost+found") {
			t.Errorf("%s is in the archive", p)
		}
	}
	if !contains(got, "sub/keep/lost+found2") || !contains(got, "a.txt") {
		t.Errorf("listing %v misses entries that should be there", got)
	}
	sum, err := (&PXARArchive{SkipLostAndFound: true}).Survey(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Files != 2 || len(sum.Excluded) != 2 {
		t.Errorf("Survey: %d files, %d left out (%v); want 2 and 2", sum.Files, len(sum.Excluded), sum.Excluded)
	}
}

// With OfficialPatterns the exclusion list is read as the official client
// reads --exclude: case sensitive, a pattern with a / matches at any depth.
func TestWalkOfficialPatterns(t *testing.T) {
	root := t.TempDir()
	writeWalkTree(t, root, map[string]string{
		"a.TMP":          "1",
		"b.tmp":          "2",
		"x/logs/old.log": "3",
		"logs/new.log":   "4",
		"keep.txt":       "5",
	})
	a := &PXARArchive{ExcludeList: []string{"*.tmp", "logs/*.log"}, OfficialPatterns: true}
	got, _ := archiveListing(t, a, root)
	for _, gone := range []string{"b.tmp", "x/logs/old.log", "logs/new.log"} {
		if contains(got, gone) {
			t.Errorf("%s should be left out (got %v)", gone, got)
		}
	}
	for _, kept := range []string{"a.TMP", "keep.txt", "x/logs", "logs"} {
		if !contains(got, kept) {
			t.Errorf("%s should be kept (got %v)", kept, got)
		}
	}
	// This program's own rules for the same list: not case sensitive, and a
	// pattern with a / is taken from the top only.
	ours, _ := archiveListing(t, &PXARArchive{ExcludeList: []string{"*.tmp", "logs/*.log"}}, root)
	if contains(ours, "a.TMP") || !contains(ours, "x/logs/old.log") {
		t.Errorf("own rules changed: %v", ours)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
