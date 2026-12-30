//go:build service

package main

// The web page's restores, undeletes and roll backs, and the folder
// browser's calls. Each runs in the service on the same code as the app's
// window (restore_app.go, undelete_rollback.go, dirlist.go), for the account
// signed in (actor.go). What writes files where the page chooses, or replaces
// or deletes them, needs the password typed again (webui.Caller.ConfirmFor):
// every restore (the service writes with its own rights, with the owners and
// permissions the backup recorded, so a file put in the right folder could
// run as root or Local System), every undelete (it can put back a file that
// was deleted on purpose, such as a key or a rule), a roll back, its undo,
// and deleting what a roll back kept, and saving a network share login. A
// new folder (empty) and Stop do not. Each is written to the access log
// with who, from where, which set or backup, which snapshot and where to
// (with the network share and the login's user name, when it is on one).
//
// A network share (\\server\share) is used from the page only on a server
// with a saved network share login (checkWebPath), and always with that
// login (holdShares): never as the computer's own account.

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/salvanza/salvanza_client/gui/webui"
)

// What the web page's calls start; tests put stand-ins here.
var (
	webStartRestore     = (*App).restoreFor
	webStartUndelete    = (*App).undeleteFor
	webStartRollback    = (*App).rollbackFor
	webStartUndeleteIn  = (*App).undeleteRunFor
	webStartRollbackIn  = (*App).rollbackRunFor
	webUndoRollback     = (*App).undoRollbackFor
	webDeleteKept       = (*App).deleteRollbackCopiesFor
	webCancelRestore    = (*App).CancelRestoreRun
	webSetShareLogin    = (*App).SetShareLogin
	webDeleteShareLogin = (*App).DeleteShareLogin
	webDryRun           = (*App).DryRunBackupSet
	webSplitPlan        = (*App).CreateBackupSplitPlan
	// webOriginalPath is where an in-place restore puts a snapshot's files,
	// for the access log ("" when the snapshot does not say).
	webOriginalPath = func(a *App, pbsID, backupID string, unix int64) string {
		if m, err := a.GetSnapshotMeta(pbsID, backupID, unix); err == nil && m != nil {
			return m.OriginalPath
		}
		return ""
	}
)

// Why the password is asked again, shown in the page's password box.
const (
	webWhyInPlace          = "A restore to the original place replaces the files that are there now."
	webWhyOverwrite        = "This restore replaces files that are already in the destination folder."
	webWhyRestore          = "A restore writes files with the owners and permissions the backup recorded, in any folder of this computer."
	webWhyUndelete         = "An undelete puts files back with the owners and permissions the backup recorded, including files that were deleted on purpose."
	webWhyRollback         = "A roll back replaces files in the Backup Set's folders and can remove files from them."
	webWhyUndo             = "Undoing a roll back deletes the files it restored and puts back the versions it kept."
	webWhyDeleteKept       = "Deleting the versions a roll back kept cannot be undone."
	webWhyShareLogin       = "A network share login is used by the service for every restore and backup on that server's shares."
	webWhyShareLoginDelete = "Backups and restores on that server's shares cannot connect without the login."
	webWhyUndeleteRoot     = "This undelete works on the root of a drive and can put back files anywhere on it, with the owners and permissions the backup recorded."
	webWhyRollbackSystem   = "This roll back works on a system folder or the root of a drive: it replaces files there, which can stop the system or its programs from working."
	webLogPathsListed      = 20
)

// webWhyRunFolders is why the password is asked again for a run of kind on
// folders chosen for it: the stronger words when one of them needs it
// (runFolderGuardOf), else plain.
func webWhyRunFolders(kind string, folders []RunFolderInfo) string {
	for _, f := range folders {
		if runFolderGuardOf(kind, f.Class, "page").password {
			if kind == "undelete" {
				return webWhyUndeleteRoot
			}
			return webWhyRollbackSystem
		}
	}
	if kind == "undelete" {
		return webWhyUndelete
	}
	return webWhyRollback
}

// webActorOf is the account of a web call, an administrator or not (nil:
// nobody, not one).
func webActorOf(c *webui.Caller) actor {
	if c == nil {
		return actor{Web: true}
	}
	return actor{Account: c.Account, Web: true, SID: c.SID, Admin: c.Admin, System: c.System}
}

