package main

import (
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
	return job.WalkSettings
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
