//go:build windows

package pbscommon

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// linkTree makes, under root\data, one link of every kind Windows has, with
// their targets under root\target. It returns data and, by name, the
// archive path of each link. Symbolic links need administrator rights or
// Developer Mode; without them the test is skipped.
func linkTree(t *testing.T) (root, data string) {
	t.Helper()
	root = t.TempDir()
	target := filepath.Join(root, "target")
	data = filepath.Join(root, "data")
	for _, d := range []string{target, filepath.Join(data, "sub")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tfile := filepath.Join(target, "t.txt")
	if err := os.WriteFile(tfile, []byte("reached through a link"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "keep.txt"), []byte("kept"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "sub", "s.txt"), []byte("sub file"), 0o644); err != nil {
		t.Fatal(err)
	}
	mk := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("cmd", append([]string{"/c", "mklink"}, args...)...).CombinedOutput(); err != nil {
			if strings.Contains(string(out), "privilege") {
				t.Skipf("cannot make a symbolic link here (administrator or Developer Mode needed): %s", out)
			}
			t.Fatalf("mklink %v: %v: %s", args, err, out)
		}
	}
	mk("/J", filepath.Join(data, "junction"), target)
	mk("/J", filepath.Join(data, "My Music"), target)
	mk("/D", filepath.Join(data, "dir link"), target)
	mk(filepath.Join(data, "file link abs.txt"), tfile)
	mk(filepath.Join(data, "sub", "file link rel.txt"), `..\keep.txt`)
	mk(filepath.Join(data, "dangling.txt"), `nowhere\gone.txt`)
	mk("/D", filepath.Join(data, "other volume"), `Z:\elsewhere`)
	// As Windows sets up Documents\My Music: everyone denied listing it,
	// hidden and system.
	if out, err := exec.Command("icacls", filepath.Join(data, "My Music"), "/deny", "*S-1-1-0:(RD)", "/L").CombinedOutput(); err != nil {
		t.Fatalf("icacls: %v: %s", err, out)
	}
	t.Cleanup(func() { exec.Command("icacls", filepath.Join(data, "My Music"), "/remove:d", "*S-1-1-0", "/L").Run() })
	if out, err := exec.Command("attrib", "+H", "+S", filepath.Join(data, "My Music"), "/L").CombinedOutput(); err != nil {
		t.Fatalf("attrib: %v: %s", err, out)
	}
	return root, data
}

// backUp writes data as an archive with the NTFS collector, as a backup does.
func backUp(t *testing.T, data string) ([]byte, *PXARArchive, *BackupFileMeta) {
	t.Helper()
	var out bytes.Buffer
	c := NewNTFSMetaCollector(data, "h")
	a := &PXARArchive{ArchiveName: "test.pxar.didx", MetaCollector: c}
	a.WriteCB = func(b []byte) error { out.Write(b); return nil }
	a.CatalogWriteCB = func(b []byte) error { return nil }
	a.Create()
	if _, err := a.WriteDir(data, "", true); err != nil {
		t.Fatal(err)
	}
	meta, err := c.FinalizeRaw()
	if err != nil {
		t.Fatal(err)
	}
	return out.Bytes(), a, meta
}

