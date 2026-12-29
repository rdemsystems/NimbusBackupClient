package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// A roll back of folders chosen for it is undone, listed and its kept
// versions deleted by the folders the service stored for that very record,
// never by the folders the record names.
func TestRollbackRunFolderStore(t *testing.T) {
	deployTestDir(t)
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	old := rollbackSafetyRoot
	rollbackSafetyRoot = func(string) string { return filepath.Join(base, ".pbs-rollback") }
	t.Cleanup(func() { rollbackSafetyRoot = old })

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

	safety := filepath.Join(base, ".pbs-rollback", "PC", "20261229-101500")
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
	if err := a.recordRunFolders(runFolderRecordOf(job, manifest, record(run))); err != nil {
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
	otherManifest := filepath.Join(base, ".pbs-rollback", "PC", "20261230-080000", "rollback.json")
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

	// Written to disk: listed, with the stored folder's safety folder.
	if err := os.MkdirAll(safety, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeRollbackManifest(manifest, record(run)); err != nil {
		t.Fatal(err)
	}
	list, err := a.listRollbacksFor(appActor, "m")
	if err != nil || len(list) != 1 || !samePath(list[0].Path, manifest) {
		t.Fatalf("listed %+v, %v", list, err)
	}
	if _, j, err := a.openRollbackRecord(manifest, "changed"); err != nil || !j.runFolders {
		t.Fatalf("opened as %+v, %v", j, err)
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

// The store only takes an entry that names its set, a roll back record and
// a folder, and forgets only the entry asked.
func TestRunFolderStoreEntries(t *testing.T) {
	deployTestDir(t)
	base := realTempDir(t)
	mp := func(stamp string) string {
		return filepath.Join(base, ".pbs-rollback", "PC", stamp, "rollback.json")
	}
	for name, bad := range map[string]runFolderRecord{
		"no set":     {Manifest: mp("a"), Folders: []string{base}},
		"no record":  {JobID: "m", Folders: []string{base}},
		"no folder":  {JobID: "m", Manifest: mp("a")},
		"not record": {JobID: "m", Manifest: filepath.Join(base, "notes.json"), Folders: []string{base}},
	} {
		if err := addRunFolderRecord(bad); err == nil {
			t.Errorf("%s: stored", name)
		}
	}
	for _, s := range []string{"a", "b"} {
		if err := addRunFolderRecord(runFolderRecord{JobID: "m", Manifest: mp(s), Stamp: s, Folders: []string{base}}); err != nil {
			t.Fatal(err)
		}
	}
	// The same record again replaces its entry.
	if err := addRunFolderRecord(runFolderRecord{JobID: "m", Manifest: mp("a"), Stamp: "a", Folders: []string{base, filepath.Join(base, "x")}}); err != nil {
		t.Fatal(err)
	}
	if err := addRunFolderRecord(runFolderRecord{JobID: "n", Manifest: mp("a"), Stamp: "a", Folders: []string{base}}); err != nil {
		t.Fatal(err)
	}
	recs, err := runFolderRecordsOf("m")
	if err != nil || len(recs) != 2 {
		t.Fatalf("records %+v, %v", recs, err)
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
	// own access list, which the file inherits).
	path, _ := runFolderStorePath()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0 {
		t.Errorf("store file mode %v", fi.Mode())
	}
}
