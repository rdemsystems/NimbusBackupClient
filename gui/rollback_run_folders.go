package main

// The folders of each roll back done with folders chosen for it (Only these
// folders, run_folders.go), kept by the service in a folder of its own
// settings folder, which only administrators and the service may change.
// Undo and Delete kept versions accept the folders a roll back's record names
// only when they are the set's, or these, kept for that very record (its
// set, its rollback.json and the stamp of its folder, and when it was made):
// whoever made the record can change it (checkRollbackRecord), but not this.
//
// Each roll back has a file of its own, named from its set, its record and
// its stamp, made once and never written again (O_EXCL), so the service and
// the command line, which may both keep one at the same time, never read,
// change and write back the same file.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"pbscommon"
)

// runFolderRecord is one roll back done with folders chosen for it.
type runFolderRecord struct {
	JobID    string    `json:"jobId"`
	Manifest string    `json:"manifest"` // its rollback.json, cleaned
	Stamp    string    `json:"stamp"`    // the name of the folder rollback.json is in
	Created  time.Time `json:"created"`  // the record's Created
	Folders  []string  `json:"folders"`  // the folders chosen, as checked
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

// runFolderStoreName is the store's folder in the settings folder.
const runFolderStoreName = "rollback-run-folders"

// hardenRunFolderStore locks the store's folder down as the service's
// settings folder is (hardenConfigDir) when it is made there; an app on its
// own keeps it in its own folder, made for its owner only. A variable so
// tests, which cannot give a folder to SYSTEM and the administrators alone,
// can leave it.
var hardenRunFolderStore = func(dir string) error {
	if serviceBuild || useServiceStateDir.Load() {
		return hardenConfigDir(dir)
	}
	return nil
}

// runFolderStorePath is the store's folder (not made).
func runFolderStorePath() (string, error) {
	dir, err := getConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, runFolderStoreName), nil
}

// openRunFolderStore is the store's folder, made and locked down the first
// time. A link or a file in its place is refused.
func openRunFolderStore() (string, error) {
	dir, err := runFolderStorePath()
	if err != nil {
		return "", err
	}
	if err := os.Mkdir(dir, 0o700); err == nil {
		if herr := hardenRunFolderStore(dir); herr != nil {
			_ = os.Remove(dir)
			return "", fmt.Errorf("cannot lock down %s: %w", dir, herr)
		}
	} else if !os.IsExist(err) {
		return "", err
	}
	if err := checkRunFolderStore(dir); err != nil {
		return "", err
	}
	return dir, nil
}

// checkRunFolderStore refuses a store folder that is not a plain folder.
func checkRunFolderStore(dir string) error {
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !fi.IsDir() || pbscommon.IsLinkEntry(dir, fi) {
		return fmt.Errorf("%s is not a plain folder: the folders of roll backs are not kept there", dir)
	}
	return nil
}

// runFolderEntryName is the file of the entry for set jobID's record
// manifest in folder stamp: a hash, so no name from a record reaches the
// file system.
func runFolderEntryName(jobID, manifest, stamp string) string {
	m := filepath.Clean(manifest)
	if foldsCase {
		m = strings.ToLower(m)
	}
	sum := sha256.Sum256([]byte(jobID + "\x00" + m + "\x00" + stamp))
	return hex.EncodeToString(sum[:16]) + ".json"
}

// readRunFolderEntry reads one entry's file (a plain file only).
func readRunFolderEntry(path string) (runFolderRecord, error) {
	var r runFolderRecord
	fi, err := os.Lstat(path)
	if err != nil {
		return r, err
	}
	if !fi.Mode().IsRegular() {
		return r, fmt.Errorf("%s is not a plain file", path)
	}
	data, err := os.ReadFile(path) // #nosec G304 -- a file of the store's own folder
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(stripUTF8BOM(data), &r); err != nil {
		return r, fmt.Errorf("%s: %w", path, err)
	}
	return r, nil
}

