//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// mklinkForTest runs mklink with flag (/J a junction, /D a folder symbolic
// link); false when Windows does not let this account make that kind.
func mklinkForTest(t *testing.T, flag, link, target string) bool {
	t.Helper()
	out, err := exec.Command("cmd", "/c", "mklink", flag, link, target).CombinedOutput()
	if err != nil {
		t.Logf("mklink %s %s: %v: %s", flag, link, err, out)
		return false
	}
	return true
}

// Junctions and folder symbolic links count as links, as the set's folder,
// above it and inside it; a plain folder with the attributes Windows gives
// its own folders (hidden, system, read-only) does not.
func TestSetFolderJunctions(t *testing.T) {
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	target := filepath.Join(base, "System32-like")
	realDir := filepath.Join(base, "real")
	docs := filepath.Join(base, "Docs")
	for _, d := range []string{target, filepath.Join(realDir, "Documents"), filepath.Join(docs, "Plain")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command("attrib", "+H", "+S", "+R", filepath.Join(docs, "Plain")).CombinedOutput(); err != nil {
		t.Fatalf("attrib: %v: %s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("attrib", "-H", "-S", "-R", filepath.Join(docs, "Plain")).Run() })
	for _, kind := range []struct {
		name, flag string
		must       bool
	}{
		{"junction", "/J", true},
		{"folder symbolic link", "/D", false},
	} {
		t.Run(kind.name, func(t *testing.T) {
			dir := filepath.Join(base, strings.ReplaceAll(kind.name, " ", "-"))
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			asSet := filepath.Join(dir, "AsSet")
			above := filepath.Join(dir, "Above")
			inside := filepath.Join(docs, "Inside-"+strings.TrimPrefix(kind.flag, "/"))
			for _, l := range [][2]string{{asSet, target}, {above, realDir}, {inside, target}} {
				if !mklinkForTest(t, kind.flag, l[0], l[1]) {
					if kind.must {
						t.Fatalf("no %s made", kind.name)
					}
					t.Skipf("no %s here", kind.name)
				}
			}
			if err := setFolderLinkProblem(asSet); err == nil || !strings.Contains(err.Error(), "is a symbolic link or junction") {
				t.Errorf("set folder a %s: %v", kind.name, err)
			}
			if err := setFolderLinkProblem(filepath.Join(above, "Documents")); err == nil || !strings.Contains(err.Error(), "is reached through") {
				t.Errorf("set folder below a %s: %v", kind.name, err)
			}
			if err := setFolderLinkProblem(docs); err != nil {
				t.Errorf("a %s inside the set folder refused the folder: %v", kind.name, err)
			}
			guard := setLinkPlaceGuard(ScheduledJob{ID: "m", BackupType: "machine", ImageFolders: []string{docs}}, nil)
			for _, p := range []string{filepath.Join(inside, "kernel32.dll"), `\\?\` + filepath.Join(inside, "x", "y.txt")} {
				if why := guard(p); !strings.Contains(why, "symbolic link or junction") {
					t.Errorf("written through a %s: %s: %q", kind.name, p, why)
				}
			}
			if why := guard(inside); why != "" {
				t.Errorf("the %s itself: %q", kind.name, why)
			}
		})
	}
	// Windows' own attributes on a plain folder: not a link.
	guard := setLinkPlaceGuard(ScheduledJob{ID: "m", BackupType: "machine", ImageFolders: []string{docs}}, nil)
	if why := guard(filepath.Join(docs, "Plain", "a.txt")); why != "" {
		t.Errorf("a hidden, system, read-only folder: %q", why)
	}
	if why := linkOnTheWay(docs, filepath.Join(docs, "Plain", "a.txt")); why != "" {
		t.Errorf("a hidden, system, read-only folder on the way: %q", why)
	}
}
