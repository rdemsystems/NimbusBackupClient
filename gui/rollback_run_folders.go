package main

// The folders of each roll back done with folders chosen for it (Only these
// folders, run_folders.go), kept by the service in its own settings folder,
// which only administrators and the service may change. Undo and Delete
// kept versions accept the folders a roll back's record names only when
// they are the set's, or these, kept here for that very record (its set, its
// rollback.json and the stamp of its folder, and when it was made):
// whoever made the record can change it (checkRollbackRecord), but not this.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// runFolderRecord is one roll back done with folders chosen for it.
type runFolderRecord struct {
	JobID    string    `json:"jobId"`
	Manifest string    `json:"manifest"` // its rollback.json, cleaned
	Stamp    string    `json:"stamp"`    // the name of the folder rollback.json is in
	Created  time.Time `json:"created"`  // the record's Created
	Folders  []string  `json:"folders"`  // the folders chosen, cleaned
}

// runFolderRecordOf is the store's entry for the roll back of job (a copy
// with the folders chosen for it) whose record is m at manifestPath.
func runFolderRecordOf(job ScheduledJob, manifestPath string, m *rollbackManifest) runFolderRecord {
	clean := filepath.Clean(manifestPath)
	return runFolderRecord{
		JobID:    job.ID,
		Manifest: clean,
		Stamp:    filepath.Base(filepath.Dir(clean)),
		Created:  m.Created,
		Folders:  append([]string(nil), job.ImageFolders...),
	}
}

// runFoldersOfRecord is the folders stored for the record m of set jobID at
// manifestPath: those of the entry with the same set, rollback.json, stamp
// and time (nil when none matches: a record changed since, or another roll
// back's, gets nothing).
func runFoldersOfRecord(stored []runFolderRecord, jobID, manifestPath string, m *rollbackManifest) []string {
	stamp := filepath.Base(filepath.Dir(filepath.Clean(manifestPath)))
	for _, r := range stored {
		if r.JobID == jobID && samePath(r.Manifest, manifestPath) && r.Stamp == stamp && r.Created.Equal(m.Created) {
			return r.Folders
		}
	}
	return nil
}

// runFolderStoreMu keeps the store's reads and writes in this process apart.
var runFolderStoreMu sync.Mutex

// runFolderStorePath is the store's file in the settings folder.
func runFolderStorePath() (string, error) {
	dir, err := getConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "rollback_run_folders.json"), nil
}

// readRunFolderStore reads every entry (none when there is no file yet).
func readRunFolderStore() ([]runFolderRecord, error) {
	path, err := runFolderStorePath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path) // #nosec G304 -- the store's own file in the settings folder
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var recs []runFolderRecord
	if err := json.Unmarshal(stripUTF8BOM(data), &recs); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return recs, nil
}

func writeRunFolderStore(recs []runFolderRecord) error {
	path, err := runFolderStorePath()
	if err != nil {
		return err
	}
	if recs == nil {
		recs = []runFolderRecord{}
	}
	data, err := json.MarshalIndent(recs, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(path, data, 0o600)
}

// addRunFolderRecord stores r, in place of an entry for the same record.
func addRunFolderRecord(r runFolderRecord) error {
	if r.JobID == "" || r.Manifest == "" || len(r.Folders) == 0 {
		return fmt.Errorf("a roll back's folders need its set, its record and at least one folder")
	}
	if err := checkManifestPath(r.Manifest); err != nil {
		return err
	}
	runFolderStoreMu.Lock()
	defer runFolderStoreMu.Unlock()
	recs, err := readRunFolderStore()
	if err != nil {
		return err
	}
	kept := recs[:0]
	for _, o := range recs {
		if !(o.JobID == r.JobID && samePath(o.Manifest, r.Manifest)) {
			kept = append(kept, o)
		}
	}
	return writeRunFolderStore(append(kept, r))
}

// runFolderRecordsOf is the entries of set jobID.
func runFolderRecordsOf(jobID string) ([]runFolderRecord, error) {
	runFolderStoreMu.Lock()
	defer runFolderStoreMu.Unlock()
	recs, err := readRunFolderStore()
	if err != nil {
		return nil, err
	}
	var out []runFolderRecord
	for _, r := range recs {
		if r.JobID == jobID {
			out = append(out, r)
		}
	}
	return out, nil
}

// forgetRunFolderRecord removes the entry of set jobID's record manifest.
func forgetRunFolderRecord(jobID, manifest string) error {
	runFolderStoreMu.Lock()
	defer runFolderStoreMu.Unlock()
	recs, err := readRunFolderStore()
	if err != nil {
		return err
	}
	kept := recs[:0]
	for _, o := range recs {
		if !(o.JobID == jobID && samePath(o.Manifest, manifest)) {
			kept = append(kept, o)
		}
	}
	if len(kept) == len(recs) {
		return nil
	}
	return writeRunFolderStore(kept)
}

// recordRunFolders stores r: in the service's store, through the service
// when this app works on its settings.
func (a *App) recordRunFolders(r runFolderRecord) error {
	if a.delegated() {
		return a.apiClient.Call("RecordRollbackRunFolders", nil, r)
	}
	return addRunFolderRecord(r)
}

// runFolderRecords is the stored entries of set jobID (none when the store
// cannot be read: then only the set's own folders count, as before).
func (a *App) runFolderRecords(jobID string) []runFolderRecord {
	var recs []runFolderRecord
	var err error
	if a.delegated() {
		err = a.apiClient.Call("RollbackRunFolderRecords", &recs, jobID)
	} else {
		recs, err = runFolderRecordsOf(jobID)
	}
	if err != nil {
		writeDebugLog(fmt.Sprintf("Roll back run folders of %s not read: %v", jobID, err))
		return nil
	}
	return recs
}

// forgetRunFolders removes the stored entry of set jobID's record manifest.
func (a *App) forgetRunFolders(jobID, manifest string) {
	var err error
	if a.delegated() {
		err = a.apiClient.Call("ForgetRollbackRunFolders", nil, jobID, manifest)
	} else {
		err = forgetRunFolderRecord(jobID, manifest)
	}
	if err != nil {
		writeDebugLog(fmt.Sprintf("Roll back run folders of %s: the entry of %s not removed: %v", jobID, manifest, err))
	}
}
