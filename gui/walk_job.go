package main

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"

	"pbscommon"

	"github.com/salvanza/salvanza_client/gui/api"
)

// What a folder Backup Set's runs walk (ScheduledJob.WalkSettings): on
// Linux they stay on the file system of each folder unless the set enters
// them all or names others, and may leave out lost+found and files marked
// chattr +d. The settings travel with the run like its change detection: in
// the job copy registered under the run's postActionsKey, or in the request
// the GUI hands to the service. A one-off backup has none, so it stays on
// each folder's file system, as the official client does by default.

// runWalk returns the walk settings of the run registered under
// postActionsKey; none for a one-off backup or a machine set.
func (a *App) runWalk(postActionsKey string) pbscommon.WalkSettings {
	job := a.runJob(postActionsKey)
	if job == nil || job.BackupType == "machine" {
		return pbscommon.WalkSettings{}
	}
	return jobWalk(*job, runtime.GOOS)
}

// jobWalk is what a folder set's runs walk. A Linux set saved before 2.1
// (no WalkChosen) backs up every file system, as it did then, also before
// the upgrade has been written to the sets file.
func jobWalk(job ScheduledJob, goos string) pbscommon.WalkSettings {
	w := job.WalkSettings
	// A request the app handed to the service carries the walk the app
	// decided (SetRunWalk), so it is taken as it is.
	if goos == "linux" && !job.WalkChosen && job.ID != "service-request" {
		w.AllFileSystems, w.IncludeDev = true, nil
	}
	return w
}

// upgradeJobWalk gives a Linux folder set saved before 2.1 its walk
// settings: every file system, as before, marked WalkKeptAll so the editor
// says why. It reports whether it changed the set.
func upgradeJobWalk(job *ScheduledJob, goos string) bool {
	if goos != "linux" || job.BackupType == "machine" || job.WalkChosen {
		return false
	}
	job.AllFileSystems, job.IncludeDev = true, nil
	job.WalkChosen, job.WalkKeptAll = true, true
	return true
}

// upgradeWalkSettings writes the upgrade of upgradeJobWalk into the sets
// file once, when the scheduler starts, so the setting is stored with each
// old set and shown in its editor. An app working through the service leaves
// it to the service, whose sets they are.
func (a *App) upgradeWalkSettings() {
	if runtime.GOOS != "linux" || a.delegated() {
		return
	}
	jobsFileMu.Lock()
	defer jobsFileMu.Unlock()
	path, err := getScheduledJobsPath()
	if err != nil {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return // no sets yet, or none readable: nothing to upgrade
	}
	var jobs []ScheduledJob
	if err := json.Unmarshal(stripUTF8BOM(data), &jobs); err != nil {
		writeDebugLog(fmt.Sprintf("Warning: walk settings not upgraded, the sets file does not read: %v", err))
		return
	}
	changed := 0
	for i := range jobs {
		if upgradeJobWalk(&jobs[i], runtime.GOOS) {
			changed++
		}
	}
	if changed == 0 {
		return
	}
	out, err := json.MarshalIndent(jobs, "", "  ")
	if err != nil {
		return
	}
	if err := atomicWriteFile(path, out, 0600); err != nil {
		writeDebugLog(fmt.Sprintf("Warning: walk settings of %d set(s) not written: %v", changed, err))
		return
	}
	writeDebugLog(fmt.Sprintf("%d folder set(s) saved before 2.1 keep backing up every file system (setting written)", changed))
}

// DryRunFolder is what a dry run of one folder of a set found
// (DryRunBackupSet): what would be backed up, and what would not and why.
type DryRunFolder struct {
	Folder   string   `json:"folder"`
	Error    string   `json:"error,omitempty"`
	Files    int      `json:"files"`
	Folders  int      `json:"folders"`
	Bytes    int64    `json:"bytes"`
	Skipped  []string `json:"skipped,omitempty"`
	Excluded []string `json:"excluded,omitempty"`
	// More counts the entries left out of Skipped and Excluded beyond the
	// first dryRunListMax of each.
	More int `json:"more,omitempty"`
}

const dryRunListMax = 200

// DryRunBackupSet walks a folder set's folders with its exclusions and walk
// settings, as its runs would, and says what they would back up, without
// reading file contents or connecting to the server (the command line's
// -dry-run). The set need not be saved: the editor sends what is on screen.
// With the service the walk is the service's, which reads what the runs read.
func (a *App) DryRunBackupSet(job ScheduledJob) ([]DryRunFolder, error) {
	if a.delegated() {
		var out []DryRunFolder
		err := a.apiClient.Call("DryRunBackupSet", &out, job)
		return out, err
	}
	if job.BackupType == "machine" {
		return nil, fmt.Errorf("a dry run is for folder sets")
	}
	if len(job.BackupDirs) == 0 {
		return nil, fmt.Errorf("add at least one folder to back up")
	}
	w := jobWalk(job, runtime.GOOS)
	var out []DryRunFolder
	for _, dir := range job.BackupDirs {
		r := DryRunFolder{Folder: dir}
		archive := &pbscommon.PXARArchive{ExcludeList: job.ExcludeList, ExcludeRoot: dir}
		if err := w.Apply(archive); err != nil {
			r.Error = err.Error()
			out = append(out, r)
			continue
		}
		sum, err := archive.Survey(dir, nil)
		if err != nil {
			r.Error = err.Error()
		}
		r.Files, r.Folders, r.Bytes = sum.Files, sum.Folders, sum.Bytes
		r.Skipped, r.More = capList(sum.Skipped, r.More)
		r.Excluded, r.More = capList(sum.Excluded, r.More)
		out = append(out, r)
	}
	return out, nil
}

func capList(list []string, more int) ([]string, int) {
	if len(list) > dryRunListMax {
		return list[:dryRunListMax], more + len(list) - dryRunListMax
	}
	return list, more
}

// SetRunWalk records the walk settings of a folder Backup Set run the GUI
// handed to the service (api.RunWalkRegistrar).
func (a *App) SetRunWalk(runKey string, w api.WalkSettings) {
	if job := a.runJob(runKey); job != nil {
		job.WalkSettings = walkFromAPI(w)
	}
}

// walkToAPI and walkFromAPI carry the settings across the service's API.
func walkToAPI(w pbscommon.WalkSettings) *api.WalkSettings {
	if !w.AllFileSystems && len(w.IncludeDev) == 0 && !w.SkipLostAndFound && !w.SkipNoDump && !w.OfficialPatterns {
		return nil
	}
	return &api.WalkSettings{
		AllFileSystems:   w.AllFileSystems,
		IncludeDev:       w.IncludeDev,
		SkipLostAndFound: w.SkipLostAndFound,
		SkipNoDump:       w.SkipNoDump,
		OfficialPatterns: w.OfficialPatterns,
	}
}

func walkFromAPI(w api.WalkSettings) pbscommon.WalkSettings {
	return pbscommon.WalkSettings{
		AllFileSystems:   w.AllFileSystems,
		IncludeDev:       w.IncludeDev,
		SkipLostAndFound: w.SkipLostAndFound,
		SkipNoDump:       w.SkipNoDump,
		OfficialPatterns: w.OfficialPatterns,
	}
}
