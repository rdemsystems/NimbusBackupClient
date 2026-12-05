//go:build linux

package pbscommon

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// .pxarexclude files at several levels, as create.rs read_pxar_excludes
// reads them: a pattern applies to its folder and below, / anchors to the
// file's folder, ! brings back, and one folder's file does not reach its
// sibling. A .pxarexclude-cli at the top is never archived.
func TestWalkPxarExcludeFiles(t *testing.T) {
	root := t.TempDir()
	writeWalkTree(t, root, map[string]string{
		".pxarexclude":       "# top\n*.o\n/build\n",
		".pxarexclude-cli":   "stale\n",
		"main.o":             "o",
		"build/out":          "b",
		"src/build/keep":     "k",
		"src/.pxarexclude":   "!keep.o\n/gen\n*.tmp\n",
		"src/keep.o":         "k",
		"src/x.o":            "x",
		"src/gen/g":          "g",
		"src/sub/gen/g2":     "g2",
		"src/sub/a.tmp":      "t",
		"other/a.tmp":        "t",
		"other/.pxarexclude": "  \n",
		"other/deep/.keep":   "",
	})
	got, _ := archiveListing(t, &PXARArchive{}, root)
	want := []string{".pxarexclude", "other", "other/.pxarexclude", "other/a.tmp", "other/deep", "other/deep/.keep",
		"src", "src/.pxarexclude", "src/build", "src/build/keep", "src/keep.o", "src/sub", "src/sub/gen", "src/sub/gen/g2"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("archive holds\n  %v\nwant\n  %v", got, want)
	}
	sum, err := (&PXARArchive{}).Survey(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Files != 8 {
		t.Errorf("Survey counted %d files, want 8 (%v)", sum.Files, sum.Excluded)
	}
}

// The exclusion patterns are recorded as the official client records them:
// .pxarexclude-cli last in the root of a classic archive (0600, the
// running user's), the prelude of a split one, nothing without patterns.
func TestWalkRecordsExcludePatterns(t *testing.T) {
	root := t.TempDir()
	writeWalkTree(t, root, map[string]string{"a.txt": "a", "b.tmp": "b"})

	_, plain := archiveListing(t, &PXARArchive{}, root)
	if bytes.Contains(plain, []byte(PxarExcludeCLIName)) {
		t.Errorf("an archive without patterns has %s", PxarExcludeCLIName)
	}

	a := &PXARArchive{ExcludeList: []string{"*.tmp"}, SkipLostAndFound: true}
	got, data := archiveListing(t, a, root)
	if !contains(got, PxarExcludeCLIName) || contains(got, "b.tmp") {
		t.Fatalf("listing %v", got)
	}
	r := NewPXARReader(data)
	content, err := r.ReadVirtualFile(PxarExcludeCLIName)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "*.tmp\nlost+found\n" {
		t.Errorf("%s holds %q", PxarExcludeCLIName, content)
	}
	es, _ := r.ListEntries()
	for _, e := range es {
		if e.Path == PxarExcludeCLIName && (e.Mode&0o777 != 0o600 || e.UID != uint32(os.Getuid())) {
			t.Errorf("%s: mode %o uid %d", e.Path, e.Mode, e.UID)
		}
	}

	// Split: the prelude follows the format version, and no file is added.
	var m, p bytes.Buffer
	s := &PXARArchive{ExcludeList: []string{"*.tmp"}, OfficialPatterns: true, Split: true}
	s.WriteCB = func(b []byte) error { m.Write(b); return nil }
	s.PayloadWriteCB = func(b []byte) error { p.Write(b); return nil }
	if _, err := s.WriteDir(root, "", true); err != nil {
		t.Fatal(err)
	}
	meta := m.Bytes()
	if binary.LittleEndian.Uint64(meta[24:32]) != PXAR_PRELUDE {
		t.Fatalf("no prelude after the format version")
	}
	size := binary.LittleEndian.Uint64(meta[32:40])
	if body := string(meta[40 : 24+size]); body != `{"exclude-patterns":"*.tmp\n"}` {
		t.Errorf("prelude %s", body)
	}
	if bytes.Contains(meta, []byte(PxarExcludeCLIName)) {
		t.Errorf("a split archive has %s", PxarExcludeCLIName)
	}
	sr, err := NewSplitPXARReaderAt(bytes.NewReader(meta), int64(len(meta)), bytes.NewReader(p.Bytes()), int64(p.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if es, err := sr.ListEntries(); err != nil || len(es) == 0 {
		t.Errorf("split archive with a prelude does not list: %v", err)
	}
}

// With the official rules a full path inside the folder backed up (the app's
// folder tree writes those) becomes the same place from the top; any other
// pattern is kept as written.
func TestOfficialFromFullPath(t *testing.T) {
	cases := []struct{ raw, root, want string }{
		{"/home/a/docs/sub", "/home/a/docs", "/sub"},
		{"/home/a/docs/sub/", "/home/a/docs/", "/sub/"},
		{"/logs", "/home/a/docs", "/logs"},
		{"*.tmp", "/home/a/docs", "*.tmp"},
		{"/home/a/docs", "/home/a/docs", "/home/a/docs"},
		{"/home/a/docsx/y", "/home/a/docs", "/home/a/docsx/y"},
		{"/var/cache", "/", "/var/cache"},
		{"/home/A/docs/sub", "/home/a/docs", "/home/A/docs/sub"},
	}
	for _, c := range cases {
		if got := officialFromFullPath(c.raw, c.root); got != c.want {
			t.Errorf("officialFromFullPath(%q, %q) = %q, want %q", c.raw, c.root, got, c.want)
		}
	}
	root := t.TempDir()
	writeWalkTree(t, root, map[string]string{"keep/a": "a", "sub/b": "b", "x/sub/c": "c"})
	got, _ := archiveListing(t, &PXARArchive{ExcludeList: []string{filepath.Join(root, "sub")}, ExcludeRoot: root, OfficialPatterns: true}, root)
	if contains(got, "sub") || !contains(got, "x/sub/c") || !contains(got, "keep/a") {
		t.Errorf("listing %v", got)
	}
}

// chattr +d: kept by default (the official client never acts on its
// EXCLUDE_NODUMP flag), left out with SkipNoDump.
func TestWalkNoDump(t *testing.T) {
	root := t.TempDir()
	writeWalkTree(t, root, map[string]string{"a.txt": "a", "nd.txt": "n", "nddir/x": "x"})
	for _, p := range []string{"nd.txt", "nddir"} {
		full := filepath.Join(root, p)
		info, err := os.Lstat(full)
		if err != nil {
			t.Fatal(err)
		}
		f, err := openForIoctl(full, info.IsDir())
		if err != nil {
			t.Fatal(err)
		}
		err = setChattr(int(f.Fd()), fsNoDumpFL, fsNoDumpFL)
		f.Close()
		if err != nil || !hasNoDumpFlag(full, info) {
			t.Skipf("chattr +d not possible here (%v)", err)
		}
	}
	got, _ := archiveListing(t, &PXARArchive{}, root)
	if !contains(got, "nd.txt") || !contains(got, "nddir/x") {
		t.Errorf("default walk left out a nodump entry: %v", got)
	}
	got, _ = archiveListing(t, &PXARArchive{SkipNoDump: true}, root)
	if contains(got, "nd.txt") || contains(got, "nddir") || !contains(got, "a.txt") {
		t.Errorf("SkipNoDump walk: %v", got)
	}
}

// A virtual file system is refused at the top, and its mount point kept
// empty further down; another real file system is kept empty unless all
// file systems are walked.
func TestWalkFileSystems(t *testing.T) {
	if _, err := (&PXARArchive{}).Survey("/proc", nil); err == nil || !strings.Contains(err.Error(), "virtual file system") {
		t.Errorf("Survey of /proc: %v", err)
	}
	if name, err := virtualFileSystemAt("/dev/pts"); err != nil || name != "devpts" {
		t.Skipf("/dev/pts is not a devpts mount here (%q, %v)", name, err)
	}
	for _, all := range []bool{false, true} {
		a := &PXARArchive{}
		if err := (WalkSettings{AllFileSystems: all}).Apply(a); err != nil {
			t.Fatal(err)
		}
		sum, err := a.Survey("/dev", nil)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, s := range sum.Skipped {
			if strings.Contains(s, "virtual file system (devpts)") && strings.HasSuffix(s, "/dev/pts") {
				found = true
			}
		}
		if !found {
			t.Errorf("all=%v: /dev/pts not kept empty: %v", all, sum.Skipped)
		}
	}
	if err := (WalkSettings{AllFileSystems: true, IncludeDev: []string{"/"}}).Apply(&PXARArchive{}); err == nil {
		t.Errorf("all file systems with include-dev was accepted")
	}
	if err := (WalkSettings{IncludeDev: []string{"/no/such/path"}}).Apply(&PXARArchive{}); err == nil {
		t.Errorf("include-dev of a missing path was accepted")
	}
}