// webAdminOnly refuses a change of files on this computer (or of a network
// share login) to a caller that is not an administrator, before the password
// is asked again or anything is looked at (actor.mayChange; the operations
// themselves check it again).
func webAdminOnly(c *webui.Caller) error { return webActorOf(c).mayChange() }

// errWebAdminSignIn is errWebNeedsAdmin in general words.
var errWebAdminSignIn error = webNeedsAdmin{general: true}

// setWebShareLogin sets webShareLogin (actor.go) under its lock.
func setWebShareLogin(f func(server string) (string, bool)) {
	webShareLoginMu.Lock()
	defer webShareLoginMu.Unlock()
	webShareLogin = f
}

// configNow is a.config as it is now, read under shareLoginsMu, which
// swapConfig puts a new one in place under: for the web page's calls, which
// may run while the settings are read again.
func (a *App) configNow() *Config {
	shareLoginsMu.Lock()
	defer shareLoginsMu.Unlock()
	return a.config
}

// webAdminGeneral is webAdminOnly for a change that is not a restore (a
// setting, a Backup Set, a server, a key, a share login, a stop): the same
// refusal in general words.
func webAdminGeneral(c *webui.Caller) error {
	if webActorOf(c).mayChange() != nil {
		return errWebAdminSignIn
	}
	return nil
}

// webFileCalls makes the web page's file calls CallerFuncs of d: each needs
// to know who makes it.
func webFileCalls(a *App, d *webui.Dispatcher) error {
	// Network shares from the page: only on a server with a saved login.
	setWebShareLogin(a.shareLoginUser)
	calls := map[string]webui.CallerFunc{
		"ListFolderPlaces": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			if err := webArgs(args); err != nil {
				return nil, err
			}
			// The mapped drives of this account only (its SID).
			return a.listFolderPlacesFor(webActorOf(c))
		},
		"SetShareLogin": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			return nil, webShareLoginCall(a, c, args)
		},
		"DeleteShareLogin": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			var server string
			if err := webArgs(args, &server); err != nil {
				return nil, err
			}
			if err := webAdminGeneral(c); err != nil {
				return nil, err
			}
			if err := c.ConfirmFor(webWhyShareLoginDelete); err != nil {
				return nil, err
			}
			if err := webDeleteShareLogin(a, server); err != nil {
				return nil, err
			}
			c.Log(webui.EventShareLogin, "Network share login removed", "server", server)
			return nil, nil
		},
		"CheckShareAccess": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			var paths []string
			if err := webArgs(args, &paths); err != nil {
				return nil, err
			}
			return a.checkShareAccessFor(webActorOf(c), paths)
		},
		"ListDirectory": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			var path string
			if err := webArgs(args, &path); err != nil {
				return nil, err
			}
			return a.listDirectoryFor(webActorOf(c), path)
		},
		"CreateFolder": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			return webCreateFolderCall(a, c, args)
		},
		"RenameFolder": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			return webRenameFolderCall(a, c, args)
		},
		// Each start returns the run's id; Stop on its card passes it to
		// CancelRestoreRun (restore_runs.go).
		"RestoreSnapshotWith": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			return webRestoreCall(a, c, args)
		},
		"CancelRestore": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			if err := webArgs(args); err != nil {
				return nil, err
			}
			if err := webAdminGeneral(c); err != nil {
				return nil, err
			}
			// Without a run id the stop would reach whichever run is going,
			// perhaps another person's: the page stops its own run by its id
			// (CancelRestoreRun), which every start from the page returns.
			return nil, errWebStopNeedsRun
		},
		"CancelRestoreRun": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			var run string
			if err := webArgs(args, &run); err != nil {
				return nil, err
			}
			if err := webAdminGeneral(c); err != nil {
				return nil, err
			}
			if run == "" {
				return nil, errWebStopNeedsRun
			}
			return nil, webStopCall(a, c, run)
		},
		"StartUndelete": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			return webUndeleteCall(a, c, args)
		},
		"StartRollback": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			return webRollbackCall(a, c, args)
		},
		"UndoRollback": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			return webUndoCall(a, c, args)
		},
		"DeleteRollbackCopies": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			return nil, webDeleteKeptCall(a, c, args)
		},
		// Looking at a set's folders: refused for a set with a folder the
		// page may not reach (actor.mayReadSet), before any is walked.
		"ScanUndelete": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			var jobID string
			var days int
			if err := webArgs(args, &jobID, &days); err != nil {
				return nil, err
			}
			return a.scanUndeleteFor(webActorOf(c), jobID, days)
		},
		// Stops this account's own scans and previews only.
		"CancelSetScan": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			if err := webArgs(args); err != nil {
				return nil, err
			}
			cancelSetScans(webActorOf(c))
			return nil, nil
		},
		"PreviewRollback": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			var jobID string
			var snapshotUnix int64
			if err := webArgs(args, &jobID, &snapshotUnix); err != nil {
				return nil, err
			}
			return a.previewRollbackFor(webActorOf(c), jobID, snapshotUnix)
		},
		"ListRollbacks": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			var jobID string
			if err := webArgs(args, &jobID); err != nil {
				return nil, err
			}
			return a.listRollbacksFor(webActorOf(c), jobID)
		},
		// Only these folders (run_folders.go): an administrator's only, here
		// too (not webReadCalls; mayChooseRunFolders checks it again).
		"CheckRunFolders": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			var jobID string
			var folders []string
			if err := webArgs(args, &jobID, &folders); err != nil {
				return nil, err
			}
			return a.checkRunFoldersFor(webActorOf(c), jobID, folders)
		},
		"ScanUndeleteIn": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			var jobID string
			var days int
			var folders []string
			if err := webArgs(args, &jobID, &days, &folders); err != nil {
				return nil, err
			}
			return a.scanUndeleteRunFor(webActorOf(c), jobID, days, folders)
		},
		"ListSetSnapshotsIn": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			var jobID string
			var folders []string
			if err := webArgs(args, &jobID, &folders); err != nil {
				return nil, err
			}
			return a.listSetSnapshotsRunFor(webActorOf(c), jobID, folders)
		},
		"PreviewRollbackIn": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			var jobID string
			var snapshotUnix int64
			var folders []string
			if err := webArgs(args, &jobID, &snapshotUnix, &folders); err != nil {
				return nil, err
			}
			return a.previewRollbackRunFor(webActorOf(c), jobID, snapshotUnix, folders)
		},
		"StartUndeleteIn": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			return webUndeleteInCall(a, c, args)
		},
		"StartRollbackIn": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			return webRollbackInCall(a, c, args)
		},
	}
	names := make([]string, 0, len(calls))
	for n := range calls {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if err := d.SetCallerFunc(n, calls[n]); err != nil {
			return err
		}
	}
	return nil
}

