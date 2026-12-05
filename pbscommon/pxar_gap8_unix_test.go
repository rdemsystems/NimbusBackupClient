//go:build unix

package pbscommon

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// GAP-8 across systems: the archives the FreeBSD, NetBSD and Solaris tests
// write (pxar_gap8_bsdsol_test.go, with SALVANZA_GAP8_OUT set) are read back
// on any other system, by this reader (TestGap8Restore) or after another tool
// extracted them, such as the official client's pxar (TestGap8Extracted).
// Each archive comes with a manifest of what its records hold per entry; the
// restored entries must carry the same user.* extended attributes and, where
// the system has POSIX ACLs, the same ACL.

const (
	envGap8Dir       = "SALVANZA_GAP8_DIR"       // folder for test trees (default: a temporary one)
	envGap8Out       = "SALVANZA_GAP8_OUT"       // where producers save archives and manifests
	envGap8Manifest  = "SALVANZA_GAP8_MANIFEST"  // a manifest to check
	envGap8Extracted = "SALVANZA_GAP8_EXTRACTED" // the tree another tool extracted it to
	envGap8NoACL     = "SALVANZA_GAP8_NOACL"     // the restore's file system has no POSIX ACLs
)

type gap8Manifest struct {
	System  string                `json:"system"`
	Archive string                `json:"archive"` // file name, next to the manifest
	Entries map[string]*EntryMeta `json:"entries"`
}

// gap8TempDir makes a folder for a test tree, under dir when it is set.
func gap8TempDir(t *testing.T, dir string) string {
	t.Helper()
	if dir == "" {
		return t.TempDir()
	}
	d, err := os.MkdirTemp(dir, "gap8-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	return d
}

// gap8Save writes an archive and its manifest for the other systems.
func gap8Save(t *testing.T, name string, pxar []byte, entries map[string]*EntryMeta) {
	t.Helper()
	out := os.Getenv(envGap8Out)
	if out == "" {
		return
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	base := runtime.GOOS + "-" + name
	m := gap8Manifest{System: runtime.GOOS, Archive: base + ".pxar", Entries: entries}
	js, err := json.MarshalIndent(m, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, base+".pxar"), pxar, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, base+".json"), js, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("saved %s for the other systems", base)
}

func gap8Load(t *testing.T, path string) (gap8Manifest, []byte) {
	t.Helper()
	js, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m gap8Manifest
	if err := json.Unmarshal(js, &m); err != nil {
		t.Fatal(err)
	}
	pxar, err := os.ReadFile(filepath.Join(filepath.Dir(path), m.Archive))
	if err != nil {
		t.Fatal(err)
	}
	return m, pxar
}

// gap8UserXattrs is the user.* attributes of m, sorted, as text.
func gap8UserXattrs(m *EntryMeta) string {
	if m == nil {
		return ""
	}
	var out []string
	for _, x := range m.Xattrs {
		if strings.HasPrefix(x.Name, "user.") {
			out = append(out, x.Name+"="+string(x.Value))
		}
	}
	sort.Strings(out)
	return strings.Join(out, "\n")
}

func gap8ACL(m *EntryMeta) string {
	if m == nil || m.ACL.IsEmpty() {
		return ""
	}
	js, _ := json.Marshal(m.ACL)
	return string(js)
}

// gap8HasACLs reports whether this system restores POSIX ACLs at all.
func gap8HasACLs() bool {
	return applySecurityOS != nil && runtime.GOOS != "darwin" && os.Getenv(envGap8NoACL) == ""
}

// gap8Compare checks every manifest entry under root.
func gap8Compare(t *testing.T, root string, m gap8Manifest) {
	t.Helper()
	for rel, want := range m.Entries {
		p := filepath.Join(root, filepath.FromSlash(rel))
		fi, err := os.Lstat(p)
		if err != nil {
			t.Errorf("%s from %s: %v", rel, m.System, err)
			continue
		}
		got, err := collectEntryMeta(p, fi, filepath.Dir(p))
		if err != nil {
			t.Logf("%s: reading details: %v", rel, err)
		}
		// OpenBSD has no extended attributes: the restore only notes them.
		if g, w := gap8UserXattrs(got), gap8UserXattrs(want); applyXattrsOS != nil && g != w {
			t.Errorf("%s from %s: user attributes %q, want %q", rel, m.System, g, w)
		}
		if gap8HasACLs() {
			if g, w := gap8ACL(got), gap8ACL(want); g != w {
				t.Errorf("%s from %s: ACL %s, want %s", rel, m.System, g, w)
			}
		}
	}
	t.Logf("%d entries of the %s archive checked on %s", len(m.Entries), m.System, runtime.GOOS)
}

// TestGap8Restore restores a saved archive with this reader and checks it.
func TestGap8Restore(t *testing.T) {
	mf := os.Getenv(envGap8Manifest)
	if mf == "" || os.Getenv(envGap8Extracted) != "" {
		t.Skip("set " + envGap8Manifest + " to a saved manifest")
	}
	m, pxar := gap8Load(t, mf)
	dest := filepath.Join(gap8TempDir(t, os.Getenv(envGap8Dir)), "out")
	pr := NewPXARReader(pxar)
	pr.SetRestoreOwnership(os.Geteuid() == 0)
	pr.SetRestoreDetails(EntryMetaOptions{Xattrs: true, Attributes: true})
	res, err := pr.ExtractWithRewriter(func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) }, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	notes := append(MetaNotes(res), FinishDirs(res, os.Geteuid() == 0)...)
	for _, n := range notes {
		t.Logf("note: %s", n)
	}
	gap8Compare(t, dest, m)
}

// TestGap8Extracted checks a tree another tool extracted a saved archive to.
func TestGap8Extracted(t *testing.T) {
	mf, dir := os.Getenv(envGap8Manifest), os.Getenv(envGap8Extracted)
	if mf == "" || dir == "" {
		t.Skip("set " + envGap8Manifest + " and " + envGap8Extracted)
	}
	m, _ := gap8Load(t, mf)
	gap8Compare(t, dir, m)
}

// gap8Archive writes src to an archive with this system's metadata
// collector, as a backup does.
func gap8Archive(t *testing.T, src string) ([]byte, *BackupFileMeta) {
	t.Helper()
	col := NewXattrCollector(src, "h")
	var buf bytes.Buffer
	a := &PXARArchive{ArchiveName: "t.pxar.didx", WriteCB: func(b []byte) error { buf.Write(b); return nil }, MetaCollector: col}
	a.Create()
	if _, err := a.WriteDir(src, "", true); err != nil {
		t.Fatal(err)
	}
	meta, err := col.FinalizeRaw()
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), meta
}

// gap8Extract restores an archive and its side-car into dest as the app's
// restore does, and returns what was noted.
func gap8Extract(t *testing.T, pxar []byte, meta *BackupFileMeta, dest string) []string {
	t.Helper()
	root := os.Geteuid() == 0
	pr := NewPXARReader(pxar)
	pr.SetRestoreOwnership(root)
	pr.SetRestoreDetails(EntryMetaOptions{Xattrs: true, Attributes: true})
	res, err := pr.ExtractWithRewriter(func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) }, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	notes := append(MetaNotes(res), FinishDirs(res, root)...)
	r, _ := ApplyFileMeta(meta, res, FileMetaApplyOptions{ACLs: true, Xattrs: true, Attrs: true})
	return append(notes, r.Errors...)
}