// addRunFolderEntry keeps r in a file of its own, made once (O_EXCL). The
// same entry again (a retry) is taken as it is; another one for the same
// record is refused. checkRunFolderEntry checks r itself first.
func addRunFolderEntry(r runFolderRecord) error {
	if r.JobID == "" || r.Manifest == "" || len(r.Folders) == 0 {
		return errors.New("a roll back's folders need its set, its record and at least one folder")
	}
	if err := checkManifestPath(r.Manifest); err != nil {
		return err
	}
	dir, err := openRunFolderStore()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, runFolderEntryName(r.JobID, r.Manifest, r.Stamp))
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- a hashed name in the store's own folder
	if err != nil {
		if os.IsExist(err) {
			// The same entry again (a retry), the same folders included.
			if old, rerr := readRunFolderEntry(path); rerr == nil && old.JobID == r.JobID && samePath(old.Manifest, r.Manifest) &&
				old.Stamp == r.Stamp && old.Created.Equal(r.Created) && sameFolderList(old.Folders, r.Folders) {
				return nil
			}
			return fmt.Errorf("the folders of the roll back recorded in %s are kept already", r.Manifest)
		}
		return err
	}
	_, werr := f.Write(data)
	serr := f.Sync()
	cerr := f.Close()
	for _, e := range []error{werr, serr, cerr} {
		if e != nil {
			_ = os.Remove(path)
			return e
		}
	}
	return nil
}

// runFolderRecordsOf is the entries of set jobID (none while the store has
// no folder yet). An entry that cannot be read is left out, and logged.
func runFolderRecordsOf(jobID string) ([]runFolderRecord, error) {
	dir, err := runFolderStorePath()
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		return nil, nil
	}
	if err := checkRunFolderStore(dir); err != nil {
		return nil, err
	}
	items, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []runFolderRecord
	for _, it := range items {
		if !strings.HasSuffix(it.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, it.Name())
		r, err := readRunFolderEntry(path)
		if err != nil {
			writeDebugLog(fmt.Sprintf("Roll back run folders: %v", err))
			continue
		}
		// Only under its own name: a file copied to another name is not one.
		if r.JobID == jobID && it.Name() == runFolderEntryName(r.JobID, r.Manifest, r.Stamp) {
			out = append(out, r)
		}
	}
	return out, nil
}