// webArgs decodes a call's arguments into ptrs, one each, and refuses any
// other number of them.
func webArgs(args []json.RawMessage, ptrs ...any) error {
	if len(args) != len(ptrs) {
		return fmt.Errorf("takes %d arguments, %d given", len(ptrs), len(args))
	}
	for i, p := range ptrs {
		if err := json.Unmarshal(args[i], p); err != nil {
			return fmt.Errorf("argument %d: %w", i+1, err)
		}
	}
	return nil
}

// errWebStopNeedsRun: a stop from the page names its run.
var errWebStopNeedsRun = errors.New("the run to stop is not known to this page: reload the page and press Stop on the run's card")

// webStopCall is Stop on the page's restore card: the run with id.
func webStopCall(a *App, c *webui.Caller, run string) error {
	if err := webCancelRestore(a, run); err != nil {
		return err
	}
	c.Log(webui.EventRestoreStop, "Stop of a restore, undelete or roll back", "run", run)
	return nil
}

// webCreateFolderCall makes a folder for the folder browser's "New folder".
func webCreateFolderCall(a *App, c *webui.Caller, args []json.RawMessage) (DirEntry, error) {
	var parent, name string
	if err := webArgs(args, &parent, &name); err != nil {
		return DirEntry{}, err
	}
	if err := webAdminOnly(c); err != nil {
		return DirEntry{}, err
	}
	e, err := a.createFolderFor(webActorOf(c), parent, name)
	if err != nil {
		return DirEntry{}, err
	}
	c.Log(webui.EventFolderCreated, "New folder from the folder browser", append([]string{"folder", e.Path}, webShareFields(a, e.Path)...)...)
	writeDebugLog(fmt.Sprintf("Web interface: folder %s made by %s from %s", e.Path, c.Account, c.IP))
	return e, nil
}