// Symbolic links and junctions are stored as links, never followed and
// never counted as read errors: Windows' own deny-listed junctions (My
// Music and friends) included, with their own permissions and attributes.
func TestWindowsLinksStoredAsLinks(t *testing.T) {
	root, data := linkTree(t)
	target := filepath.Join(root, "target")
	archive, a, meta := backUp(t, data)
	if len(a.ReadErrors) != 0 {
		t.Errorf("links counted as read errors: %q", a.ReadErrors)
	}
	for _, s := range a.SkippedFiles {
		if strings.Contains(s, "(skipped)") {
			t.Errorf("link skipped: %s", s)
		}
	}
	if bytes.Contains(archive, []byte("reached through a link")) {
		t.Error("a link's target was backed up through it")
	}
	entries, err := NewPXARReader(archive).ListEntries()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]PXARTreeEntry{}
	for _, e := range entries {
		got[e.Path] = e
	}
	want := map[string]string{
		"junction":              target,
		"My Music":              target,
		"dir link":              target,
		"file link abs.txt":     filepath.Join(target, "t.txt"),
		"sub/file link rel.txt": `..\keep.txt`,
		"dangling.txt":          `nowhere\gone.txt`,
		"other volume":          `Z:\elsewhere`,
	}
	for p, tgt := range want {
		e, ok := got[p]
		if !ok || !e.IsSymlink || e.IsDir {
			t.Errorf("%s: not stored as a link (%+v)", p, e)
			continue
		}
		if e.LinkTarget != tgt {
			t.Errorf("%s: target %q, want %q", p, e.LinkTarget, tgt)
		}
	}
	if e := got["keep.txt"]; e.IsSymlink || e.Size != 4 {
		t.Errorf("keep.txt: %+v", e)
	}
	kinds := map[string]string{
		"junction": LinkKindJunction, "My Music": LinkKindJunction, "dir link": LinkKindDir,
		"file link abs.txt": LinkKindFile, "sub/file link rel.txt": LinkKindFile,
		"dangling.txt": LinkKindFile, "other volume": LinkKindDir,
	}
	byPath := map[string]FileMetaEntry{}
	for _, e := range meta.Entries {
		byPath[e.Path] = e
	}
	for p, k := range kinds {
		e, ok := byPath[p]
		if !ok || e.Link == nil {
			t.Errorf("%s: no link record in the metadata", p)
			continue
		}
		if e.Link.Kind != k {
			t.Errorf("%s: kind %q, want %q", p, e.Link.Kind, k)
		}
		if e.Reparse == 0 {
			t.Errorf("%s: no reparse tag recorded", p)
		}
	}
	if l := byPath["sub/file link rel.txt"].Link; l == nil || !l.Relative {
		t.Errorf("relative link not marked relative: %+v", l)
	}
	if l := byPath["junction"].Link; l == nil || l.Sub != `\??\`+target || l.Print != target {
		t.Errorf("junction names: %+v", l)
	}
	mm := byPath["My Music"]
	if mm.Attrs&(windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM) != windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM {
		t.Errorf("My Music attributes %#x, want hidden and system (its own, not the target's)", mm.Attrs)
	}
	if sddl := meta.SDDLs[mm.SDDLIdx]; !strings.Contains(sddl, "(D;") || !strings.Contains(sddl, ";WD)") {
		t.Errorf("My Music SDDL %q has no deny for Everyone (the link's own)", sddl)
	}
}

// A restore makes every link again as it was, last, with the recorded kind
// and names, and its target is never written through.
func TestWindowsLinksRestored(t *testing.T) {
	root, data := linkTree(t)
	archive, _, meta := backUp(t, data)
	links := map[string]*LinkMeta{}
	for i := range meta.Entries {
		if meta.Entries[i].Link != nil {
			links[meta.Entries[i].Path] = meta.Entries[i].Link
		}
	}
	for _, parallel := range []bool{false, true} {
		dest := filepath.Join(root, "restored", map[bool]string{false: "seq", true: "par"}[parallel])
		pr := NewPXARReader(archive)
		pr.SetLinkInfo(func(p string) *LinkMeta { return links[p] })
		rewriter := func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) }
		var res []PXARExtractedFile
		var err error
		if parallel {
			res, err = pr.ExtractWithRewriterParallel(rewriter, nil, false, 3)
		} else {
			res, err = pr.ExtractWithRewriter(rewriter, nil, false)
		}
		if err != nil {
			t.Fatal(err)
		}
		// Links come after every file and folder.
		seenLink := false
		for _, f := range res {
			if f.Skipped {
				t.Errorf("skipped %s: %s", f.Path, f.SkipReason())
			}
			isLink := f.Mode&os.ModeSymlink != 0
			if seenLink && !isLink && f.ArchivePath != ArchiveTopPath {
				t.Errorf("%s restored after a link", f.Path)
			}
			seenLink = seenLink || isLink
		}
		for p, want := range links {
			lm, _, err := ReadWindowsLink(filepath.Join(dest, filepath.FromSlash(p)))
			if err != nil {
				t.Errorf("%s: %v", p, err)
				continue
			}
			if lm.Kind != want.Kind || lm.Sub != want.Sub || lm.Print != want.Print || lm.Relative != want.Relative {
				t.Errorf("%s: restored %+v, want %+v", p, lm, want)
			}
		}
		if b, err := os.ReadFile(filepath.Join(dest, "dir link", "t.txt")); err != nil || string(b) != "reached through a link" {
			t.Errorf("folder link does not reach its target: %q %v", b, err)
		}
		if b, err := os.ReadFile(filepath.Join(dest, "sub", "file link rel.txt")); err != nil || string(b) != "kept" {
			t.Errorf("relative link does not reach the restored file: %q %v", b, err)
		}
	}
}

// Without the metadata record (or for a link from a Linux backup) the kind
// follows from the target: a folder link when it names a folder; a Unix
// absolute target is not made.
func TestWindowsLinkForWithoutRecord(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "d"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "l")
	cases := []struct {
		target, kind, print string
		rel                 bool
	}{
		{"d", LinkKindDir, "d", true},
		{"a/b.txt", LinkKindFile, `a\b.txt`, true},
		{`C:\Windows`, LinkKindDir, `C:\Windows`, false},
	}
	for _, c := range cases {
		lm, why := windowsLinkFor(PXARTreeEntry{LinkTarget: c.target}, nil, link, nil)
		if lm == nil {
			t.Errorf("%s: not made: %s", c.target, why)
			continue
		}
		if lm.Kind != c.kind || lm.Print != c.print || lm.Relative != c.rel {
			t.Errorf("%s: %+v", c.target, lm)
		}
	}
	// Targets starting with a slash are another system's absolute paths:
	// not made, so not looked at (a share written with slashes included).
	for _, target := range []string{"/etc/hostname", `//wr-no-such-host.invalid/share/f.txt`} {
		if lm, why := windowsLinkFor(PXARTreeEntry{LinkTarget: target}, nil, link, nil); lm != nil || why == "" {
			t.Errorf("%s: absolute Unix target made: %+v", target, lm)
		}
	}
	// A file the guard refuses to have looked at is not looked at.
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	asked := ""
	guard := func(p string) string { asked = p; return "refused" }
	if lm, _ := windowsLinkFor(PXARTreeEntry{LinkTarget: "f.txt"}, nil, link, guard); lm == nil || lm.Kind != LinkKindDir || asked != filepath.Join(dir, "f.txt") {
		t.Errorf("guarded target: %+v, asked %q", lm, asked)
	}
	allowAll := func(string) string { return "" }
	if lm, _ := windowsLinkFor(PXARTreeEntry{LinkTarget: "f.txt"}, nil, link, allowAll); lm == nil || lm.Kind != LinkKindFile {
		t.Errorf("allowed target: %+v", lm)
	}
	// With a guard (the web page), a target on another computer is never
	// looked at, whatever the guard says: a folder link.
	remote := `\\wr-no-such-host.invalid\share\f.txt`
	if lm, _ := windowsLinkFor(PXARTreeEntry{LinkTarget: remote}, nil, link, allowAll); lm == nil || lm.Kind != LinkKindDir || lm.Print != remote {
		t.Errorf("remote target with a guard: %+v", lm)
	}
	// Without one (the app's restore) it is looked at as before: a share
	// that has no such folder (on this computer itself, so nothing leaves
	// it) gives a file link, not a folder link.
	local := `\\127.0.0.1\wr-no-such-share-5bq7\f.txt`
	if lm, _ := windowsLinkFor(PXARTreeEntry{LinkTarget: local}, nil, link, nil); lm == nil || lm.Kind != LinkKindFile {
		t.Errorf("share target in the app: %+v", lm)
	}
}

