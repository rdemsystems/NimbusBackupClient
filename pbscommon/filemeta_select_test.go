package pbscommon

import (
	"fmt"
	"strings"
	"testing"
)

// pathMatches is the rule of a selection written out, for the tests: path is
// one of the includes, below one, or above one.
func pathMatches(path string, includes []string) bool {
	for _, inc := range includes {
		if strings.HasPrefix(inc, path+"/") {
			return true
		}
	}
	return pathSelected(path, includes)
}

// pathSelected is pathMatches without the folders above an include.
func pathSelected(path string, includes []string) bool {
	if len(includes) == 0 {
		return true
	}
	for _, inc := range includes {
		if path == inc || strings.HasPrefix(path, inc+"/") {
			return true
		}
	}
	return false
}

// selectionKeep must keep exactly the entries the extraction writes
// (pathMatches), plus the archive's top folder.
func TestSelectionKeepMatchesExtraction(t *testing.T) {
	paths := []string{".", "a", "a/b", "a/b/c", "a/b/c/d.txt", "a/bc", "a/bc/x", "ab", "ab/c",
		"z", "z/y", "z/y/x", "z/y/x/w", "docs", "docs/one.txt", "docs/two", "docs/two/three.txt"}
	cases := [][]string{
		{"a/b"},
		{"a/b/c/d.txt"},
		{"a", "z/y/x"},
		{"docs/two/three.txt", "ab"},
		{"/a/b/", "\\z\\y"},
		{"nothing/here"},
	}
	for _, incs := range cases {
		norm := NormalizeIncludes(incs)
		keep := selectionKeep(norm)
		for _, p := range paths {
			want := p == ArchiveTopPath || pathMatches(p, norm)
			if got := keep(p); got != want {
				t.Errorf("includes %v, path %q: kept %v, extraction writes it %v", incs, p, got, want)
			}
		}
	}
	if selectionKeep(nil) != nil || selectionKeep(NormalizeIncludes([]string{"", "/"})) != nil {
		t.Error("no includes must keep everything")
	}
}

// A selection keeps the selected entries of its archive, drops every entry
// of an archive it does not name, and keeps the rest of each archive's
// details (the SDDL dictionary the same-system check reads).
func TestDecodeWithSelection(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"version":3,"host":"h","archives":{`)
	b.WriteString(`"one":{"collected":5,"sddl":["S1"],"entries":[{"p":"."},{"p":"a","d":true},{"p":"a/x"},{"p":"b","d":true},{"p":"b/y"}]},`)
	b.WriteString(`"two":{"collected":2,"sddl":["S2"],"entries":[{"p":"q"},{"p":"r"}]}`)
	b.WriteString(`}}`)
	text := b.String()

	all, err := decodeFileMetaStream(strings.NewReader(text), true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Archives["one"].Entries) != 5 || len(all.Archives["two"].Entries) != 2 {
		t.Fatalf("without a selection everything is kept: %+v", all.Archives)
	}

	m, err := decodeFileMetaStream(strings.NewReader(text), true, FileMetaSelection{"one": {"a"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := entryPaths(m.Archives["one"]); got != ".,a,a/x" {
		t.Errorf("archive one kept %s", got)
	}
	if two := m.Archives["two"]; two == nil || len(two.Entries) != 0 || len(two.SDDLs) != 1 {
		t.Errorf("archive two: %+v", two)
	}
	if m.Host != "h" || m.Version != 3 || len(m.Archives["one"].SDDLs) != 1 || m.Archives["one"].Collected != 5 {
		t.Errorf("other fields changed: %+v", m)
	}

	whole, err := decodeFileMetaStream(strings.NewReader(text), true, FileMetaSelection{"two": {""}})
	if err != nil {
		t.Fatal(err)
	}
	if len(whole.Archives["two"].Entries) != 2 || len(whole.Archives["one"].Entries) != 0 {
		t.Errorf("a whole archive selected: %s / %s", entryPaths(whole.Archives["one"]), entryPaths(whole.Archives["two"]))
	}
}

func entryPaths(a *BackupFileMeta) string {
	if a == nil {
		return "<nil>"
	}
	var out []string
	for _, e := range a.Entries {
		out = append(out, e.Path)
	}
	return strings.Join(out, ",")
}

// A selection of one folder out of many keeps only that folder's entries:
// the point of it for a large backup.
func TestDecodeWithSelectionLarge(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"archives":{"C":{"collected":20000,"entries":[`)
	for i := 0; i < 20000; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"p":"d%03d/f%05d.txt","a":32}`, i%100, i)
	}
	b.WriteString(`]}}}`)
	m, err := decodeFileMetaStream(strings.NewReader(b.String()), true, FileMetaSelection{"C": {"d007"}})
	if err != nil {
		t.Fatal(err)
	}
	e := m.Archives["C"].Entries
	if len(e) != 200 {
		t.Fatalf("%d entries kept, want 200", len(e))
	}
	for _, x := range e {
		if !strings.HasPrefix(x.Path, "d007/") {
			t.Fatalf("kept %s", x.Path)
		}
	}
}