// webRenameFolderCall renames a folder for the folder browser (F2, and a
// new folder named in place).
func webRenameFolderCall(a *App, c *webui.Caller, args []json.RawMessage) (DirEntry, error) {
	var path, name string
	if err := webArgs(args, &path, &name); err != nil {
		return DirEntry{}, err
	}
	if err := webAdminOnly(c); err != nil {
		return DirEntry{}, err
	}
	e, err := a.renameFolderFor(webActorOf(c), path, name)
	if err != nil {
		return DirEntry{}, err
	}
	c.Log(webui.EventFolderRenamed, "Folder renamed in the folder browser", append([]string{"folder", path, "renamed_to", e.Path}, webShareFields(a, e.Path)...)...)
	writeDebugLog(fmt.Sprintf("Web interface: folder %s renamed to %s by %s from %s", path, e.Path, c.Account, c.IP))
	return e, nil
}

// webRestoreCall is RestoreSnapshotWith from the page.
func webRestoreCall(a *App, c *webui.Caller, args []json.RawMessage) (string, error) {
	var req RestoreRequest
	if err := webArgs(args, &req); err != nil {
		return "", err
	}
	if err := webAdminOnly(c); err != nil {
		return "", err
	}
	mode := RestoreMode(req.Mode)
	switch mode {
	case "", RestoreModeAlternateAbs, RestoreModeAlternateFlat:
		if err := checkWebPath(req.DestPath); err != nil {
			return "", fmt.Errorf("destination: %w", err)
		}
	case RestoreModeOriginal:
		// The folder the snapshot was made from is held to the same rule as
		// one typed on the page; checked here too so the page hears it at
		// once (the restore checks every folder again before it writes:
		// RestoreOptions.TargetRoot).
		if t, err := time.Parse("2006-01-02T15:04:05Z", req.SnapshotID); err == nil {
			if p := webOriginalPath(a, req.PBSID, req.BackupID, t.Unix()); p != "" {
				if err := checkWebPath(filepath.Clean(p)); err != nil {
					return "", fmt.Errorf("in-place restore not possible from the web page: the snapshot's original folder %w", err)
				}
			}
		}
	default:
		return "", fmt.Errorf("unknown restore mode %q", req.Mode)
	}
	if req.BackupID == "" || req.SnapshotID == "" {
		return "", errors.New("choose a backup and a snapshot first")
	}
	switch {
	case mode == RestoreModeOriginal:
		if err := c.ConfirmFor(webWhyInPlace); err != nil {
			return "", err
		}
	case req.Choices.Overwrite.Any():
		if err := c.ConfirmFor(webWhyOverwrite); err != nil {
			return "", err
		}
	default:
		if err := c.ConfirmFor(webWhyRestore); err != nil {
			return "", err
		}
	}
	run, err := webStartRestore(a, webActorOf(c), req)
	if err != nil {
		return "", err
	}
	to := req.DestPath
	if mode == RestoreModeOriginal {
		to = "the original place"
		if t, err := time.Parse("2006-01-02T15:04:05Z", req.SnapshotID); err == nil {
			if p := webOriginalPath(a, req.PBSID, req.BackupID, t.Unix()); p != "" {
				to += ": " + p
			}
		}
	}
	from := "the whole snapshot"
	if len(req.IncludePaths) > 0 {
		from = webPathList(req.IncludePaths)
	}
	if mode == "" {
		mode = RestoreModeAlternateAbs
	}
	c.Log(webui.EventRestore, fmt.Sprintf("Restore of %s @ %s", req.BackupID, req.SnapshotID),
		append([]string{"server", webServerName(a, req.PBSID), "backup", req.BackupID, "snapshot", req.SnapshotID,
			"mode", string(mode), "from", from, "to", to, "overwrite", webOverwriteText(req.Choices.Overwrite.Files, req.Choices.Overwrite.Symlinks, req.Choices.Overwrite.Hardlinks),
			"run", run}, webShareFields(a, req.DestPath)...)...)
	writeDebugLog(fmt.Sprintf("Web interface: restore of %s @ %s to %s started by %s from %s", req.BackupID, req.SnapshotID, to, c.Account, c.IP))
	return run, nil
}