func TestLinkTargetRemote(t *testing.T) {
	for _, c := range []struct {
		t      string
		remote bool
	}{
		{`\\srv\share`, true}, {`\??\UNC\srv\share`, true}, {`\??\C:\x`, true}, {`//srv/share`, true},
		{`D:x`, true}, {`D:`, true}, {`C:\Windows`, false}, {`C:/Windows`, false}, {`rel\x`, false}, {`\rooted`, false},
	} {
		if got := linkTargetRemote(c.t); got != c.remote {
			t.Errorf("linkTargetRemote(%q) = %v", c.t, got)
		}
	}
}

// The reparse data a restore writes reads back as the same link.
func TestReparseBufferRoundTrip(t *testing.T) {
	for _, lm := range []LinkMeta{
		{Kind: LinkKindJunction, Sub: `\??\C:\Users\Public`, Print: `C:\Users\Public`},
		{Kind: LinkKindJunction, Sub: `\??\C:\x`},
		{Kind: LinkKindFile, Sub: `..\a.txt`, Print: `..\a.txt`, Relative: true},
		{Kind: LinkKindFile, Sub: `\??\UNC\srv\share\f`, Print: `\\srv\share\f`},
	} {
		got, _, err := parseReparseBuffer(buildReparseBuffer(&lm))
		if err != nil {
			t.Fatalf("%+v: %v", lm, err)
		}
		if *got != lm {
			t.Errorf("round trip %+v, got %+v", lm, *got)
		}
	}
	if got := LinkTargetText(&LinkMeta{Sub: `\??\UNC\srv\share`}); got != `\\srv\share` {
		t.Errorf("UNC target text %q", got)
	}
}

// An irregular entry that is not a link (here: a file whose reparse tag is
// not a name surrogate cannot be made without a driver, so a plain file and
// a plain folder stand in) is not taken for a link.
func TestIsLinkEntryPlainEntries(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{f, dir} {
		fi, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		if isLinkEntry(p, fi) {
			t.Errorf("%s taken for a link", p)
		}
	}
}