// forgetRunFolderRecord removes the entry of set jobID's record manifest.
func forgetRunFolderRecord(jobID, manifest string) error {
	dir, err := runFolderStorePath()
	if err != nil {
		return err
	}
	stamp := filepath.Base(filepath.Dir(filepath.Clean(manifest)))
	err = os.Remove(filepath.Join(dir, runFolderEntryName(jobID, manifest, stamp)))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// checkRunFolderEntry makes sure r is what a roll back of folders chosen for
// it keeps, before the store takes it from anyone (the service's API takes
// it from any holder of its token): its set is a machine set; its folders
// pass checkRunFolders for that set, as they are; its record lies in that
// set's safety folder of one of them; and the record is there, of that set,
// made at r.Created.
func (a *App) checkRunFolderEntry(r runFolderRecord) error {
	if r.JobID == "" || r.Manifest == "" || len(r.Folders) == 0 {
		return errors.New("a roll back's folders need its set, its record and at least one folder")
	}
	manifest := filepath.Clean(r.Manifest)
	if err := checkManifestPath(manifest); err != nil {
		return err
	}
	if r.Stamp != filepath.Base(filepath.Dir(manifest)) {
		return fmt.Errorf("the roll back recorded in %s is not of the folder named %s", manifest, r.Stamp)
	}
	job, err := a.findSetJob(r.JobID)
	if err != nil {
		return err
	}
	infos, err := checkRunFolders(job, r.Folders, runFolderPlacesFor(cliActor))
	if err != nil {
		return err
	}
	if len(infos) != len(r.Folders) {
		return errors.New("the folders of a roll back are kept as checked, without blank ones")
	}
	for i, f := range infos {
		if f.Path != r.Folders[i] {
			return fmt.Errorf("%s is the folder %s: the folders of a roll back are kept as checked", r.Folders[i], f.Path)
		}
	}
	setDir := filepath.Dir(filepath.Dir(manifest))
	inRoot := false
	for _, f := range infos {
		for _, root := range rollbackSafetyRoots(f.Path) {
			if samePath(setDir, filepath.Join(root, safetyName(job.Name))) {
				inRoot = true
			}
		}
	}
	if !inRoot {
		return fmt.Errorf("%s is not in a safety folder of the folders of this roll back", manifest)
	}
	if why := safetyChainLink(manifest); why != "" {
		return errors.New(why)
	}
	m, err := readRollbackManifest(manifest)
	if err != nil {
		return fmt.Errorf("the roll back record %s cannot be read: %w", manifest, err)
	}
	if m.JobID != r.JobID || !m.Created.Equal(r.Created) {
		return fmt.Errorf("%s is not the record of this roll back", manifest)
	}
	return nil
}

// storeRunFolderRecord keeps r once it is checked (checkRunFolderEntry).
func (a *App) storeRunFolderRecord(r runFolderRecord) error {
	if err := a.checkRunFolderEntry(r); err != nil {
		return err
	}
	return addRunFolderEntry(r)
}

// recordRunFolders stores r: in the service's store, through the service
// when this app works on its settings, with the ticket the run was started
// with (run_folder_tickets.go).
func (a *App) recordRunFolders(r runFolderRecord, ticket string) error {
	if a.delegated() {
		return a.apiClient.Call("RecordRollbackRunFolders", nil, r, ticket)
	}
	return a.storeRunFolderRecord(r)
}

// runFolderRecords is the stored entries of set jobID (none when the store
// cannot be read: then only the set's own folders count, as before).
// Through the service only those of the folders this app holds a ticket
// for, and none without one.
func (a *App) runFolderRecords(jobID string) []runFolderRecord {
	var recs []runFolderRecord
	var err error
	if a.delegated() {
		ticket := a.heldRunTicket(jobID)
		if ticket == "" {
			return nil
		}
		err = a.apiClient.Call("RollbackRunFolderRecords", &recs, jobID, ticket)
	} else {
		recs, err = runFolderRecordsOf(jobID)
	}
	if err != nil {
		writeDebugLog(fmt.Sprintf("Roll back run folders of %s not read: %v", jobID, err))
		return nil
	}
	return recs
}

// forgetRunFolders removes the stored entry of set jobID's record manifest
// (through the service with the ticket this app holds for the set).
func (a *App) forgetRunFolders(jobID, manifest string) {
	a.forgetRunFoldersWith(jobID, manifest, a.heldRunTicket(jobID))
}

// forgetRunFoldersWith is forgetRunFolders with ticket.
func (a *App) forgetRunFoldersWith(jobID, manifest, ticket string) {
	var err error
	if a.delegated() {
		err = a.apiClient.Call("ForgetRollbackRunFolders", nil, jobID, manifest, ticket)
	} else {
		err = forgetRunFolderRecord(jobID, manifest)
	}
	if err != nil {
		writeDebugLog(fmt.Sprintf("Roll back run folders of %s: the entry of %s not removed: %v", jobID, manifest, err))
	}
}

// recordsForTicket is the service's answer to RollbackRunFolderRecords: the
// entries of set jobID for the folders ticket is good for.
func recordsForTicket(jobID, ticket string) ([]runFolderRecord, error) {
	folders, err := runFolderTickets.folders(ticket, jobID, false)
	if err != nil {
		return nil, err
	}
	recs, err := runFolderRecordsOf(jobID)
	if err != nil {
		return nil, err
	}
	out := []runFolderRecord{}
	for _, r := range recs {
		if sameFolderList(r.Folders, folders) {
			out = append(out, r)
		}
	}
	return out, nil
}

// forgetForTicket is the service's answer to ForgetRollbackRunFolders: the
// entry of set jobID's record manifest goes only for a ticket good for its
// folders (one a run was started with too, for that run's own entry).
func forgetForTicket(jobID, manifest, ticket string) error {
	folders, err := runFolderTickets.folders(ticket, jobID, true)
	if err != nil {
		return err
	}
	recs, err := runFolderRecordsOf(jobID)
	if err != nil {
		return err
	}
	stamp := filepath.Base(filepath.Dir(filepath.Clean(manifest)))
	for _, r := range recs {
		if samePath(r.Manifest, manifest) && r.Stamp == stamp {
			if !sameFolderList(r.Folders, folders) {
				return errRunFolderTicket
			}
			return forgetRunFolderRecord(jobID, manifest)
		}
	}
	return nil
}