// webUndeleteCall is StartUndelete from the page.
func webUndeleteCall(a *App, c *webui.Caller, args []json.RawMessage) (string, error) {
	var jobID, dest string
	var items []UndeleteItem
	var verify bool
	if err := webArgs(args, &jobID, &items, &dest, &verify); err != nil {
		return "", err
	}
	if err := webAdminOnly(c); err != nil {
		return "", err
	}
	if dest != "" {
		if err := checkWebPath(dest); err != nil {
			return "", fmt.Errorf("destination: %w", err)
		}
	}
	job, err := a.loadSetJob(jobID)
	if err != nil {
		return "", err
	}
	// Every undelete, also to where the files were: the page names the files
	// and snapshots, so a file deleted on purpose (a key, a rule) could be
	// put back with the service's rights.
	if err := c.ConfirmFor(webWhyUndelete); err != nil {
		return "", err
	}
	run, err := webStartUndelete(a, webActorOf(c), jobID, items, dest, verify)
	if err != nil {
		return "", err
	}
	snaps := map[int64]bool{}
	paths := make([]string, 0, len(items))
	for _, it := range items {
		snaps[it.SnapshotUnix] = true
		paths = append(paths, archiveBaseOf(it.Archive)+": "+it.Path)
	}
	to := dest
	if dest == "" {
		to = "where they were: " + strings.Join(webSetDirs(job), ", ")
	}
	c.Log(webui.EventUndelete, fmt.Sprintf("Undelete of %d files of Backup Set %s (%s)", len(items), job.Name, job.ID),
		append([]string{"backup", setBackupID(job), "snapshot", webSnapshotList(snaps), "from", webPathList(paths), "to", to, "run", run}, webShareFields(a, dest)...)...)
	writeDebugLog(fmt.Sprintf("Web interface: undelete of %d files of %q started by %s from %s", len(items), job.Name, c.Account, c.IP))
	return run, nil
}

// webRollbackCall is StartRollback from the page.
func webRollbackCall(a *App, c *webui.Caller, args []json.RawMessage) (string, error) {
	var jobID, policy string
	var snapshotUnix int64
	var backupFirst, verify bool
	var confirmRemove int
	if err := webArgs(args, &jobID, &snapshotUnix, &policy, &backupFirst, &confirmRemove, &verify); err != nil {
		return "", err
	}
	if err := webAdminOnly(c); err != nil {
		return "", err
	}
	switch policy {
	case rollbackReplace, rollbackMissing, rollbackExact:
	default:
		return "", fmt.Errorf("unknown roll back policy %q", policy)
	}
	job, err := a.loadSetJob(jobID)
	if err != nil {
		return "", err
	}
	if err := c.ConfirmFor(webWhyRollback); err != nil {
		return "", err
	}
	run, err := webStartRollback(a, webActorOf(c), jobID, snapshotUnix, policy, backupFirst, confirmRemove, verify)
	if err != nil {
		return "", err
	}
	snap := time.Unix(snapshotUnix, 0).UTC().Format("2006-01-02T15:04:05Z")
	c.Log(webui.EventRollback, fmt.Sprintf("Roll back of Backup Set %s (%s)", job.Name, job.ID),
		"backup", setBackupID(job), "snapshot", snap, "policy", policy, "backup_first", strconv.FormatBool(backupFirst),
		"to", strings.Join(webSetDirs(job), ", "), "run", run)
	writeDebugLog(fmt.Sprintf("Web interface: roll back of %q to %s started by %s from %s", job.Name, snap, c.Account, c.IP))
	return run, nil
}

// webRunFoldersStart checks a run of kind on the folders chosen for it from
// the page, before the password is asked: who may choose them, the folders
// themselves (setJobForRun), and each folder to be typed again. It returns
// the run's copy of the set, the folders, and what the start is given: the
// folders and those typed again, never a password sent with the call (the
// page's own password box is the one asked, webui.Caller.ConfirmFor).
func webRunFoldersStart(a *App, c *webui.Caller, kind, jobID string, sent RunFolders) (ScheduledJob, []RunFolderInfo, RunFolders, error) {
	if !hasRunFolders(sent.Folders) {
		return ScheduledJob{}, nil, RunFolders{}, errRunFoldersNone
	}
	job, infos, err := a.setJobForRun(webActorOf(c), jobID, sent.Folders)
	if err != nil {
		return ScheduledJob{}, nil, RunFolders{}, err
	}
	run := RunFolders{Folders: sent.Folders, Confirm: sent.Confirm}
	// The typed folders now, so a missing one is said before the password
	// is asked; the password itself is the call's (the start checks both).
	asked := webActorOf(c)
	asked.Reconfirmed = true
	if err := checkRunFolderGuards(a, asked, kind, jobID, infos, run); err != nil {
		return ScheduledJob{}, nil, RunFolders{}, err
	}
	return job, infos, run, nil
}

