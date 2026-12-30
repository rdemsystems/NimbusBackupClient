package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// linkTestFolder makes link lead to the folder target: a junction on
// Windows (which any account may make), a symbolic link elsewhere.
func linkTestFolder(t *testing.T, link, target string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Fatalf("mklink /J %s: %v: %s", link, err, out)
		}
		return
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

// swapTestFolder moves the folder dir aside and puts a link to target in its
// place, as someone who owns the folder could between a preview and a run.
func swapTestFolder(t *testing.T, dir, target string) {
	t.Helper()
	if err := os.Rename(dir, dir+"-was"); err != nil {
		t.Fatal(err)
	}
	linkTestFolder(t, dir, target)
}

// writeTestFiles makes each file (and the folders above it) with its name
// as its content.
func writeTestFiles(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(filepath.Base(p)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// mustExist fails the test for each path that is not there (Lstat).
func mustExist(t *testing.T, what string, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("%s: %s is gone: %v", what, p, err)
		}
	}
}

// A machine set's folder that is a link, or is reached through one, is
// refused, naming it; a plain one, one that is not there, and one with a
// link inside it are not; a folder set is not looked at here.
func TestSetFolderLinkProblem(t *testing.T) {
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	outside := filepath.Join(base, "outside")
	plain := filepath.Join(base, "plain", "Documents")
	for _, d := range []string{outside, plain, filepath.Join(base, "real", "Documents")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	linkTestFolder(t, filepath.Join(plain, "Projects"), outside)
	linked := filepath.Join(base, "linked")
	linkTestFolder(t, linked, outside)
	parent := filepath.Join(base, "parent")
	linkTestFolder(t, parent, filepath.Join(base, "real"))

	for _, c := range []struct {
		name, dir, want, at string
	}{
		{"plain folder, a link inside", plain, "", ""},
		{"not there", filepath.Join(base, "gone", "Documents"), "", ""},
		{"the folder is a link", linked, "is a symbolic link or junction", linked},
		{"a folder above is a link", filepath.Join(parent, "Documents"), "is reached through", parent},
	} {
		err := setFolderLinkProblem(c.dir)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: refused: %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), quotePath(c.dir)) || !strings.Contains(err.Error(), quotePath(c.at))):
			t.Errorf("%s: %v, want %q naming %s", c.name, err, c.want, c.at)
		}
		machine := ScheduledJob{ID: "m", Name: "PC", BackupType: "machine", ImageFolders: []string{plain, c.dir}}
		if err := checkSetFolderLinks(machine); (err != nil) != (c.want != "") {
			t.Errorf("%s: machine set: %v", c.name, err)
		}
		folderSet := ScheduledJob{ID: "d", Name: "Docs", BackupType: "directory", BackupDirs: []string{c.dir}}
		if err := checkSetFolderLinks(folderSet); err != nil {
			t.Errorf("%s: folder set: %v", c.name, err)
		}
	}
}

// The scan and the preview walk no set folder that is a link or reached
// through one, and the check before acting sees one swapped in since.
func TestSetFolderLinksStopWalk(t *testing.T) {
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	outside := filepath.Join(base, "outside")
	docs := filepath.Join(base, "Docs")
	writeTestFiles(t, filepath.Join(outside, "secret.txt"), filepath.Join(docs, "a.txt"))
	job := ScheduledJob{ID: "m", Name: "PC", BackupType: "machine", ImageFolders: []string{docs}}
	live, err := (&App{}).liveFolders(job, snapshotIndex{}, SetSnapshot{}, nil)
	if err != nil || len(live) != 1 {
		t.Fatalf("plain set folder: %v, %v", live, err)
	}
	if err := recheckSetFolders(job); err != nil {
		t.Fatalf("plain set folder rechecked: %v", err)
	}
	swapTestFolder(t, docs, outside)
	if _, err := (&App{}).liveFolders(job, snapshotIndex{}, SetSnapshot{}, nil); err == nil || !strings.Contains(err.Error(), "symbolic link or junction") {
		t.Errorf("walked a set folder that is a link: %v", err)
	}
	if err := recheckSetFolders(job); err == nil || !strings.Contains(err.Error(), quotePath(docs)) {
		t.Errorf("a set folder swapped for a link since the plan: %v", err)
	}
	// A folder above it.
	up := filepath.Join(base, "up")
	linkTestFolder(t, up, filepath.Join(base, "Docs-was"))
	job.ImageFolders = []string{filepath.Join(up, "Sub")}
	if _, err := (&App{}).liveFolders(job, snapshotIndex{}, SetSnapshot{}, nil); err == nil || !strings.Contains(err.Error(), "is reached through") {
		t.Errorf("walked a set folder reached through a link: %v", err)
	}
}

