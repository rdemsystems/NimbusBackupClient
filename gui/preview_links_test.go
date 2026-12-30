package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// previewLinksSet makes the machine set of the live test: its folder
// Projects with Keep/c.txt and the folder Beta renamed to Beta-old, and a
// link (a junction on Windows) Beta to the folder Third put in its place.
// It gives the set, its folder as the set has it, and the comparison of the
// set's backup (Beta/a.txt, Beta/b.txt, Keep/c.txt of another size and
// Keep/n.txt) with the folder as it is walked now.
func previewLinksSet(t *testing.T) (job ScheduledJob, dir string, c CompareResult) {
	t.Helper()
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	docs := filepath.Join(base, "Projects")
	third := filepath.Join(base, "Third")
	writeTestFiles(t,
		filepath.Join(docs, "Beta-old", "a.txt"),
		filepath.Join(docs, "Beta-old", "b.txt"),
		filepath.Join(docs, "Keep", "c.txt"),
		filepath.Join(third, "z.txt"))
	linkTestFolder(t, filepath.Join(docs, "Beta"), third)
	job = ScheduledJob{ID: "m", Name: "PC", BackupType: "machine", ImageFolders: []string{docs}}
	folders := setFoldersOf(job)
	if len(folders) != 1 {
		t.Fatalf("folders %+v", folders)
	}
	live, err := (&App{}).liveFolders(job, snapshotIndex{}, SetSnapshot{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	snap := []IndexEntry{
		{Path: "Beta", IsDir: true},
		{Path: "Beta/a.txt", Size: 5},
		{Path: "Beta/b.txt", Size: 5},
		{Path: "Keep", IsDir: true},
		{Path: "Keep/c.txt", Size: 99},
		{Path: "Keep/n.txt", Size: 7},
	}
	sortIndex(snap)
	return job, folders[0].Dir, compareIndexes(snap, live[folders[0].Base])
}

// mustPreviewLinks is newPreviewLinks, failing the test on an error.
func mustPreviewLinks(t *testing.T, job ScheduledJob) *previewLinks {
	t.Helper()
	l, err := newPreviewLinks(job)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// The preview of a roll back counts the files the run leaves as they are
// for a symbolic link or junction apart, as the run does (its own guard):
// the files below a folder that is now a link are not counted as restored,
// and the link is named. A link put on the way to a changed file and a
// missing one after the walk is met too. A folder set's preview has none.
func TestRollbackPreviewLinks(t *testing.T) {
	job, dir, c := previewLinksSet(t)
	beta := filepath.Join(dir, "Beta")
	if len(c.Missing) != 3 || len(c.Changed) != 1 || len(c.New) != 2 {
		t.Fatalf("compared %+v", c)
	}

	pv := &RollbackPreview{}
	pv.add(dir, c, mustPreviewLinks(t, job))
	if pv.MissingCount != 1 || pv.MissingBytes != 7 || len(pv.Missing) != 1 || pv.Missing[0].Path != "Keep/n.txt" {
		t.Errorf("missing %d (%d bytes) %+v, want Keep/n.txt only", pv.MissingCount, pv.MissingBytes, pv.Missing)
	}
	if pv.LinkMissingCount != 2 || pv.LinkMissingBytes != 10 || pv.LinkChangedCount != 0 || pv.LinkNewCount != 0 {
		t.Errorf("left for a link: missing %d (%d bytes), changed %d, new %d; want 2 missing", pv.LinkMissingCount, pv.LinkMissingBytes, pv.LinkChangedCount, pv.LinkNewCount)
	}
	if pv.ChangedCount != 1 || pv.NewCount != 2 {
		t.Errorf("changed %d, new %d", pv.ChangedCount, pv.NewCount)
	}
	if len(pv.Links) != 1 || !samePath(pv.Links[0], beta) {
		t.Errorf("links %q, want %s", pv.Links, beta)
	}
	if len(pv.Linked) != 2 {
		t.Fatalf("linked %+v", pv.Linked)
	}
	for _, it := range pv.Linked {
		if it.Kind != "missing" || !samePath(it.Link, beta) || !strings.HasPrefix(it.Path, "Beta/") {
			t.Errorf("linked %+v", it)
		}
	}
	for _, p := range []struct {
		policy string
		n      int
	}{{rollbackMissing, 2}, {rollbackReplace, 2}, {rollbackExact, 2}} {
		if n, b := pv.linkedFor(p.policy); n != p.n || b != 10 {
			t.Errorf("%s: %d files (%d bytes) left for a link, want %d", p.policy, n, b, p.n)
		}
	}

	// Keep swapped for a link after the walk: its changed file is not
	// replaced, its missing one not restored.
	swapTestFolder(t, filepath.Join(dir, "Keep"), filepath.Join(filepath.Dir(dir), "Third"))
	pv = &RollbackPreview{}
	pv.add(dir, c, mustPreviewLinks(t, job))
	if pv.MissingCount != 0 || pv.ChangedCount != 0 || pv.NewCount != 2 {
		t.Errorf("after the swap: missing %d, changed %d, new %d", pv.MissingCount, pv.ChangedCount, pv.NewCount)
	}
	if pv.LinkMissingCount != 3 || pv.LinkChangedCount != 1 || pv.LinkChangedBytes != 99 {
		t.Errorf("after the swap: left for a link, missing %d, changed %d (%d bytes)", pv.LinkMissingCount, pv.LinkChangedCount, pv.LinkChangedBytes)
	}
	if len(pv.Links) != 2 {
		t.Errorf("after the swap: links %q", pv.Links)
	}
	if n, _ := pv.linkedFor(rollbackMissing); n != 3 {
		t.Errorf("missing only: %d left for a link, want 3", n)
	}
	if n, _ := pv.linkedFor(rollbackReplace); n != 4 {
		t.Errorf("replace: %d left for a link, want 4", n)
	}

	// A folder set: none looked at here.
	folderSet := ScheduledJob{ID: "d", Name: "Docs", BackupType: "directory", BackupDirs: []string{dir}}
	pv = &RollbackPreview{}
	pv.add(dir, c, mustPreviewLinks(t, folderSet))
	if pv.MissingCount != 3 || pv.LinkMissingCount != 0 || len(pv.Links) != 0 {
		t.Errorf("folder set: missing %d, left for a link %d, links %q", pv.MissingCount, pv.LinkMissingCount, pv.Links)
	}
}

// The undelete scan marks each file that an undelete to where it was leaves
// out for a link, with the link, and counts them.
func TestUndeleteScanLinks(t *testing.T) {
	job, dir, _ := previewLinksSet(t)
	res := &UndeleteScan{Files: []UndeleteFile{
		{Folder: dir, Path: "Beta/a.txt", Size: 5},
		{Folder: dir, Path: "Beta/b.txt", Size: 5},
		{Folder: dir, Path: "Keep/n.txt", Size: 7},
	}}
	res.markLinks(mustPreviewLinks(t, job))
	beta := filepath.Join(dir, "Beta")
	if res.LinkCount != 2 || res.LinkBytes != 10 || len(res.Links) != 1 || !samePath(res.Links[0], beta) {
		t.Errorf("links: %d (%d bytes) %q", res.LinkCount, res.LinkBytes, res.Links)
	}
	if !samePath(res.Files[0].Link, beta) || !samePath(res.Files[1].Link, beta) || res.Files[2].Link != "" {
		t.Errorf("files %+v", res.Files)
	}
}

// The command line's line names the count, the size and the links.
func TestLinkedLine(t *testing.T) {
	if s := linkedLine(0, 0, nil); s != "" {
		t.Errorf("none: %q", s)
	}
	s := linkedLine(10, 10, []string{`G:\Projects\Beta`})
	if !strings.HasPrefix(s, "not restored, a symbolic link or junction is on the way or in the place: 10 files (") || !strings.HasSuffix(s, `; link: G:\Projects\Beta)`) {
		t.Errorf("one link: %q", s)
	}
	s = linkedLine(1, 1, []string{"a", "b", "c", "d", "e", "f", "g"})
	if !strings.Contains(s, ": 1 file (") || !strings.HasSuffix(s, "links: a, b, c, d, e and 2 more)") {
		t.Errorf("seven links: %q", s)
	}
}