// webUndeleteInCall is StartUndeleteIn from the page: an undelete in the
// folders chosen for it only, always with the password again.
func webUndeleteInCall(a *App, c *webui.Caller, args []json.RawMessage) (string, error) {
	var jobID, dest string
	var items []UndeleteItem
	var verify bool
	var sent RunFolders
	if err := webArgs(args, &jobID, &items, &dest, &verify, &sent); err != nil {
		return "", err
	}
	if err := webAdminOnly(c); err != nil {
		return "", err
	}
	if dest != "" {
		if err := checkWebPath(dest); err != nil {
			return "", fmt.Errorf("destination: %w", err)
		}
	}
	job, infos, run, err := webRunFoldersStart(a, c, "undelete", jobID, sent)
	if err != nil {
		return "", err
	}
	if err := c.ConfirmFor(webWhyRunFolders("undelete", infos)); err != nil {
		return "", err
	}
	who := webActorOf(c)
	who.Reconfirmed = true
	id, err := webStartUndeleteIn(a, who, jobID, items, dest, verify, run)
	if err != nil {
		return "", err
	}
	snaps := map[int64]bool{}
	paths := make([]string, 0, len(items))
	for _, it := range items {
		snaps[it.SnapshotUnix] = true
		paths = append(paths, archiveBaseOf(it.Archive)+": "+it.Path)
	}
	folders := strings.Join(runFolderPaths(infos), ", ")
	to := dest
	if dest == "" {
		to = "where they were: " + folders
	}
	c.Log(webui.EventUndelete, fmt.Sprintf("Undelete of %d files of Backup Set %s (%s), only in %s", len(items), job.Name, job.ID, folders),
		append([]string{"backup", setBackupID(job), "snapshot", webSnapshotList(snaps), "folders", folders, "from", webPathList(paths), "to", to, "run", id}, webShareFields(a, dest)...)...)
	writeDebugLog(fmt.Sprintf("Web interface: undelete of %d files of %q in %s started by %s from %s", len(items), job.Name, folders, c.Account, c.IP))
	return id, nil
}

// webRollbackInCall is StartRollbackIn from the page: a roll back of the
// folders chosen for it only, always with the password again.
func webRollbackInCall(a *App, c *webui.Caller, args []json.RawMessage) (string, error) {
	var jobID, policy string
	var snapshotUnix int64
	var backupFirst, verify bool
	var confirmRemove int
	var sent RunFolders
	if err := webArgs(args, &jobID, &snapshotUnix, &policy, &backupFirst, &confirmRemove, &verify, &sent); err != nil {
		return "", err
	}
	if err := webAdminOnly(c); err != nil {
		return "", err
	}
	switch policy {
	case rollbackReplace, rollbackMissing, rollbackExact:
	default:
		return "", fmt.Errorf("unknown roll back policy %q", policy)
	}
	job, infos, run, err := webRunFoldersStart(a, c, "rollback", jobID, sent)
	if err != nil {
		return "", err
	}
	if err := c.ConfirmFor(webWhyRunFolders("rollback", infos)); err != nil {
		return "", err
	}
	who := webActorOf(c)
	who.Reconfirmed = true
	id, err := webStartRollbackIn(a, who, jobID, snapshotUnix, policy, backupFirst, confirmRemove, verify, run)
	if err != nil {
		return "", err
	}
	snap := time.Unix(snapshotUnix, 0).UTC().Format("2006-01-02T15:04:05Z")
	folders := strings.Join(runFolderPaths(infos), ", ")
	c.Log(webui.EventRollback, fmt.Sprintf("Roll back of Backup Set %s (%s), only %s", job.Name, job.ID, folders),
		"backup", setBackupID(job), "snapshot", snap, "policy", policy, "backup_first", strconv.FormatBool(backupFirst),
		"folders", folders, "to", folders, "run", id)
	writeDebugLog(fmt.Sprintf("Web interface: roll back of %q to %s in %s started by %s from %s", job.Name, snap, folders, c.Account, c.IP))
	return id, nil
}

