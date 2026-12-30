package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"pbscommon"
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

// mustLinkGuard is newSetLinkGuard, failing the test on an error.
func mustLinkGuard(t *testing.T, job ScheduledJob, place func(string) string) *setLinkGuard {
	t.Helper()
	g, err := newSetLinkGuard(job, place)
	if err != nil {
		t.Fatal(err)
	}
	return g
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
	// Left for the link, with their own count, not as moves that failed.
	if len(m.LinkLeft) != 3 || len(m.MoveFailed) != 0 {
		t.Errorf("left for a link %q, failed %q, want Projects/a.txt, Later/b.txt and Projects/x.txt left", m.LinkLeft, m.MoveFailed)
	}
	for _, f := range m.LinkLeft {
		if !strings.Contains(f, "symbolic link or junction") {
			t.Errorf("left for another reason: %s", f)
		}
	}
	if w := linkLeftWarning(len(m.LinkLeft)); !strings.Contains(w, "3 files were left as they are") {
		t.Errorf("warning %q", w)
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
	if w := notRestoredWarning(len(m.NotRestored)); !strings.Contains(w, "1 file or folder was not restored") {
		t.Errorf("warning %q", w)
	}
}

// The roll back's summary counts each file once: one set aside whose new
// version was then not restored (a link put on the way meanwhile) is not
// counted as replaced, and what was left undone is said.
func TestRollbackSummaryCounts(t *testing.T) {
	dir := filepath.Join(realTempDir(t), "Docs")
	p := func(name string) string { return filepath.Join(dir, name) }
	m := &rollbackManifest{
		Moved: []rollbackMove{
			{From: p("changed.txt"), Kind: "replaced"},
			{From: p("dropped.txt"), Kind: "replaced"},
			{From: p("added.txt"), Kind: "removed"},
		},
		Restored:    []string{p("changed.txt"), p("missing.txt")},
		NotRestored: []string{p("dropped.txt") + ": a link"},
		LinkLeft:    []string{p("left.txt") + ": a link", p("left2.txt") + ": a link"},
	}
	got := rollbackSummary(m, filepath.Join(dir, "safety", "rollback.json"))
	for _, want := range []string{
		"Restored 1 files, replaced 1, removed 1",
		"1 not restored, as a symbolic link or junction is on the way or in the place",
		"1 set aside and not restored again, which Undo puts back",
		"2 left as they are",
		"Previous versions kept in " + filepath.Join(dir, "safety"),
	} {
		if !strings.Contains(got, want) {
			t.Errorf("summary %q, want %q in it", got, want)
		}
	}
	// Nothing restored at all: never a negative count.
	m.Restored = nil
	if got := rollbackSummary(m, filepath.Join(dir, "safety", "rollback.json")); !strings.Contains(got, "Restored 0 files, replaced 0, removed 1") {
		t.Errorf("summary %q", got)
	}
}

// A folder of the restore whose place became a link (a folder of the backup
// swapped for a junction to another one) is refused, with a reason the run
// counts as a warning, and the passes after the restore put nothing on where
// it leads; a link the restore made itself is let be.
func TestFolderInPlaceOfLink(t *testing.T) {
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	docs := filepath.Join(base, "Docs")
	target := filepath.Join(base, "System32-like")
	for _, d := range []string{filepath.Join(docs, "X"), filepath.Join(docs, "Made"), target} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(target, old, old); err != nil {
		t.Fatal(err)
	}
	swapTestFolder(t, filepath.Join(docs, "X"), target)
	made := filepath.Join(docs, "MadeLink")
	linkTestFolder(t, made, filepath.Join(docs, "Made"))
	x := filepath.Join(docs, "X")

	why := linkInPlaceOf(x)
	if !strings.Contains(why, "in the place of what is restored there") {
		t.Fatalf("a folder in the place of a link: %q", why)
	}
	links := mustLinkGuard(t, ScheduledJob{ID: "m", BackupType: "machine", ImageFolders: []string{docs}}, nil)
	if !links.Expected()(why) {
		t.Errorf("not a warning: %q", why)
	}
	// Narrowed out before the restore starts.
	o := RestoreOptions{ArchiveIncludes: map[string][]string{"A": {"X", "Made"}}, ArchiveRoots: map[string]string{"A": docs}}
	var skipped []string
	narrowThroughLinks(&o, func(path, why string) { skipped = append(skipped, path) })
	if len(skipped) != 1 || !samePath(skipped[0], x) || strings.Join(o.ArchiveIncludes["A"], "|") != "Made" {
		t.Errorf("narrowed: skipped %q, left %q", skipped, o.ArchiveIncludes["A"])
	}
	// The folder times pass after the restore: X is left as it is, the link
	// the restore made is not refused.
	extracted := pbscommon.FileSlice{
		{Path: x, IsDir: true, ModTime: time.Now().Unix(), ModTimeSet: true},
		{Path: made, Mode: os.ModeSymlink | 0o777},
	}
	guard := noLinksInPlaceGuard(extracted, links.Place())
	if why := guard(made); why != "" {
		t.Errorf("a link the restore made: %q", why)
	}
	applied, failed, err := pbscommon.ApplyDirTimesOf(pbscommon.WithPlaceGuard(extracted, guard))
	if err != nil || applied != 0 || failed != 1 {
		t.Errorf("folder times: applied %d, failed %d, %v", applied, failed, err)
	}
	if fi, err := os.Stat(target); err != nil || !fi.ModTime().Equal(old) {
		t.Errorf("the time of where the link leads changed: %v, %v", fi.ModTime(), err)
	}
}

// A folder above a set's folder swapped for a link while the run goes on is
// seen by the guard (the set's folder is not the one the run started with),
// and what it refuses then is a warning.
func TestSetLinkGuardRootSwapped(t *testing.T) {
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	up := filepath.Join(base, "up")
	docs := filepath.Join(up, "Docs")
	other := filepath.Join(base, "other")
	for _, d := range []string{docs, filepath.Join(other, "Docs")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	links := mustLinkGuard(t, ScheduledJob{ID: "m", BackupType: "machine", ImageFolders: []string{docs}}, nil)
	guard := links.Place()
	if why := guard(filepath.Join(docs, "a.txt")); why != "" {
		t.Fatalf("before the swap: %q", why)
	}
	swapTestFolder(t, up, other)
	why := guard(filepath.Join(docs, "a.txt"))
	if !strings.Contains(why, "is not the folder this run started with") {
		t.Fatalf("after the swap: %q", why)
	}
	if !links.Expected()(why) {
		t.Errorf("not a warning: %q", why)
	}
	// A set's folder that was not there yet is taken as the restore makes it.
	gone := filepath.Join(base, "later", "Docs")
	lateGuard := mustLinkGuard(t, ScheduledJob{ID: "m", BackupType: "machine", ImageFolders: []string{gone}}, nil)
	late := lateGuard.Place()
	if err := os.MkdirAll(gone, 0o755); err != nil {
		t.Fatal(err)
	}
	if why := late(filepath.Join(gone, "a.txt")); why != "" {
		t.Errorf("a set's folder made by the restore: %q", why)
	}
	// Removed since (no link): refused, but as a failure, not a warning.
	if err := os.Rename(gone, gone+"-moved"); err != nil {
		t.Fatal(err)
	}
	why = late(filepath.Join(gone, "a.txt"))
	if !strings.Contains(why, "is gone since this run started") {
		t.Fatalf("a set's folder removed since: %q", why)
	}
	if lateGuard.Expected()(why) {
		t.Errorf("a removed folder counted as a link: %q", why)
	}
	// A set's folder that is a link when the run starts refuses the run.
	if _, err := newSetLinkGuard(ScheduledJob{ID: "m", BackupType: "machine", ImageFolders: []string{up}}, nil); err == nil || !strings.Contains(err.Error(), "symbolic link or junction") {
		t.Errorf("a guard for a set's folder that is a link: %v", err)
	}
}

// A folder above a set's folder swapped for a link after the roll back was
// planned: nothing is set aside or removed, each file is named as left for
// a link, and nothing behind the link is touched.
func TestRollbackMovesAfterAncestorSwap(t *testing.T) {
	deployTestDir(t)
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	stubRunFolderStore(t, base)
	up := filepath.Join(base, "up")
	docs := filepath.Join(up, "Docs")
	other := filepath.Join(base, "other")
	writeTestFiles(t, filepath.Join(docs, "c.txt"), filepath.Join(docs, "n.txt"),
		filepath.Join(other, "Docs", "c.txt"), filepath.Join(other, "Docs", "n.txt"))
	job := ScheduledJob{ID: "m", Name: "PC", BackupType: "machine", ImageFolders: []string{docs}}
	folders := setFoldersOf(job)
	fb := folders[0].Base
	plan := &rollbackPlan{
		job:     job,
		cfg:     &Config{},
		snap:    SetSnapshot{ID: "2026-12-19T22:00:00Z", Archives: []string{fb}},
		folders: folders,
		compares: map[string]CompareResult{fb: {
			Changed: []ChangedFile{{Snap: IndexEntry{Path: "c.txt"}}},
			New:     []IndexEntry{{Path: "n.txt"}},
		}},
		links: mustLinkGuard(t, job, nil),
	}
	swapTestFolder(t, up, other)
	a := &App{config: &Config{}}
	m, _, _, err := a.applyRollbackMoves(context.Background(), plan, rollbackExact, false, func(float64, string) {}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Moved) != 0 || len(m.MoveFailed) != 0 || len(m.LinkLeft) != 2 {
		t.Errorf("moved %+v, failed %q, left for a link %q", m.Moved, m.MoveFailed, m.LinkLeft)
	}
	for _, f := range m.LinkLeft {
		if !strings.Contains(f, "is not the folder this run started with") {
			t.Errorf("left for another reason: %s", f)
		}
	}
	mustExist(t, "behind the link", filepath.Join(other, "Docs", "c.txt"), filepath.Join(other, "Docs", "n.txt"))
}

// A place the guard refuses for a link leaves the entry out as expected: the
// restore completes with warnings, not with failed files, so a roll back's
// record is "done"; another reason still fails it.
func TestGuardRefusalIsWarning(t *testing.T) {
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	docs := filepath.Join(base, "Docs")
	outside := filepath.Join(base, "outside")
	for _, d := range []string{docs, outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	linkTestFolder(t, filepath.Join(docs, "link"), outside)
	links := mustLinkGuard(t, ScheduledJob{ID: "m", BackupType: "machine", ImageFolders: []string{docs}}, nil)
	through := filepath.Join(docs, "link", "a.txt")
	why := links.Place()(through)
	if why == "" {
		t.Fatal("not refused")
	}
	extracted := []pbscommon.PXARExtractedFile{
		{Path: through, Skipped: true, Ext: &pbscommon.PXARFileExtras{SkipReason: why}},
	}
	opts := RestoreOptions{ExpectedSkip: links.Expected()}
	nop := func(float64, string) {}
	stage := func(string, string) {}
	failed, _, err := finishExtraction(opts, pbscommon.FileSlice(extracted), 0.95, nop, stage)
	if err != nil || failed != 0 {
		t.Errorf("a link refusal: %d failed, %v", failed, err)
	}
	var named []string
	eachLinkSkip(extracted, links.Expected(), func(path, why string) { named = append(named, path) })
	if len(named) != 1 || named[0] != through {
		t.Errorf("counted %q", named)
	}
	extracted[0].Ext.SkipReason = "Access is denied."
	if failed, _, _ := finishExtraction(opts, pbscommon.FileSlice(extracted), 0.95, nop, stage); failed != 1 {
		t.Errorf("another reason: %d failed, want 1", failed)
	}
}

// The long forms of a path are read as the set's folders are written.
func TestPlainDrivePath(t *testing.T) {
	for _, c := range [][2]string{
		{`\\?\C:\Users\a`, `C:\Users\a`},
		{`\\?\UNC\server\share\a`, `\\server\share\a`},
		{`\\?\unc\server\share\a`, `\\server\share\a`},
		{`C:\Users\a`, `C:\Users\a`},
		{`\\server\share\a`, `\\server\share\a`},
		{"/home/alice", "/home/alice"},
		{`\\?\Volume{0123}\Users\a`, `\\?\Volume{0123}\Users\a`},
	} {
		if got := plainDrivePath(c[0]); got != c[1] {
			t.Errorf("plainDrivePath(%s) = %s, want %s", c[0], got, c[1])
		}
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
	links := mustLinkGuard(t, ScheduledJob{ID: "m", BackupType: "machine", ImageFolders: []string{docs}}, inner)
	guard := links.Place()
	// The link itself is let be here (a link of the backup is made, or
	// removed, as a link); a folder or file the restore makes in its place is
	// refused (NoLinksInPlace: linkInPlaceOf).
	if why := linkInPlaceOf(link); !strings.Contains(why, "in the place of what is restored there") || !links.Expected()(why) {
		t.Errorf("a folder in the place of the link: %q", why)
	}
	if why := linkInPlaceOf(filepath.Join(docs, "plain")); why != "" {
		t.Errorf("a plain folder in its own place: %q", why)
	}
	// Where a restored link leads is not judged by the set's folders, only
	// by who's own guard.
	if target := links.Target(); target == nil || target(filepath.Join(link, "a.txt")) != "" || target(filepath.Join(docs, "plain", "inner.txt")) == "" {
		t.Error("the guard of where a link leads judges the set's folders, or not who's own")
	}
	if why := guard(filepath.Join(link, "a.txt")); !links.Expected()(why) {
		t.Errorf("a link on the way is not a warning: %q", why)
	}
	if links.Expected()("refused by its own guard") {
		t.Error("who's own refusal taken as a warning")
	}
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
	folderSet := mustLinkGuard(t, ScheduledJob{ID: "d", BackupType: "directory", BackupDirs: []string{docs}}, nil)
	if folderSet.Place() != nil || folderSet.Target() != nil || folderSet.Expected() != nil {
		t.Error("a folder set's restore got a guard")
	}
}

// Undo of a roll back of a machine set removes and puts back nothing through
// a link on the way from the set's folder, and does the rest; Undo refuses a
// record whose set folder is now a link, and Delete kept versions, which
// works only in the safety folders, does not.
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

	// The set's folder itself now a link: not undone, but its kept versions
	// can be deleted, and nothing behind the link is touched.
	swapTestFolder(t, docs, outside)
	if _, err := a.undoRollbackFor(appActor, manifest); err == nil || !strings.Contains(err.Error(), "symbolic link or junction") || !strings.Contains(err.Error(), "nothing was changed") {
		t.Errorf("undo with the set folder a link: %v", err)
	}
	mustExist(t, "kept versions after the refused undo", kept)
	if err := a.deleteRollbackCopiesFor(appActor, manifest); err != nil {
		t.Errorf("delete kept versions with the set folder a link: %v", err)
	}
	if _, err := os.Lstat(kept); !os.IsNotExist(err) {
		t.Errorf("a kept version is still there: %v", err)
	}
	mustExist(t, "behind the link", filepath.Join(outside, "a.txt"))
}

// A set's folder that was not there when the run started is not taken as
// found, nor made, through a link put in the place of a folder above it:
// Docs swapped for a link to another folder that holds a Work (found there)
// or not (it would be made there) refuses both, as a link, and takes
// neither.
func TestMissingSetFolderBehindLink(t *testing.T) {
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	docs := filepath.Join(base, "Docs")
	work := filepath.Join(docs, "Work")
	work2 := filepath.Join(docs, "Work2")
	win := filepath.Join(base, "Windows")
	for _, d := range []string{docs, filepath.Join(win, "Work")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	links := mustLinkGuard(t, ScheduledJob{ID: "m", BackupType: "machine", ImageFolders: []string{work, work2}}, nil)
	place := links.Place()
	swapTestFolder(t, docs, win)
	for _, p := range []string{filepath.Join(work, "a.txt"), filepath.Join(work2, "a.txt")} {
		why := place(p)
		if !strings.Contains(why, "is reached through") || !links.Expected()(why) {
			t.Errorf("%s: %q, want a link refusal", p, why)
		}
	}
	links.mu.Lock()
	taken := links.ids[0] != nil || links.ids[1] != nil
	links.mu.Unlock()
	if taken {
		t.Error("a set's folder behind a link was taken as the run's")
	}
	if _, err := os.Lstat(filepath.Join(win, "Work2")); !os.IsNotExist(err) {
		t.Errorf("a folder was made behind the link: %v", err)
	}
	// Asked again after the restore made it there (as the restore asks once
	// a folder is made): still refused.
	if err := os.MkdirAll(filepath.Join(win, "Work2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if why := place(filepath.Join(work2, "a.txt")); !strings.Contains(why, "is reached through") {
		t.Errorf("made behind the link, asked again: %q", why)
	}
}

// Undo of a roll back whose set folder is gone makes it again and puts the
// kept version back; with a folder above it swapped for a link it is
// refused, and nothing is made where the link leads.
func TestUndoMissingSetFolder(t *testing.T) {
	deployTestDir(t)
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	stubRunFolderStore(t, base)
	docs := filepath.Join(base, "Docs")
	work := filepath.Join(docs, "Work")
	win := filepath.Join(base, "Windows")
	for _, d := range []string{docs, win} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	set := ScheduledJob{ID: "m", Name: "PC", BackupType: "machine", ImageFolders: []string{work}}
	writeTestJobs(t, set)
	a := &App{config: &Config{}}
	record := func(stamp string) (manifest, kept string) {
		safety := filepath.Join(rollbackSafetyRoot(work), "PC", stamp)
		kept = filepath.Join(safety, "Work", "b.txt")
		writeTestFiles(t, kept)
		manifest = filepath.Join(safety, "rollback.json")
		m := &rollbackManifest{
			JobID: "m", SetName: "PC", Created: time.Date(2026, 12, 29, 10, 15, 0, 0, time.UTC), Status: "done",
			Moved:       []rollbackMove{{From: filepath.Join(work, "b.txt"), To: kept, Kind: "replaced"}},
			SafetyRoots: []string{safety},
		}
		if err := writeRollbackManifest(manifest, m); err != nil {
			t.Fatal(err)
		}
		return manifest, kept
	}
	manifest, _ := record("20261229-101500")
	if msg, err := a.undoRollbackFor(appActor, manifest); err != nil || strings.Contains(msg, "completed with warnings") {
		t.Fatalf("undo with the set's folder gone: %q, %v", msg, err)
	}
	mustExist(t, "put back in the folder made again", filepath.Join(work, "b.txt"))

	if err := os.RemoveAll(work); err != nil {
		t.Fatal(err)
	}
	manifest, kept := record("20261229-111500")
	swapTestFolder(t, docs, win)
	if _, err := a.undoRollbackFor(appActor, manifest); err == nil || !strings.Contains(err.Error(), "symbolic link or junction") {
		t.Errorf("undo with a folder above the gone set folder a link: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(win, "Work")); !os.IsNotExist(err) {
		t.Errorf("the set's folder was made where the link leads: %v", err)
	}
	mustExist(t, "the kept version", kept)
}

// Delete kept versions keeps a safety folder that is a link, says so as
// completed with warnings, and keeps the record (and its own safety folder)
// so it can be asked again; asked again once the link is gone, it deletes
// the rest.
func TestDeleteKeptLinkedSafetyRoot(t *testing.T) {
	deployTestDir(t)
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	stubRunFolderStore(t, base)
	docs := filepath.Join(base, "Docs")
	pics := filepath.Join(base, "Pics")
	elsewhere := filepath.Join(base, "elsewhere")
	set := ScheduledJob{ID: "m", Name: "PC", BackupType: "machine", ImageFolders: []string{docs, pics}}
	writeTestJobs(t, set)
	stamp := "20261229-101500"
	own := filepath.Join(rollbackSafetyRoot(docs), "PC", stamp)
	second := filepath.Join(rollbackSafetyRoot(pics), "PC", stamp)
	kept := filepath.Join(own, "Docs", "b.txt")
	writeTestFiles(t, filepath.Join(docs, "b.txt"), filepath.Join(pics, "p.txt"), kept, filepath.Join(elsewhere, "x.txt"))
	if err := os.MkdirAll(filepath.Dir(second), 0o755); err != nil {
		t.Fatal(err)
	}
	linkTestFolder(t, second, elsewhere)
	manifest := filepath.Join(own, "rollback.json")
	m := &rollbackManifest{
		JobID: "m", SetName: "PC", Created: time.Date(2026, 12, 29, 10, 15, 0, 0, time.UTC), Status: "done",
		Moved:       []rollbackMove{{From: filepath.Join(docs, "b.txt"), To: kept, Kind: "replaced"}},
		SafetyRoots: []string{own, second},
	}
	if err := writeRollbackManifest(manifest, m); err != nil {
		t.Fatal(err)
	}
	a := &App{config: &Config{}}
	err := a.deleteRollbackCopiesFor(appActor, manifest)
	var warn *keptCopiesWarning
	if !errors.As(err, &warn) || !strings.Contains(err.Error(), "completed with warnings") || !strings.Contains(err.Error(), second) {
		t.Fatalf("delete with a safety folder a link: %v", err)
	}
	mustExist(t, "kept for the next try", manifest, kept, filepath.Join(elsewhere, "x.txt"))
	if err := os.Remove(second); err != nil {
		t.Fatal(err)
	}
	if err := a.deleteRollbackCopiesFor(appActor, manifest); err != nil {
		t.Fatalf("asked again: %v", err)
	}
	if _, err := os.Lstat(own); !os.IsNotExist(err) {
		t.Errorf("the record's safety folder is still there: %v", err)
	}
	mustExist(t, "behind the link", filepath.Join(elsewhere, "x.txt"))
}