// A roll back of a machine set's folder sets aside, removes and restores
// nothing through a link on the way: one there at the preview, and one
// swapped in for a folder after it. Those files are named and left as they
// are; the rest of the roll back goes on.
func TestRollbackMovesSetFolderLinks(t *testing.T) {
	deployTestDir(t)
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	stubRunFolderStore(t, base)
	docs := filepath.Join(base, "Docs")
	outside := filepath.Join(base, "outside")
	later := filepath.Join(base, "later")
	writeTestFiles(t,
		filepath.Join(docs, "Keep", "c.txt"),
		filepath.Join(docs, "Later", "b.txt"),
		filepath.Join(outside, "a.txt"),
		filepath.Join(outside, "x.txt"),
		filepath.Join(later, "b.txt"))
	if err := os.MkdirAll(filepath.Join(outside, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	linkTestFolder(t, filepath.Join(docs, "Projects"), outside)
	job := ScheduledJob{ID: "m", Name: "PC", BackupType: "machine", ImageFolders: []string{docs}}
	folders := setFoldersOf(job)
	if len(folders) != 1 {
		t.Fatalf("folders %+v", folders)
	}
	fb := folders[0].Base
	plan := &rollbackPlan{
		job:     job,
		cfg:     &Config{},
		snap:    SetSnapshot{ID: "2026-12-19T22:00:00Z", Archives: []string{fb}},
		folders: folders,
		compares: map[string]CompareResult{fb: {
			Missing: []IndexEntry{{Path: "Keep/n.txt"}, {Path: "Projects/m.txt"}},
			Changed: []ChangedFile{{Snap: IndexEntry{Path: "Keep/c.txt"}}, {Snap: IndexEntry{Path: "Projects/a.txt"}}, {Snap: IndexEntry{Path: "Later/b.txt"}}},
			New:     []IndexEntry{{Path: "Projects/x.txt"}},
			NewDirs: []IndexEntry{{Path: "Projects/sub", IsDir: true}},
		}},
	}
	// Later was a plain folder at the preview: swapped for a link since.
	swapTestFolder(t, filepath.Join(docs, "Later"), later)

	a := &App{config: &Config{}}
	m, _, runs, err := a.applyRollbackMoves(context.Background(), plan, rollbackExact, false, func(float64, string) {}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Moved) != 1 || !samePath(m.Moved[0].From, filepath.Join(docs, "Keep", "c.txt")) {
		t.Errorf("moved %+v", m.Moved)
	}
	if len(m.MoveFailed) != 3 {
		t.Errorf("not set aside %q, want Projects/a.txt, Later/b.txt and Projects/x.txt", m.MoveFailed)
	}
	for _, f := range m.MoveFailed {
		if !strings.Contains(f, "symbolic link or junction") {
			t.Errorf("not set aside for another reason: %s", f)
		}
	}
	if len(m.NotRestored) != 1 || !strings.Contains(m.NotRestored[0], filepath.Join("Projects", "m.txt")) {
		t.Errorf("not restored %q", m.NotRestored)
	}
	if len(m.RemovedDirs) != 0 {
		t.Errorf("removed folders %q", m.RemovedDirs)
	}
	if len(runs) != 1 {
		t.Fatalf("%d restores", len(runs))
	}
	got := strings.Join(runs[0].ArchiveIncludes[fb], "|")
	if got != "Keep/n.txt|Keep/c.txt" {
		t.Errorf("restore includes %q", got)
	}
	mustExist(t, "behind the links", filepath.Join(outside, "a.txt"), filepath.Join(outside, "x.txt"),
		filepath.Join(outside, "sub"), filepath.Join(later, "b.txt"))
	if w := notRestoredWarning(len(m.NotRestored)); !strings.Contains(w, "1 file was not restored") {
		t.Errorf("warning %q", w)
	}
}

// The set's folder itself swapped for a link after the preview: the roll
// back stops before it sets anything aside, and leaves nothing behind.
func TestRollbackStopsWhenSetFolderSwapped(t *testing.T) {
	deployTestDir(t)
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	stubRunFolderStore(t, base)
	docs := filepath.Join(base, "Docs")
	outside := filepath.Join(base, "outside")
	writeTestFiles(t, filepath.Join(docs, "c.txt"), filepath.Join(outside, "c.txt"))
	job := ScheduledJob{ID: "m", Name: "PC", BackupType: "machine", ImageFolders: []string{docs}}
	folders := setFoldersOf(job)
	fb := folders[0].Base
	plan := &rollbackPlan{
		job:      job,
		cfg:      &Config{},
		snap:     SetSnapshot{ID: "2026-12-19T22:00:00Z", Archives: []string{fb}},
		folders:  folders,
		compares: map[string]CompareResult{fb: {Changed: []ChangedFile{{Snap: IndexEntry{Path: "c.txt"}}}}},
		recheck:  func() error { return recheckSetFolders(job) },
	}
	swapTestFolder(t, docs, outside)
	a := &App{config: &Config{}}
	if _, _, _, err := a.applyRollbackMoves(context.Background(), plan, rollbackReplace, false, func(float64, string) {}, nil, nil); err == nil ||
		!strings.Contains(err.Error(), "symbolic link or junction") || !strings.Contains(err.Error(), "Nothing was changed") {
		t.Errorf("rolled back through a set folder swapped for a link: %v", err)
	}
	mustExist(t, "behind the link", filepath.Join(outside, "c.txt"))
	if _, err := os.Lstat(rollbackSafetyRoot(docs)); !os.IsNotExist(err) {
		t.Errorf("safety folder left behind: %v", err)
	}
}

// Just before a restore starts, the files with a link on the way from their
// folder are left out of it and named; one with none left is not run.
func TestNarrowThroughLinks(t *testing.T) {
	root := filepath.Join(realTempDir(t), "Docs")
	outside := filepath.Join(filepath.Dir(root), "outside")
	for _, d := range []string{filepath.Join(root, "plain"), outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	linkTestFolder(t, filepath.Join(root, "link"), outside)
	for _, c := range []struct {
		name     string
		includes []string
		roots    map[string]string
		want     string // the includes left, joined with |
		skipped  int
		left     bool
	}{
		{"plain and gone", []string{"plain/a.txt", "gone/b.txt"}, map[string]string{"A": root}, "plain/a.txt|gone/b.txt", 0, true},
		{"one through a link", []string{"plain/a.txt", "link/b.txt", "link/deep/c.txt"}, map[string]string{"A": root}, "plain/a.txt", 2, true},
		{"all through a link", []string{"link/b.txt"}, map[string]string{"A": root}, "", 1, false},
		{"no root (another folder)", []string{"link/b.txt"}, map[string]string{}, "link/b.txt", 0, true},
	} {
		o := RestoreOptions{ArchiveIncludes: map[string][]string{"A": c.includes}, ArchiveRoots: c.roots}
		var skipped []string
		left := narrowThroughLinks(&o, func(path, why string) {
			if !strings.Contains(why, "symbolic link or junction") || !pathWithin(path, filepath.Join(root, "link")) {
				t.Errorf("%s: skipped %s: %s", c.name, path, why)
			}
			skipped = append(skipped, path)
		})
		if got := strings.Join(o.ArchiveIncludes["A"], "|"); got != c.want || len(skipped) != c.skipped || left != c.left {
			t.Errorf("%s: left %q (%v), skipped %q", c.name, got, left, skipped)
		}
	}
}

// The restore's place guard for a machine set refuses a place with a link
// on the way from the set's folder, and asks who's own guard after it; a
// folder set's restores keep who's own guard as it is.
func TestSetLinkPlaceGuard(t *testing.T) {
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	docs := filepath.Join(base, "Docs")
	outside := filepath.Join(base, "outside")
	for _, d := range []string{filepath.Join(docs, "plain"), outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(docs, "link")
	linkTestFolder(t, link, outside)
	inner := func(p string) string {
		if filepath.Base(p) == "inner.txt" {
			return "refused by its own guard"
		}
		return ""
	}
	guard := setLinkPlaceGuard(ScheduledJob{ID: "m", BackupType: "machine", ImageFolders: []string{docs}}, inner)
	cases := []struct {
		name, path, want string
	}{
		{"plain", filepath.Join(docs, "plain", "a.txt"), ""},
		{"not there yet", filepath.Join(docs, "new", "deep", "a.txt"), ""},
		{"through the link", filepath.Join(link, "a.txt"), "symbolic link or junction"},
		{"the link itself, made or removed as a link", link, ""},
		{"outside the set's folders", filepath.Join(outside, "a.txt"), ""},
		{"who's own guard", filepath.Join(docs, "plain", "inner.txt"), "refused by its own guard"},
	}
	if runtime.GOOS == "windows" {
		cases = append(cases, struct{ name, path, want string }{"long form", `\\?\` + filepath.Join(link, "a.txt"), "symbolic link or junction"})
	}
	for _, c := range cases {
		got := guard(c.path)
		if (c.want == "" && got != "") || (c.want != "" && !strings.Contains(got, c.want)) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if g := setLinkPlaceGuard(ScheduledJob{ID: "d", BackupType: "directory", BackupDirs: []string{docs}}, nil); g != nil {
		t.Error("a folder set's restore got a place guard")
	}
}

// Undo of a roll back of a machine set removes and puts back nothing through
// a link on the way from the set's folder, and does the rest; Undo and
// Delete kept versions refuse a record whose set folder is now a link.
func TestUndoSetFolderLinks(t *testing.T) {
	deployTestDir(t)
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	stubRunFolderStore(t, base)
	docs := filepath.Join(base, "Docs")
	outside := filepath.Join(base, "outside")
	set := ScheduledJob{ID: "m", Name: "PC", BackupType: "machine", ImageFolders: []string{docs}}
	writeTestJobs(t, set)
	safety := filepath.Join(rollbackSafetyRoot(docs), "PC", "20261229-101500")
	kept := filepath.Join(safety, "Docs", "Projects", "b.txt")
	writeTestFiles(t, filepath.Join(docs, "Keep", "r.txt"), filepath.Join(outside, "a.txt"), kept)
	linkTestFolder(t, filepath.Join(docs, "Projects"), outside)
	manifest := filepath.Join(safety, "rollback.json")
	m := &rollbackManifest{
		JobID: "m", SetName: "PC", Created: time.Date(2026, 12, 29, 10, 15, 0, 0, time.UTC), Status: "done",
		Restored:    []string{filepath.Join(docs, "Keep", "r.txt"), filepath.Join(docs, "Projects", "a.txt")},
		Moved:       []rollbackMove{{From: filepath.Join(docs, "Projects", "b.txt"), To: kept, Kind: "replaced"}},
		SafetyRoots: []string{safety},
	}
	if err := writeRollbackManifest(manifest, m); err != nil {
		t.Fatal(err)
	}
	a := &App{config: &Config{}}
	msg, err := a.undoRollbackFor(appActor, manifest)
	if err != nil || !strings.Contains(msg, "completed with warnings") {
		t.Fatalf("undo: %q, %v", msg, err)
	}
	if _, err := os.Lstat(filepath.Join(docs, "Keep", "r.txt")); !os.IsNotExist(err) {
		t.Errorf("the restored file in a plain folder is still there: %v", err)
	}
	mustExist(t, "undo through a link", filepath.Join(outside, "a.txt"), kept)
	if _, err := os.Lstat(filepath.Join(outside, "b.txt")); !os.IsNotExist(err) {
		t.Errorf("a kept version was put back through the link: %v", err)
	}

	// The set's folder itself now a link: neither undone nor deleted.
	swapTestFolder(t, docs, outside)
	if _, err := a.undoRollbackFor(appActor, manifest); err == nil || !strings.Contains(err.Error(), "symbolic link or junction") || !strings.Contains(err.Error(), "nothing was changed") {
		t.Errorf("undo with the set folder a link: %v", err)
	}
	if err := a.deleteRollbackCopiesFor(appActor, manifest); err == nil || !strings.Contains(err.Error(), "nothing was deleted") {
		t.Errorf("delete kept versions with the set folder a link: %v", err)
	}
	mustExist(t, "kept versions", kept)
}