// webRollbackRecord opens the roll back record the page names, and makes
// sure it is one of those ListRollbacks lists for its set (the page only
// ever has those).
func webRollbackRecord(a *App, args []json.RawMessage, what string) (string, *rollbackManifest, ScheduledJob, error) {
	var path string
	if err := webArgs(args, &path); err != nil {
		return "", nil, ScheduledJob{}, err
	}
	if err := webActor("").mayRead(path); err != nil {
		return "", nil, ScheduledJob{}, err
	}
	// A record on a share is read with its server's saved login, never as
	// the computer itself.
	release, err := a.holdShares(path)
	if err != nil {
		return "", nil, ScheduledJob{}, err
	}
	defer release()
	m, job, err := a.openRollbackRecord(path, what)
	if err != nil {
		return "", nil, ScheduledJob{}, err
	}
	recs, err := a.listRollbacksFor(webActor(""), job.ID)
	if err != nil {
		return "", nil, ScheduledJob{}, err
	}
	for _, r := range recs {
		if samePath(r.Path, path) {
			return path, m, job, nil
		}
	}
	return "", nil, ScheduledJob{}, fmt.Errorf("%s is not one of the roll backs of Backup Set %q; nothing was %s", path, job.Name, what)
}

// webUndoCall is UndoRollback from the page.
func webUndoCall(a *App, c *webui.Caller, args []json.RawMessage) (string, error) {
	if err := webAdminOnly(c); err != nil {
		return "", err
	}
	path, m, job, err := webRollbackRecord(a, args, "changed")
	if err != nil {
		return "", err
	}
	if err := c.ConfirmFor(webWhyUndo); err != nil {
		return "", err
	}
	msg, err := webUndoRollback(a, webActorOf(c), path)
	if err != nil {
		return "", err
	}
	c.Log(webui.EventRollbackUndo, fmt.Sprintf("Undo of the roll back of Backup Set %s (%s)", job.Name, job.ID),
		"backup", setBackupID(job), "snapshot", m.SnapshotID, "from", strings.Join(m.SafetyRoots, ", "),
		"to", strings.Join(webSetDirs(job), ", "), "record", path, "result", msg)
	writeDebugLog(fmt.Sprintf("Web interface: roll back of %q to %s undone by %s from %s", job.Name, m.SnapshotID, c.Account, c.IP))
	return msg, nil
}

// webDeleteKeptCall is DeleteRollbackCopies from the page.
func webDeleteKeptCall(a *App, c *webui.Caller, args []json.RawMessage) error {
	if err := webAdminOnly(c); err != nil {
		return err
	}
	path, m, job, err := webRollbackRecord(a, args, "deleted")
	if err != nil {
		return err
	}
	if err := c.ConfirmFor(webWhyDeleteKept); err != nil {
		return err
	}
	err = webDeleteKept(a, webActorOf(c), path)
	var kept *keptCopiesWarning
	if errors.As(err, &kept) {
		// Some deleted, some kept: logged, and answered as a warning.
		c.Log(webui.EventRollbackDeleted, fmt.Sprintf("Versions kept by the roll back of Backup Set %s (%s) partly deleted", job.Name, job.ID),
			"backup", setBackupID(job), "snapshot", m.SnapshotID, "record", path, "result", kept.Error())
		return err
	}
	if err != nil {
		return err
	}
	c.Log(webui.EventRollbackDeleted, fmt.Sprintf("Versions kept by the roll back of Backup Set %s (%s) deleted", job.Name, job.ID),
		"backup", setBackupID(job), "snapshot", m.SnapshotID, "deleted", strings.Join(m.SafetyRoots, ", "), "record", path)
	writeDebugLog(fmt.Sprintf("Web interface: versions kept by the roll back of %q to %s deleted by %s from %s", job.Name, m.SnapshotID, c.Account, c.IP))
	return nil
}

// webWalkFolders checks each folder a dry run or split plan from the page
// would walk (checkWebPath), and connects to those on a share with their
// server's saved login for the walk.
func webWalkFolders(a *App, dirs []string) (release func(), err error) {
	for _, d := range dirs {
		if err := webActor("").mayRead(d); err != nil {
			return nil, fmt.Errorf("folder %w", err)
		}
	}
	return a.holdShares(dirs...)
}

