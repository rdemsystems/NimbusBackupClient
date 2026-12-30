//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A symbolic link above a set's folder that the system placed (owned by
// root, in a folder of root's that no one else may write to, or that has the
// sticky bit), as Fedora Silverblue's /home is, does not refuse the folder;
// one a user owns, one in a folder others may write to, and the set's folder
// itself as such a link do. The owners are given by the test, which cannot
// make files of root's.
func TestSystemPlacedAncestorLink(t *testing.T) {
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	sys := filepath.Join(base, "sys")
	varHome := filepath.Join(base, "var", "home")
	for _, d := range []string{sys, filepath.Join(varHome, "alice", "Docs")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(sys, 0o755); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(sys, "home")
	if err := os.Symlink(varHome, home); err != nil {
		t.Fatal(err)
	}
	asSet := filepath.Join(sys, "docs")
	if err := os.Symlink(filepath.Join(varHome, "alice", "Docs"), asSet); err != nil {
		t.Fatal(err)
	}
	docs := filepath.Join(home, "alice", "Docs")

	owners := map[string]uint32{}
	oldOwner, oldPlaced := fileOwnerUID, osPlacedLink
	t.Cleanup(func() { fileOwnerUID, osPlacedLink = oldOwner, oldPlaced })
	fileOwnerUID = func(p string, _ os.FileInfo) (uint32, bool) {
		if uid, ok := owners[filepath.Clean(p)]; ok {
			return uid, true
		}
		return 1000, true
	}
	osPlacedLink = systemPlacedLink

	// Owned by a user: refused, as before.
	if err := setFolderLinkProblem(docs); err == nil || !strings.Contains(err.Error(), "is reached through") {
		t.Errorf("a user's link above the set's folder: %v", err)
	}
	// Root's, in a folder of root's no one else writes to: the system's.
	owners[home], owners[sys], owners[asSet] = 0, 0, 0
	if err := setFolderLinkProblem(docs); err != nil {
		t.Errorf("the system's link above the set's folder: %v", err)
	}
	if err := runFolderLinkProblem(docs); err != nil {
		t.Errorf("the system's link above a folder chosen for a run: %v", err)
	}
	// Never the set's folder itself.
	if err := setFolderLinkProblem(asSet); err == nil || !strings.Contains(err.Error(), "is a symbolic link or junction") {
		t.Errorf("the set's folder a link of root's: %v", err)
	}
	// Its folder writable by others: anyone could have put it there.
	if err := os.Chmod(sys, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := setFolderLinkProblem(docs); err == nil || !strings.Contains(err.Error(), "is reached through") {
		t.Errorf("a link of root's in a folder everyone writes to: %v", err)
	}
	// With the sticky bit no one but root removes or replaces root's link.
	if err := os.Chmod(sys, 0o777|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	if err := setFolderLinkProblem(docs); err != nil {
		t.Errorf("a link of root's in a sticky folder: %v", err)
	}
	// Its folder a user's: refused.
	if err := os.Chmod(sys, 0o755); err != nil {
		t.Fatal(err)
	}
	owners[sys] = 1000
	if err := setFolderLinkProblem(docs); err == nil || !strings.Contains(err.Error(), "is reached through") {
		t.Errorf("a link of root's in a user's folder: %v", err)
	}
}

// A folder on the way to a set's folder that cannot be looked at refuses the
// folder, naming it, rather than ending the look there.
func TestSetFolderUnreadableComponent(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root looks into every folder")
	}
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	shut := filepath.Join(base, "shut")
	docs := filepath.Join(shut, "in", "Docs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shut, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(shut, 0o755) })
	err := setFolderLinkProblem(docs)
	if err == nil || !strings.Contains(err.Error(), "cannot be checked") || !strings.Contains(err.Error(), quotePath(docs)) {
		t.Errorf("a folder on the way that cannot be looked at: %v", err)
	}
}
