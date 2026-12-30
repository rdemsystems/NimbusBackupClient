package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// stubRunFolderStore leaves the store's folder as made (the test cannot give
// it to SYSTEM and the administrators alone) and gives each folder its own
// safety root, under base, as a folder on its own volume or in its own
// profile would have.
func stubRunFolderStore(t *testing.T, base string) {
	t.Helper()
	oldHarden, oldRoot := hardenRunFolderStore, rollbackSafetyRoot
	hardenRunFolderStore = func(string) error { return nil }
	rollbackSafetyRoot = func(d string) string {
		return filepath.Join(base, "safety-"+filepath.Base(d), ".pbs-rollback")
	}
	t.Cleanup(func() { hardenRunFolderStore, rollbackSafetyRoot = oldHarden, oldRoot })
}

// A roll back of folders chosen for it is undone, listed and its kept
// versions deleted by the folders the service stored for that very record,
// never by the folders the record names; it is found under the safety root
// of the run's folder, not the set's.
func TestRollbackRunFolderStore(t *testing.T) {
	deployTestDir(t)
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	stubRunFolderStore(t, base)

	own := filepath.Join(base, "Own")
	run := filepath.Join(base, "Chosen")
	other := filepath.Join(base, "Other")
	for _, d := range []string{own, run, other} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	set := ScheduledJob{ID: "m", Name: "PC", BackupType: "machine", ImageFolders: []string{own}}
	writeTestJobs(t, set)
	a := &App{config: &Config{}}

	// The run folder's own safety root, not the set folder's.
	safety := filepath.Join(rollbackSafetyRoot(run), "PC", "20261229-101500")
	if samePath(rollbackSafetyRoot(run), rollbackSafetyRoot(own)) {
		t.Fatal("the test needs a safety root per folder")
	}
	manifest := filepath.Join(safety, "rollback.json")
	created := time.Date(2026, 12, 29, 10, 15, 0, 123456789, time.UTC)
	record := func(folder string) *rollbackManifest {
		return &rollbackManifest{
			JobID: "m", SetName: "PC", Created: created, Status: "done",
			Moved:       []rollbackMove{{From: filepath.Join(folder, "a.txt"), To: filepath.Join(safety, "Chosen", "a.txt"), Kind: "replaced"}},
			Restored:    []string{filepath.Join(folder, "a.txt")},
			SafetyRoots: []string{safety},
		}
	}
	// Not the set's folder, and nothing stored: refused.
	if err := checkRollbackRecordWith(set, manifest, record(run), nil); err == nil {
		t.Fatal("a record of a folder that is not the set's was accepted with nothing stored")
	}

	job, infos, err := a.setJobForRun(appActor, "m", []string{run})
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 1 {
		t.Fatalf("folders %+v", infos)
	}
	// The store takes the folders only once the record is there.
	if err := a.recordRunFolders(runFolderRecordOf(job, manifest, record(run)), ""); err == nil {
		t.Fatal("stored before the roll back's record was written")
	}
	if err := os.MkdirAll(safety, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeRollbackManifest(manifest, record(run)); err != nil {
		t.Fatal(err)
	}
	if err := a.recordRunFolders(runFolderRecordOf(job, manifest, record(run)), ""); err != nil {
		t.Fatal(err)
	}
	stored := a.runFolderRecords("m")
	if len(stored) != 1 || stored[0].Stamp != "20261229-101500" || len(stored[0].Folders) != 1 || stored[0].Folders[0] != run {
		t.Fatalf("stored %+v", stored)
	}
	// The entry in the store: the record passes.
	if err := checkRollbackRecordWith(set, manifest, record(run), stored); err != nil {
		t.Fatalf("a stored roll back was refused: %v", err)
	}
	// A record edited to name another folder: refused.
	if err := checkRollbackRecordWith(set, manifest, record(other), stored); err == nil {
		t.Error("a record edited to another folder was accepted")
	}
	edited := record(run)
	edited.Restored = append(edited.Restored, filepath.Join(other, "b.txt"))
	if err := checkRollbackRecordWith(set, manifest, edited, stored); err == nil {
		t.Error("a record with another folder added was accepted")
	}
	// An entry for another record does not help: another stamp, another
	// time, another set.
	otherManifest := filepath.Join(rollbackSafetyRoot(run), "PC", "20261230-080000", "rollback.json")
	if err := checkRollbackRecordWith(set, otherManifest, record(run), stored); err == nil {
		t.Error("another record was accepted by this record's entry")
	}
	later := record(run)
	later.Created = created.Add(time.Second)
	if err := checkRollbackRecordWith(set, manifest, later, stored); err == nil {
		t.Error("a record made at another time was accepted")
	}
	if got := runFoldersOfRecord(stored, "other-set", manifest, record(run)); got != nil {
		t.Errorf("another set's record got %q", got)
	}

	// Listed from the run folder's own safety root, which the set's folders
	// alone would never look in.
	list, err := a.listRollbacksFor(appActor, "m")
	if err != nil || len(list) != 1 || !samePath(list[0].Path, manifest) {
		t.Fatalf("listed %+v, %v", list, err)
	}
	_, j, err := a.openRollbackRecord(manifest, "changed")
	if err != nil || !j.runFolders {
		t.Fatalf("opened as %+v, %v", j, err)
	}
	// The set's own folders stay with the run's.
	if len(j.ImageFolders) != 2 || j.ImageFolders[0] != own || j.ImageFolders[1] != run {
		t.Errorf("opened with folders %q", j.ImageFolders)
	}
	if len(j.runDirs) != 1 || j.runDirs[0] != run {
		t.Errorf("opened with run folders %q", j.runDirs)
	}
	// A web page user who is not an administrator: never the roll backs of
	// folders chosen for a run.
	if list, _ := a.listRollbacksFor(actor{Web: true, Account: "alice"}, "m"); len(list) != 0 {
		t.Errorf("listed to a web page user who is not an administrator: %+v", list)
	}
	// The run's folder swapped for a link since: not opened (Undo, Delete
	// kept versions).
	moved := run + "-moved"
	if err := os.Rename(run, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, run); err != nil {
		t.Logf("no symbolic links here (%v): swap check skipped", err)
	} else {
		if _, _, err := a.openRollbackRecord(manifest, "changed"); err == nil || !strings.Contains(err.Error(), "symbolic link") {
			t.Errorf("opened through a link put in the run folder's place: %v", err)
		}
		if err := os.Remove(run); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(moved, run); err != nil {
		t.Fatal(err)
	}
	// Edited on disk to another folder: not listed, not opened.
	if err := writeRollbackManifest(manifest, record(other)); err != nil {
		t.Fatal(err)
	}
	if list, _ := a.listRollbacksFor(appActor, "m"); len(list) != 0 {
		t.Errorf("an edited record was listed: %+v", list)
	}
	if _, _, err := a.openRollbackRecord(manifest, "changed"); err == nil {
		t.Error("an edited record was opened")
	}
	if err := writeRollbackManifest(manifest, record(run)); err != nil {
		t.Fatal(err)
	}

	// Deleting the kept versions removes the entry.
	if err := a.deleteRollbackCopiesFor(appActor, manifest); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(safety); !os.IsNotExist(err) {
		t.Errorf("safety folder still there: %v", err)
	}
	if left := a.runFolderRecords("m"); len(left) != 0 {
		t.Errorf("entry left after deleting the kept versions: %+v", left)
	}
	// The run's folders were never saved into the set.
	jobs, _ := a.GetScheduledJobs()
	if len(jobs) != 1 || len(jobs[0].ImageFolders) != 1 || jobs[0].ImageFolders[0] != own {
		t.Errorf("set now %+v", jobs)
	}
}

// The link checks of a run's folders: none above the folder, none between
// the folder and a file Undo or Delete kept versions changes, and a folder
// this computer cannot look at is refused, not taken as missing.
func TestRunFolderLinkChecks(t *testing.T) {
	base := realTempDir(t)
	run := filepath.Join(base, "Chosen")
	deep := filepath.Join(run, "a", "b")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := runFolderLinkProblem(run); err != nil {
		t.Errorf("a plain folder: %v", err)
	}
	if err := runFolderLinkProblem(filepath.Join(run, "gone", "too")); err != nil {
		t.Errorf("a folder that is not there: %v", err)
	}
	if why := linkOnTheWay(run, filepath.Join(deep, "f.txt")); why != "" {
		t.Errorf("plain folders on the way: %s", why)
	}
	if why := linkOnTheWay(run, filepath.Join(base, "Other", "f.txt")); why != "" {
		t.Errorf("a file outside the run folder: %s", why)
	}
	if why := linkOnTheWay(run, filepath.Join(run, "gone", "f.txt")); why != "" {
		t.Errorf("a folder on the way that is not there: %s", why)
	}

	link := filepath.Join(run, "link")
	if err := os.Symlink(filepath.Join(base, "elsewhere"), link); err != nil {
		t.Logf("no symbolic links here (%v): link checks skipped", err)
	} else {
		if why := linkOnTheWay(run, filepath.Join(link, "x", "f.txt")); !strings.Contains(why, "symbolic link") {
			t.Errorf("a link on the way: %q", why)
		}
		if why := linkOnTheWay(run, link); why != "" {
			t.Errorf("the link itself (removed, never followed): %q", why)
		}
		if err := runFolderLinkProblem(filepath.Join(link, "x")); err == nil || !strings.Contains(err.Error(), "reached through") {
			t.Errorf("a folder reached through a link: %v", err)
		}
	}

	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Log("no folder this test cannot look at here: that check skipped")
		return
	}
	shut := filepath.Join(run, "shut")
	if err := os.MkdirAll(filepath.Join(shut, "in"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shut, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(shut, 0o755) })
	if err := runFolderLinkProblem(filepath.Join(shut, "in")); err == nil || !strings.Contains(err.Error(), "cannot be checked") {
		t.Errorf("a folder that cannot be looked at: %v", err)
	}
	if why := linkOnTheWay(run, filepath.Join(shut, "in", "f.txt")); !strings.Contains(why, "cannot be checked") {
		t.Errorf("a folder on the way that cannot be looked at: %q", why)
	}
}

// A set saved with no folders of its own (its default ones): a roll back of
// folders chosen for it keeps the defaults when it is opened again.
func TestOpenRollbackRecordKeepsDefaultFolders(t *testing.T) {
	deployTestDir(t)
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	stubRunFolderStore(t, base)
	run := filepath.Join(base, "Chosen")
	if err := os.Mkdir(run, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestJobs(t, ScheduledJob{ID: "m", Name: "PC", BackupType: "machine"})
	a := &App{config: &Config{}}
	job, _, err := a.setJobForRun(appActor, "m", []string{run})
	if err != nil {
		t.Fatal(err)
	}
	safety := filepath.Join(rollbackSafetyRoot(run), "PC", "20261229-101500")
	manifest := filepath.Join(safety, "rollback.json")
	m := &rollbackManifest{JobID: "m", SetName: "PC", Created: time.Now(), Status: "done", SafetyRoots: []string{safety},
		Restored: []string{filepath.Join(run, "a.txt")}}
	if err := os.MkdirAll(safety, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeRollbackManifest(manifest, m); err != nil {
		t.Fatal(err)
	}
	if err := a.recordRunFolders(runFolderRecordOf(job, manifest, m), ""); err != nil {
		t.Fatal(err)
	}
	_, j, err := a.openRollbackRecord(manifest, "changed")
	if err != nil {
		t.Fatal(err)
	}
	want := append(defaultImageFolders(), run)
	if strings.Join(j.ImageFolders, "|") != strings.Join(want, "|") {
		t.Errorf("opened with folders %q, want %q", j.ImageFolders, want)
	}
}

// The service checks what it is given to keep, whoever gives it: the set,
// the folders as checked, the record in the safety folder of one of them,
// and the record itself.
func TestStoreRunFolderRecordChecks(t *testing.T) {
	deployTestDir(t)
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	stubRunFolderStore(t, base)
	run := filepath.Join(base, "Chosen")
	elsewhere := filepath.Join(base, "Elsewhere")
	for _, d := range []string{run, elsewhere} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeTestJobs(t,
		ScheduledJob{ID: "m", Name: "PC", BackupType: "machine"},
		ScheduledJob{ID: "d", Name: "Docs", BackupType: "directory", BackupDirs: []string{run}})
	a := &App{config: &Config{}}
	created := time.Date(2026, 12, 29, 10, 15, 0, 0, time.UTC)
	write := func(root string) string {
		t.Helper()
		dir := filepath.Join(root, "PC", "20261229-101500")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "rollback.json")
		if err := writeRollbackManifest(p, &rollbackManifest{JobID: "m", SetName: "PC", Created: created, Status: "done", SafetyRoots: []string{dir}}); err != nil {
			t.Fatal(err)
		}
		return p
	}
	manifest := write(rollbackSafetyRoot(run))
	notTheirs := write(rollbackSafetyRoot(elsewhere))
	good := runFolderRecord{JobID: "m", Manifest: manifest, Stamp: "20261229-101500", Created: created, Folders: []string{run}}
	with := func(f func(*runFolderRecord)) runFolderRecord {
		r := good
		r.Folders = append([]string(nil), good.Folders...)
		f(&r)
		return r
	}
	for name, bad := range map[string]runFolderRecord{
		"no such set":     with(func(r *runFolderRecord) { r.JobID = "gone" }),
		"folder set":      with(func(r *runFolderRecord) { r.JobID = "d" }),
		"relative folder": with(func(r *runFolderRecord) { r.Folders = []string{"Chosen"} }),
		"not as checked":  with(func(r *runFolderRecord) { r.Folders = []string{run + string(filepath.Separator) + "."} }),
		"nested folders":  with(func(r *runFolderRecord) { r.Folders = []string{run, filepath.Join(run, "Sub")} }),
		"another stamp":   with(func(r *runFolderRecord) { r.Stamp = "20261230-080000" }),
		"other safety":    with(func(r *runFolderRecord) { r.Manifest = notTheirs }),
		"not written": with(func(r *runFolderRecord) {
			r.Manifest = filepath.Join(filepath.Dir(filepath.Dir(manifest)), "20261231-000000", "rollback.json")
			r.Stamp = "20261231-000000"
		}),
		"another time": with(func(r *runFolderRecord) { r.Created = created.Add(time.Second) }),
		"not a record": with(func(r *runFolderRecord) { r.Manifest = filepath.Join(run, "notes.json") }),
	} {
		if err := a.storeRunFolderRecord(bad); err == nil {
			t.Errorf("%s: stored", name)
		}
	}
	if recs, _ := runFolderRecordsOf("m"); len(recs) != 0 {
		t.Fatalf("refused entries kept: %+v", recs)
	}
	if err := a.storeRunFolderRecord(good); err != nil {
		t.Fatal(err)
	}
	// The service's API takes it the same way, with a ticket for the folders.
	raw, err := json.Marshal(with(func(r *runFolderRecord) { r.Manifest = notTheirs }))
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := runFolderTickets.issue("m", []string{run})
	if err != nil {
		t.Fatal(err)
	}
	tk, _ := json.Marshal(ticket)
	if _, err := apiCalls["RecordRollbackRunFolders"](a, []json.RawMessage{raw, tk}); err == nil {
		t.Error("the API stored an entry for another folder's record")
	}
}

// The store keeps each entry in a file of its own, made once: the same entry
// again is taken, another for the same record refused; it forgets only the
// entry asked, and is its owner's only.
func TestRunFolderStoreEntries(t *testing.T) {
	deployTestDir(t)
	base := realTempDir(t)
	stubRunFolderStore(t, base)
	mp := func(stamp string) string {
		return filepath.Join(base, ".pbs-rollback", "PC", stamp, "rollback.json")
	}
	created := time.Date(2026, 12, 29, 10, 15, 0, 0, time.UTC)
	for name, bad := range map[string]runFolderRecord{
		"no set":     {Manifest: mp("a"), Folders: []string{base}},
		"no record":  {JobID: "m", Folders: []string{base}},
		"no folder":  {JobID: "m", Manifest: mp("a")},
		"not record": {JobID: "m", Manifest: filepath.Join(base, "notes.json"), Folders: []string{base}},
	} {
		if err := addRunFolderEntry(bad); err == nil {
			t.Errorf("%s: stored", name)
		}
	}
	for _, s := range []string{"a", "b"} {
		if err := addRunFolderEntry(runFolderRecord{JobID: "m", Manifest: mp(s), Stamp: s, Created: created, Folders: []string{base}}); err != nil {
			t.Fatal(err)
		}
	}
	// The same entry again (a retry): taken. Another for the same record:
	// refused, the first kept.
	if err := addRunFolderEntry(runFolderRecord{JobID: "m", Manifest: mp("a"), Stamp: "a", Created: created, Folders: []string{base}}); err != nil {
		t.Errorf("the same entry again: %v", err)
	}
	if err := addRunFolderEntry(runFolderRecord{JobID: "m", Manifest: mp("a"), Stamp: "a", Created: created.Add(time.Second), Folders: []string{base, filepath.Join(base, "x")}}); err == nil {
		t.Error("another entry for the same record was taken")
	}
	// The same record and time with other folders is another entry too.
	if err := addRunFolderEntry(runFolderRecord{JobID: "m", Manifest: mp("a"), Stamp: "a", Created: created, Folders: []string{filepath.Join(base, "x")}}); err == nil {
		t.Error("an entry with other folders was taken as a retry")
	}
	if err := addRunFolderEntry(runFolderRecord{JobID: "n", Manifest: mp("a"), Stamp: "a", Created: created, Folders: []string{base}}); err != nil {
		t.Fatal(err)
	}
	recs, err := runFolderRecordsOf("m")
	if err != nil || len(recs) != 2 {
		t.Fatalf("records %+v, %v", recs, err)
	}
	for _, r := range recs {
		if len(r.Folders) != 1 {
			t.Errorf("entry %s changed: %+v", r.Stamp, r)
		}
	}
	// A file copied under another name is not an entry.
	dir, _ := runFolderStorePath()
	data, err := os.ReadFile(filepath.Join(dir, runFolderEntryName("m", mp("a"), "a")))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "copied.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if recs, _ := runFolderRecordsOf("m"); len(recs) != 2 {
		t.Errorf("a copied file counted: %+v", recs)
	}
	if err := forgetRunFolderRecord("m", mp("a")); err != nil {
		t.Fatal(err)
	}
	if recs, _ := runFolderRecordsOf("m"); len(recs) != 1 || recs[0].Stamp != "b" {
		t.Errorf("after forgetting a: %+v", recs)
	}
	if recs, _ := runFolderRecordsOf("n"); len(recs) != 1 {
		t.Errorf("another set's entry went too: %+v", recs)
	}
	// In the settings folder, for its owner only (Windows has the folder's
	// own access list, which the files inherit).
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() {
		t.Fatalf("store folder %v %v", fi, err)
	}
	efi, err := os.Stat(filepath.Join(dir, runFolderEntryName("m", mp("b"), "b")))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && (fi.Mode().Perm()&0o077 != 0 || efi.Mode().Perm()&0o077 != 0) {
		t.Errorf("store folder mode %v, entry mode %v", fi.Mode(), efi.Mode())
	}
	// A link in the store's place is refused.
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(base, dir); err != nil {
		t.Logf("no symbolic links here (%v): link check skipped", err)
		return
	}
	if err := addRunFolderEntry(runFolderRecord{JobID: "m", Manifest: mp("c"), Stamp: "c", Folders: []string{base}}); err == nil {
		t.Error("stored through a link")
	}
	if _, err := runFolderRecordsOf("m"); err == nil {
		t.Error("read through a link")
	}
}
