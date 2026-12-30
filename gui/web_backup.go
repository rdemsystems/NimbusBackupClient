//go:build service

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"pbscommon"
	"strings"

	"github.com/salvanza/salvanza_client/gui/webui"
)

// One-off Backup on the web page: the folders or disks picked in the page's
// own folder tree and disk list, backed up once to a backup server already
// set up. The service's StartBackup and StartMachineBackup run a backup to its
// end before they return, so the page's calls start the run in the
// background under an entry of the service's run list (as Run Now does), and
// the page follows it there: progress, Stop, Pause, and its end.

// webOneOff is a one-off backup asked for from the page.
type webOneOff struct {
	machine     bool
	backupType  string
	paths       []string // folders, or disks for a machine backup
	excludes    []string
	backupID    string
	useVSS      bool
	pbsServerID string
	comment     string
}

// webRunOneOff runs a one-off backup to its end under key (a variable for
// the tests).
var webRunOneOff = func(a *App, b webOneOff, key string) error {
	if b.machine {
		return a.StartMachineBackup(b.backupType, b.paths, b.backupID, b.useVSS, "", b.pbsServerID, b.comment, key)
	}
	return a.StartBackup(b.backupType, b.paths, nil, b.excludes, b.backupID, b.useVSS, "", b.pbsServerID, b.comment, key)
}

var (
	errWebOneOffNoRuns  = errors.New("The service's run list is not ready yet. Try again in a moment.")
	errWebOneOffNothing = errors.New("Pick at least one folder or disk to back up.")
)

// webBackupCalls makes the page's One-off Backup calls CallerFuncs of d.
func webBackupCalls(a *App, d *webui.Dispatcher) error {
	calls := map[string]webui.CallerFunc{
		// StartBackup(backupType, backupDirs, driveLetters, excludeList,
		// backupID, useVSS, compression, pbsServerID, comment, postActionsKey)
		"StartBackup": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			var b webOneOff
			var drives []string
			var compression, key string
			if err := webArgs(args, &b.backupType, &b.paths, &drives, &b.excludes, &b.backupID, &b.useVSS,
				&compression, &b.pbsServerID, &b.comment, &key); err != nil {
				return nil, err
			}
			if b.backupType != "directory" {
				return nil, fmt.Errorf("a one-off backup of folders has the type directory, not %q", b.backupType)
			}
			// driveLetters: a folder backup never reads them (the service's
			// StartBackup takes backupDirs for it); a split one-off passes the
			// form's disk list along, as in the app.
			_ = drives
			return webStartOneOff(a, c, b, compression, key)
		},
		// StartMachineBackup(backupType, devices, backupID, useVSS,
		// compression, pbsServerID, comment, postActionsKey)
		"StartMachineBackup": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			b := webOneOff{machine: true}
			var compression, key string
			if err := webArgs(args, &b.backupType, &b.paths, &b.backupID, &b.useVSS,
				&compression, &b.pbsServerID, &b.comment, &key); err != nil {
				return nil, err
			}
			if b.backupType != "machine" && b.backupType != "machine-vm" {
				return nil, fmt.Errorf("a one-off backup of disks has the type machine or machine-vm, not %q", b.backupType)
			}
			return webStartOneOff(a, c, b, compression, key)
		},
	}
	for name, f := range calls {
		// A backup reads every file it is given with the service's rights:
		// an administrator's only.
		inner := f
		if err := d.SetCallerFunc(name, func(c *webui.Caller, args []json.RawMessage) (any, error) {
			if err := webAdminGeneral(c); err != nil {
				return nil, err
			}
			return inner(c, args)
		}); err != nil {
			return err
		}
	}
	return nil
}

// webStartOneOff checks a one-off backup from the page, starts it in the
// background under a new entry of the service's run list, and logs it.
func webStartOneOff(a *App, c *webui.Caller, b webOneOff, compression, key string) (any, error) {
	// The page always leaves these to the service: the Backup Options
	// compression, and no after-backup actions (a one-off never has any).
	if compression != "" || key != "" {
		return nil, errors.New("a one-off backup from the web page takes no compression level and no run key")
	}
	var paths []string
	for _, p := range b.paths {
		if p = strings.TrimSpace(p); p != "" {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		return nil, errWebOneOffNothing
	}
	b.paths = paths
	b.comment = strings.TrimSpace(b.comment)
	// A server named that is not set up is said now, not as a failed run
	// (none named: the default, or the older single server, as the run
	// resolves it).
	cfg := a.configNow()
	if cfg == nil {
		return nil, errors.New("configuration not loaded")
	}
	if b.pbsServerID != "" {
		if _, err := cfg.GetPBSServer(b.pbsServerID); err != nil {
			return nil, err
		}
	}
	if a.runReporter == nil {
		return nil, errWebOneOffNoRuns
	}
	name := b.comment
	if name == "" {
		name = "One-off backup"
	}
	runID := a.runReporter.BeginRun(name)
	// The backup ID on the run's entry: a split one-off waits for each part's
	// end by it (backup:complete's backupId, webService.watchRuns).
	if s, ok := a.runReporter.(interface{ SetRunBackupID(jobID, backupID string) }); ok {
		id := b.backupID
		if id == "" {
			id = pbscommon.DefaultBackupID() // as StartBackup does
		}
		s.SetRunBackupID(runID, id)
	}
	runKey := a.TrackRequestRun(runID, b.backupType, "", false)
	what := "folders"
	if b.machine {
		what = "disks"
	}
	fields := append([]string{"backup", b.backupID, what, strings.Join(b.paths, "; ")}, webStoredServerFields(a, b.pbsServerID)...)
	if b.comment != "" {
		fields = append(fields, "comment", b.comment)
	}
	c.Log(webui.EventBackupStarted, "One-off backup started", fields...)
	go func() {
		if err := webRunOneOff(a, b, runKey); err != nil {
			// Only if the backup's own end did not record it already.
			a.finishRun(runID, false, err.Error())
		}
	}()
	return nil, nil
}
