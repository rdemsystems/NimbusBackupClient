//go:build !windows

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pbscommon"
)

// A symbolic link above a set's folder that the system placed (owned by
// root, in a folder of root's that no one else may write to), as Fedora
// Silverblue's /home is, does not refuse the folder; one a user owns, one in
// a folder others may write to (sticky or not), and the set's folder itself
// as such a link do. The owners are given by the test, which cannot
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
	// Nor with the sticky bit: the folder is still open to others.
	if err := os.Chmod(sys, 0o777|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	if err := setFolderLinkProblem(docs); err == nil || !strings.Contains(err.Error(), "is reached through") {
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

// A link the system placed is followed to where it leads, and the folders
// there are looked at too: root's /opt/data leading into bob's folder is
// accepted while bob's data is a folder, refused once bob makes it a link.
func TestSystemPlacedLinkTargetChecked(t *testing.T) {
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	sys := filepath.Join(base, "sys")
	bobData := filepath.Join(base, "bob", "data")
	etc := filepath.Join(base, "etc")
	for _, d := range []string{sys, filepath.Join(bobData, "Docs"), filepath.Join(etc, "Docs")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(sys, 0o755); err != nil {
		t.Fatal(err)
	}
	optData := filepath.Join(sys, "opt-data")
	if err := os.Symlink(bobData, optData); err != nil {
		t.Fatal(err)
	}
	owners := map[string]uint32{optData: 0, sys: 0}
	oldOwner, oldPlaced := fileOwnerUID, osPlacedLink
	t.Cleanup(func() { fileOwnerUID, osPlacedLink = oldOwner, oldPlaced })
	fileOwnerUID = func(p string, _ os.FileInfo) (uint32, bool) {
		if uid, ok := owners[filepath.Clean(p)]; ok {
			return uid, true
		}
		return 1000, true
	}
	osPlacedLink = systemPlacedLink
	docs := filepath.Join(optData, "Docs")
	if err := setFolderLinkProblem(docs); err != nil {
		t.Errorf("root's link to a plain folder: %v", err)
	}
	// bob puts a link to /etc in the place of his data folder.
	if err := os.Rename(bobData, bobData+"-was"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(etc, bobData); err != nil {
		t.Fatal(err)
	}
	if err := setFolderLinkProblem(docs); err == nil || !strings.Contains(err.Error(), "is reached through") || !strings.Contains(err.Error(), quotePath(bobData)) {
		t.Errorf("root's link to bob's link: %v", err)
	}
}

// A missing file whose place is now a symbolic link (the walk leaves links
// out) is counted by the preview as left for the link, named as itself, as
// the restore refuses it (linkInPlaceOf); a file in a folder that cannot be
// looked at is not counted as one.
func TestRollbackPreviewLinkInPlace(t *testing.T) {
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	docs := filepath.Join(base, "Docs")
	writeTestFiles(t, filepath.Join(docs, "Keep", "c.txt"), filepath.Join(base, "secret.txt"))
	if err := os.Symlink(filepath.Join(base, "secret.txt"), filepath.Join(docs, "Keep", "n.txt")); err != nil {
		t.Fatal(err)
	}
	job := ScheduledJob{ID: "m", Name: "PC", BackupType: "machine", ImageFolders: []string{docs}}
	dir := setFoldersOf(job)[0].Dir
	c := CompareResult{Missing: []IndexEntry{{Path: "Keep/n.txt", Size: 7}, {Path: "Keep/m.txt", Size: 3}}}
	pv := &RollbackPreview{}
	pv.add(dir, c, mustPreviewLinks(t, job))
	want := filepath.Join(dir, "Keep", "n.txt")
	if pv.MissingCount != 1 || pv.LinkMissingCount != 1 || len(pv.Links) != 1 || pv.Links[0] != want {
		t.Errorf("missing %d, left for a link %d, links %q; want %s", pv.MissingCount, pv.LinkMissingCount, pv.Links, want)
	}
	if os.Geteuid() == 0 {
		return
	}
	shut := filepath.Join(docs, "Keep")
	if err := os.Chmod(shut, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(shut, 0o755) })
	c = CompareResult{Missing: []IndexEntry{{Path: "Keep/in/x.txt", Size: 1}}}
	pv = &RollbackPreview{}
	pv.add(dir, c, mustPreviewLinks(t, job))
	if pv.MissingCount != 1 || pv.LinkMissingCount != 0 {
		t.Errorf("below a folder that cannot be looked at: missing %d, left for a link %d", pv.MissingCount, pv.LinkMissingCount)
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
	// Its identity cannot be read when the run starts: the run is refused,
	// rather than run without the check.
	if _, err := newSetLinkGuard(ScheduledJob{ID: "m", BackupType: "machine", ImageFolders: []string{docs}}, nil); err == nil || !strings.Contains(err.Error(), "cannot be checked") {
		t.Errorf("a guard for a set's folder that cannot be looked at: %v", err)
	}
}

// A roll back that cannot look at a folder on the way to a file (no link)
// does not set it aside, and says so as a failed move with the real
// reason, not as one left for a link; the restore is not told it is a link
// either.
func TestRollbackMoveUnreadableFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root looks into every folder")
	}
	deployTestDir(t)
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	stubRunFolderStore(t, base)
	docs := filepath.Join(base, "Docs")
	shut := filepath.Join(docs, "shut")
	writeTestFiles(t, filepath.Join(shut, "in", "c.txt"), filepath.Join(docs, "d.txt"))
	job := ScheduledJob{ID: "m", Name: "PC", BackupType: "machine", ImageFolders: []string{docs}}
	folders := setFoldersOf(job)
	fb := folders[0].Base
	links := mustLinkGuard(t, job, nil)
	plan := &rollbackPlan{
		job:      job,
		cfg:      &Config{},
		snap:     SetSnapshot{ID: "2026-12-19T22:00:00Z", Archives: []string{fb}},
		folders:  folders,
		compares: map[string]CompareResult{fb: {Changed: []ChangedFile{{Snap: IndexEntry{Path: "shut/in/c.txt"}}, {Snap: IndexEntry{Path: "d.txt"}}}}},
		links:    links,
	}
	if err := os.Chmod(shut, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(shut, 0o755) })
	a := &App{config: &Config{}}
	m, _, _, err := a.applyRollbackMoves(context.Background(), plan, rollbackReplace, false, func(float64, string) {}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.LinkLeft) != 0 || len(m.MoveFailed) != 1 || !strings.Contains(m.MoveFailed[0], "cannot be checked") {
		t.Errorf("failed %q, left for a link %q", m.MoveFailed, m.LinkLeft)
	}
	if len(m.Moved) != 1 {
		t.Errorf("moved %+v, want d.txt", m.Moved)
	}
	why, _ := links.check(filepath.Join(shut, "in", "c.txt"))
	if why == "" || links.Expected()(why) {
		t.Errorf("a folder that cannot be looked at: %q, counted as a link", why)
	}
}

// A missing file below a folder that cannot be looked at (no link) is not
// named as left for a link: it is given to the restore, whose guard gives
// the same answer, and the restore counts it as failed.
func TestRollbackMissingUnreadableFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root looks into every folder")
	}
	deployTestDir(t)
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	stubRunFolderStore(t, base)
	docs := filepath.Join(base, "Docs")
	shut := filepath.Join(docs, "shut")
	if err := os.MkdirAll(filepath.Join(shut, "in"), 0o755); err != nil {
		t.Fatal(err)
	}
	job := ScheduledJob{ID: "m", Name: "PC", BackupType: "machine", ImageFolders: []string{docs}}
	folders := setFoldersOf(job)
	fb := folders[0].Base
	links := mustLinkGuard(t, job, nil)
	plan := &rollbackPlan{
		job:      job,
		cfg:      &Config{},
		snap:     SetSnapshot{ID: "2026-12-19T22:00:00Z", Archives: []string{fb}},
		folders:  folders,
		compares: map[string]CompareResult{fb: {Missing: []IndexEntry{{Path: "shut/in/m.txt"}}}},
		links:    links,
	}
	if err := os.Chmod(shut, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(shut, 0o755) })
	a := &App{config: &Config{}}
	m, _, runs, err := a.applyRollbackMoves(context.Background(), plan, rollbackReplace, false, func(float64, string) {}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.NotRestored) != 0 {
		t.Errorf("named as left for a link: %q", m.NotRestored)
	}
	given := false
	for _, o := range runs {
		for _, inc := range o.ArchiveIncludes {
			for _, p := range inc {
				given = given || p == "shut/in/m.txt"
			}
		}
	}
	if !given {
		t.Fatalf("not given to the restore: %+v", runs)
	}
	full := filepath.Join(shut, "in", "m.txt")
	why := links.Place()(full)
	if why == "" || !strings.Contains(why, "cannot be checked") {
		t.Fatalf("the restore's guard: %q", why)
	}
	extracted := []pbscommon.PXARExtractedFile{{Path: full, Skipped: true, Ext: &pbscommon.PXARFileExtras{SkipReason: why}}}
	opts := RestoreOptions{ExpectedSkip: links.Expected()}
	failed, _, _ := finishExtraction(opts, pbscommon.FileSlice(extracted), 0.95, func(float64, string) {}, func(string, string) {})
	if failed != 1 {
		t.Errorf("the restore counted %d failed, want 1", failed)
	}
}