// webDryRunCall is DryRunBackupSet from the page.
func webDryRunCall(a *App, args []json.RawMessage) ([]DryRunFolder, error) {
	var job ScheduledJob
	if err := webArgs(args, &job); err != nil {
		return nil, err
	}
	release, err := webWalkFolders(a, job.BackupDirs)
	if err != nil {
		return nil, err
	}
	defer release()
	return webDryRun(a, job)
}

// webSplitPlanCall is CreateBackupSplitPlan from the page.
func webSplitPlanCall(a *App, args []json.RawMessage) ([]map[string]interface{}, error) {
	var dirs, excludes []string
	var backupID string
	if err := webArgs(args, &dirs, &backupID, &excludes); err != nil {
		return nil, err
	}
	release, err := webWalkFolders(a, dirs)
	if err != nil {
		return nil, err
	}
	defer release()
	return webSplitPlan(a, dirs, backupID, excludes)
}

// webShareFields are the access log's fields for a path on a network share:
// the share and the user name of the login used (never its password).
func webShareFields(a *App, path string) []string {
	root, user := a.shareOf(path)
	if root == "" {
		return nil
	}
	return []string{"share", root, "share_login", user}
}

// webShareLoginCall saves a network share login from the page (the folder
// browser offers it for a share whose server has none). The login is tried
// on testPath, a folder on one of the server's shares, before it is saved;
// the password typed again is asked first. The share's password never goes
// back to the page (ListShareLogins has no passwords).
func webShareLoginCall(a *App, c *webui.Caller, args []json.RawMessage) error {
	var server, username, password, testPath string
	if err := webArgs(args, &server, &username, &password, &testPath); err != nil {
		return err
	}
	if err := webAdminGeneral(c); err != nil {
		return err
	}
	server = strings.TrimLeft(strings.TrimSpace(server), `\/`)
	if testPath == "" {
		return errors.New("give a folder on one of the server's shares to try the login on")
	}
	if s, _, ok := splitShare(testPath); !ok || shareKey(s) != shareKey(server) {
		return fmt.Errorf("%s is not on \\\\%s", testPath, server)
	}
	for _, r := range testPath {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("the path %q holds a control character", testPath)
		}
	}
	if err := c.ConfirmFor(webWhyShareLogin); err != nil {
		return err
	}
	if err := webSetShareLogin(a, server, username, password, testPath); err != nil {
		return err
	}
	c.Log(webui.EventShareLogin, "Network share login saved from the folder browser",
		"server", server, "share_login", strings.TrimSpace(username), "tried_on", testPath)
	writeDebugLog(fmt.Sprintf("Web interface: network share login for \\\\%s saved by %s from %s", server, c.Account, c.IP))
	return nil
}

// webServerName names the PBS server for the access log: its name and ID,
// or the ID alone ("" is the default server).
func webServerName(a *App, pbsID string) string {
	if cfg := a.configNow(); cfg != nil {
		if s, err := cfg.GetPBSServer(pbsID); err == nil && s != nil {
			return s.Name + " (" + s.ID + ")"
		}
	}
	if pbsID == "" {
		return "the default server"
	}
	return pbsID
}

// webPathList is the first webLogPathsListed paths and how many more.
func webPathList(paths []string) string {
	if len(paths) <= webLogPathsListed {
		return strings.Join(paths, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(paths[:webLogPathsListed], ", "), len(paths)-webLogPathsListed)
}

// webSnapshotList is the snapshots of an undelete, oldest first.
func webSnapshotList(snaps map[int64]bool) string {
	u := make([]int64, 0, len(snaps))
	for s := range snaps {
		u = append(u, s)
	}
	sort.Slice(u, func(i, j int) bool { return u[i] < u[j] })
	out := make([]string, len(u))
	for i, s := range u {
		out[i] = time.Unix(s, 0).UTC().Format("2006-01-02T15:04:05Z")
	}
	return strings.Join(out, ", ")
}

// webSetDirs is the set's own folders.
func webSetDirs(job ScheduledJob) []string {
	var out []string
	for _, f := range setFoldersOf(job) {
		out = append(out, f.Dir)
	}
	return out
}

// webOverwriteText says what a restore may replace.
func webOverwriteText(files, symlinks, hardlinks bool) string {
	var k []string
	if files {
		k = append(k, "files")
	}
	if symlinks {
		k = append(k, "symbolic links")
	}
	if hardlinks {
		k = append(k, "hard links")
	}
	if len(k) == 0 {
		return "nothing"
	}
	return strings.Join(k, ", ")
}
