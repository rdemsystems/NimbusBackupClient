package pbscommon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A link of the very same name in the place of a folder of the backup is
// followed only when the restore's link guard allows it: refused, nothing is
// looked at or written through it, the entries below it are left out with
// the guard's reason, and the guard is asked once for the link.
func TestLinkGuardBelowDestination(t *testing.T) {
	if !caseFolds {
		t.Skip("the guard is asked where names that differ in case can be one (Windows, macOS)")
	}
	archive := caseArchive(t, []caseEntry{{name: "above/folder/below/inside"}, {name: "above/folder/inside"}})
	for _, refuse := range []bool{true, false} {
		for i := 0; i < 4; i++ {
			// With a choice of what may be overwritten, the rewriter looks at
			// each place first (OverwriteRewriter).
			parallel, kinds := i%2 == 1, OverwriteAll()
			if i >= 2 {
				kinds = OverwriteKinds{Symlinks: true}
			}
			dest, outside := t.TempDir(), t.TempDir()
			if err := os.Mkdir(filepath.Join(dest, "above"), 0o755); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(dest, "above", "folder")
			if err := os.Symlink(outside, link); err != nil {
				t.Skipf("no symbolic links here: %v", err)
			}
			var asked []string
			pr := NewPXARReader(archive)
			pr.SetLinkGuard(func(dir string) string {
				asked = append(asked, dir)
				if refuse {
					return "the guard refuses it"
				}
				return ""
			})
			files, err := extractSome(t, pr, nil, dest, parallel, kinds)
			if err != nil {
				t.Fatal(err)
			}
			if len(asked) != 1 || asked[0] != link {
				t.Errorf("refuse %v parallel %v: asked about %q", refuse, parallel, asked)
			}
			written := dirNames(t, outside)
			if refuse != (written == "") {
				t.Errorf("refuse %v parallel %v: %q written through the link", refuse, parallel, written)
			}
			skipped := 0
			for _, f := range files {
				if f.Skipped && f.Ext != nil && strings.Contains(f.Ext.SkipReason, "the guard refuses it") {
					skipped++
				}
			}
			if refuse != (skipped >= 2) {
				t.Errorf("refuse %v parallel %v: %d entries left out by the guard", refuse, parallel, skipped)
			}
		}
	}
}

// A link at the archive's own place (such as <destination>\<folder name>,
// below the destination that was checked) is asked about as one below it:
// refused, nothing is looked at or written through it.
func TestLinkGuardAtArchivePlace(t *testing.T) {
	if !caseFolds {
		t.Skip("the guard is asked where names that differ in case can be one (Windows, macOS)")
	}
	archive := caseArchive(t, []caseEntry{{name: "above/folder/inside"}, {name: "topfile"}})
	for _, includes := range [][]string{nil, {"above/folder/inside"}} {
		for i := 0; i < 4; i++ {
			parallel, kinds := i%2 == 1, OverwriteAll()
			if i >= 2 {
				kinds = OverwriteKinds{}
			}
			base, outside := t.TempDir(), t.TempDir()
			place := filepath.Join(base, "wrap")
			if err := os.Symlink(outside, place); err != nil {
				t.Skipf("no symbolic links here: %v", err)
			}
			var asked []string
			pr := NewPXARReader(archive)
			pr.SetLinkGuard(func(dir string) string { asked = append(asked, dir); return "the guard refuses it" })
			files, err := extractSome(t, pr, includes, place, parallel, kinds)
			if err != nil {
				t.Fatal(err)
			}
			if len(asked) != 1 || asked[0] != place {
				t.Errorf("includes %v case %d: asked about %q", includes, i, asked)
			}
			if written := dirNames(t, outside); written != "" {
				t.Errorf("includes %v case %d: %q written through the link", includes, i, written)
			}
			skipped := 0
			for _, f := range files {
				if f.Skipped && f.Ext != nil && strings.Contains(f.Ext.SkipReason, "the guard refuses it") {
					skipped++
				} else if !f.Skipped {
					t.Errorf("includes %v case %d: %s restored", includes, i, f.Path)
				}
			}
			if skipped == 0 {
				t.Errorf("includes %v case %d: nothing left out by the guard", includes, i)
			}
		}
	}
}

// A restore from a disk image (RestoreNames) asks the guard too.
func TestLinkGuardRestoreNames(t *testing.T) {
	if !caseFolds {
		t.Skip("the guard is asked where names that differ in case can be one (Windows, macOS)")
	}
	dest, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dest, "folder")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	var r RestoreNames
	r.SetLinkGuard(func(string) string { return "the guard refuses it" })
	if why, _ := r.Claim("folder/file", filepath.Join(dest, "folder", "file"), true); !strings.Contains(why, "the guard refuses it") {
		t.Errorf("claim through the link: %q", why)
	}
	if why := r.Folder("folder/sub", filepath.Join(dest, "folder", "sub")); !strings.Contains(why, "the guard refuses it") {
		t.Errorf("folder through the link: %q", why)
	}
	if got := dirNames(t, outside); got != "" {
		t.Errorf("made through the link: %q", got)
	}
}
