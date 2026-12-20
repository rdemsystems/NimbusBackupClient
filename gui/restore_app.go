package main

// The Restore page's calls: listing a server's snapshots and what is in
// one, searching them, and the restore itself. Built in the app and in the
// service, so the service's web page runs the same code as the app's
// window; the events go to whichever shows them (emitEvent).

import (
	"fmt"
	"runtime/debug"
	"sync"
	"time"

	"pbscommon"
	"security"
)

// ListSnapshots lists available snapshots on a PBS server, optionally filtered
// by backup ID (partial match supports split backups).
//
// pbsID selects the PBS server. Empty means "use the default server", kept
// for backward compatibility with the legacy single-PBS UI.
func (a *App) ListSnapshots(pbsID, backupID string) ([]map[string]interface{}, error) {
	writeDebugLog(fmt.Sprintf("ListSnapshots(pbs=%s, backupID=%s)", pbsID, backupID))

	cfg, err := a.resolvePBS(pbsID)
	if err != nil {
		return nil, err
	}

	snaps, err := ListSnapshotsInline(cfg.BaseURL, cfg.AuthID, cfg.Secret, cfg.Ticket, cfg.CSRFToken,
		cfg.Datastore, cfg.Namespace, cfg.CertFingerprint, backupID)
	if err != nil {
		writeDebugLog(fmt.Sprintf("ListSnapshotsInline failed: %v", err))
		return nil, fmt.Errorf("failed to list snapshots: %v", err)
	}

	result := make([]map[string]interface{}, 0, len(snaps))
	for _, s := range snaps {
		result = append(result, map[string]interface{}{
			"id":          s.BackupTime.UTC().Format("2006-01-02T15:04:05Z"),
			"backup_id":   s.BackupID,
			"backup_type": s.BackupType,
			"time":        s.BackupTime.Format("2006-01-02 15:04:05"),
			"unix":        s.BackupTime.Unix(),
			"files":       s.Files,
			"size":        s.Size,
			"owner":       s.Owner,
			"protected":   s.Protected,
		})
	}
	writeDebugLog(fmt.Sprintf("Returning %d snapshots", len(result)))
	return result, nil
}

// ListSnapshotContents downloads a snapshot's PXAR archive and returns its
// flat tree of entries. The frontend turns this into a navigable view so the
// user can pick individual files or directories before restoring.
//
// snapshotUnix is the snapshot's backup-time as Unix seconds (the `unix` field
// returned by ListSnapshots). Set forceRefresh to bypass the local listing
// cache: useful for a manual "Reload" action.
func (a *App) ListSnapshotContents(pbsID, backupID string, snapshotUnix int64, forceRefresh bool) ([]SnapshotEntry, error) {
	writeDebugLog(fmt.Sprintf("ListSnapshotContents(pbs=%s, backupID=%s, unix=%d, force=%v)",
		pbsID, backupID, snapshotUnix, forceRefresh))

	cfg, err := a.resolveRestorePBS(pbsID)
	if err != nil {
		return nil, err
	}
	if backupID == "" {
		return nil, fmt.Errorf("backup ID required")
	}

	opts := RestoreOptions{
		BaseURL:         cfg.BaseURL,
		AuthID:          cfg.AuthID,
		Secret:          cfg.Secret,
		Ticket:          cfg.Ticket,
		CSRFToken:       cfg.CSRFToken,
		Datastore:       cfg.Datastore,
		Namespace:       cfg.Namespace,
		CertFingerprint: cfg.CertFingerprint,
		BackupID:        backupID,
		SnapshotTime:    time.Unix(snapshotUnix, 0),
		Crypt:           cfg.Crypt,
	}
	return ListSnapshotContentsInline(opts, "", forceRefresh)
}

// GetSnapshotMeta returns the `.proxmox_backup_client_meta.json` sidecar from a
// snapshot. Returns nil (not an error) when the snapshot predates the sidecar
// The frontend should fall back to a generic banner in that case.
//
// Cheap when the snapshot has already been listed: the meta is bundled in the
// same restore-cache envelope as the entries.
func (a *App) GetSnapshotMeta(pbsID, backupID string, snapshotUnix int64) (*BackupMeta, error) {
	writeDebugLog(fmt.Sprintf("GetSnapshotMeta(pbs=%s, backupID=%s, unix=%d)",
		pbsID, backupID, snapshotUnix))

	cfg, err := a.resolveRestorePBS(pbsID)
	if err != nil {
		return nil, err
	}
	if backupID == "" {
		return nil, fmt.Errorf("backup ID required")
	}

	opts := RestoreOptions{
		BaseURL:         cfg.BaseURL,
		AuthID:          cfg.AuthID,
		Secret:          cfg.Secret,
		Ticket:          cfg.Ticket,
		CSRFToken:       cfg.CSRFToken,
		Datastore:       cfg.Datastore,
		Namespace:       cfg.Namespace,
		CertFingerprint: cfg.CertFingerprint,
		BackupID:        backupID,
		SnapshotTime:    time.Unix(snapshotUnix, 0),
		Crypt:           cfg.Crypt,
	}
	return ReadSnapshotMetaInline(opts, false)
}

// RestoreSnapshot extracts a snapshot (or selected files) according to mode.
//
//   - mode "original": restore in-place to the path captured in the snapshot's
//     .proxmox_backup_client_meta.json sidecar. destPath is ignored. Cross-host
//     attempts are refused unless allowCrossHost is true.
//   - mode "alternate_abs" (or empty): write to destPath, preserving the full
//     archive directory layout below it.
//   - mode "alternate_flat": write to destPath stripping the longest common
//     prefix of the selection: useful for restoring a single file as
//     destPath/<basename>.
//
// includePaths uses archive-style paths (forward slash). When empty the entire
// snapshot is restored. restoreACLs (NTFS ACLs/attributes on Windows, POSIX
// ACLs/xattrs on Linux), restoreADS (alternate data streams and NTFS extended
// attributes, Windows) and timestamps all take effect.
//
// Progress is streamed to the frontend via the "restore:progress" event;
// completion via "restore:complete".
func (a *App) RestoreSnapshot(pbsID, backupID, snapshotID, destPath, mode string,
	includePaths []string, allowCrossHost, restoreACLs, restoreADS, restoreTimestamps, overwrite, verifyAfterRestore bool) error {
	_, err := a.startRestore(appActor, pbsID, backupID, snapshotID, destPath, mode, includePaths, allowCrossHost,
		restoreACLs, restoreADS, restoreTimestamps, overwrite, verifyAfterRestore, nil, restoreOwnerSource{})
	return err
}

// startRestore is RestoreSnapshot, and RestoreSnapshotWith (restore_choices.go)
// with the finer options in choices (nil: the switches as they are) and the
// owner map from owners (restore_owner.go), for who (actor.go). It returns
// the run's id, for CancelRestoreRun (restore_runs.go).
func (a *App) startRestore(who actor, pbsID, backupID, snapshotID, destPath, mode string,
	includePaths []string, allowCrossHost, restoreACLs, restoreADS, restoreTimestamps, overwrite, verifyAfterRestore bool,
	choices *pbscommon.RestoreChoices, owners restoreOwnerSource) (string, error) {
	writeDebugLog(fmt.Sprintf("RestoreSnapshot(pbs=%s, backupID=%s, snap=%s, mode=%s, dest=%s, includes=%d, crossHost=%v, acl=%v, ads=%v, ts=%v, overwrite=%v, verify=%v)",
		pbsID, backupID, snapshotID, mode, destPath, len(includePaths), allowCrossHost, restoreACLs, restoreADS, restoreTimestamps, overwrite, verifyAfterRestore))

	cfg, err := a.resolveRestorePBS(pbsID)
	if err != nil {
		return "", err
	}
	if backupID == "" {
		return "", fmt.Errorf("backup ID required")
	}
	if snapshotID == "" {
		return "", fmt.Errorf("snapshot ID required")
	}

	restoreMode := RestoreMode(mode)
	if restoreMode == "" {
		restoreMode = RestoreModeAlternateAbs
	}

	// Destination is only required + validated for alternate modes. In-place
	// derives the target from the backup metadata sidecar.
	if restoreMode != RestoreModeOriginal {
		if destPath == "" {
			return "", fmt.Errorf("destination path required")
		}
		if err := security.ValidatePath(destPath); err != nil {
			return "", fmt.Errorf("invalid destination path: %w", err)
		}
	}

	timestamp, err := time.Parse("2006-01-02T15:04:05Z", snapshotID)
	if err != nil {
		return "", fmt.Errorf("invalid snapshot ID: %v", err)
	}

	// Reused both for the progress card's own title (so it's clear WHICH
	// restore is running when this card is the only one on screen) and for
	// the queued-behind-this-one message another operation would show.
	restoreLabel := fmt.Sprintf("Restore of %s @ %s", backupID, snapshotID)

	// The run Stop cancels, registered now, before it waits for its turn, so
	// Stop on its card reaches it while it waits too (restore_runs.go).
	run, runCtx := newRestoreRun()

	emit := func(percent float64, message string) {
		markRestoreProgress()
		if a.ctx == nil {
			return
		}
		a.emitEvent("restore:progress", map[string]interface{}{
			"percent": percent,
			"message": message,
			"name":    restoreLabel,
			"run":     run.id,
		})
	}

	opts := RestoreOptions{
		BaseURL:            cfg.BaseURL,
		AuthID:             cfg.AuthID,
		Secret:             cfg.Secret,
		Ticket:             cfg.Ticket,
		CSRFToken:          cfg.CSRFToken,
		Datastore:          cfg.Datastore,
		Namespace:          cfg.Namespace,
		CertFingerprint:    cfg.CertFingerprint,
		BackupID:           backupID,
		SnapshotTime:       timestamp,
		DestPath:           destPath,
		Mode:               restoreMode,
		AllowCrossHost:     allowCrossHost,
		IncludePaths:       includePaths,
		Overwrite:          overwrite,
		RestoreACLs:        restoreACLs,
		SkipStreams:        !restoreADS,
		KeepNewTimes:       !restoreTimestamps,
		Crypt:              cfg.Crypt,
		OnProgress:         emit,
		ParallelExtraction: a.config.ParallelRestore,
		VerifyAfterRestore: verifyAfterRestore,
		OwnerMap:           owners.ownerMap(), // restore_owner.go
	}
	restoreChoicesInto(&opts, choices)
	// From the web page, a link or junction met below the checked folders is
	// followed only where a path typed there may lead (actor.linkGuard).
	opts.LinkGuard = who.linkGuard()
	// From the web page nothing is made in the service's own folders
	// (actor.placeGuard).
	opts.PlaceGuard = who.placeGuard()
	// In place: each folder the snapshot's metadata names is checked, from
	// the web page, as a folder typed there would be (checkWebPath: a network
	// share only on a server with a saved login), and a share is connected
	// with its saved login for the restore, before anything is written.
	// They are let go when the restore ends (targets.release).
	var targets restoreTargets
	if restoreMode == RestoreModeOriginal {
		opts.TargetRoot = func(root string) error { return targets.add(a, who, runCtx, root) }
	}
	var fileEmitMu sync.Mutex
	var lastFileEmit time.Time
	opts.OnFile = func(path string) {
		fileEmitMu.Lock()
		if time.Since(lastFileEmit) < 200*time.Millisecond {
			fileEmitMu.Unlock()
			return
		}
		lastFileEmit = time.Now()
		fileEmitMu.Unlock()
		if a.ctx == nil {
			return
		}
		a.emitEvent("restore:file", map[string]interface{}{"path": path})
	}
	opts.OnStage = func(stage, detail string) {
		markRestoreProgress()
		if a.ctx == nil {
			return
		}
		a.emitEvent("restore:stage", map[string]interface{}{
			"stage":  stage,
			"detail": detail,
		})
	}

	// Structured live stats for the GUI's restore transfer-rate display,
	// mirroring the backup side's OnStats/"backup:stats" pair above.
	opts.OnStats = func(stats *RestoreProgressStats) {
		markRestoreProgress()
		if a.ctx == nil {
			return
		}
		a.emitEvent("restore:stats", restoreStatsEvent(stats))
	}

	// Queues behind any backup/restore already running in this process (see
	// operation_queue.go). markRestoreStarted (and the stall watchdog's clock)
	// only start once this restore actually begins, not while it's waiting
	// its turn: a long queue wait is expected, not a stall.
	var restoredFiles int
	var restoredBytes int64
	opts.OnSummary = func(files, dirs int, bytes int64) {
		restoredFiles, restoredBytes = files, bytes
	}
	var verifiedFiles int
	var verifyFailures []string
	opts.OnVerifySummary = func(verified int, failures []string) {
		verifiedFiles, verifyFailures = verified, failures
	}

	opts.Ctx = runCtx
	go func() {
		defer run.done()
		restoreStart := time.Now()
		// One restore at a time, and never beside a backup of the same group.
		// Stop while it waits ends the wait: the restore is then stopped.
		h, err := acquireOperation(runCtx, opRequest{name: restoreLabel, kind: opRestore,
			group: opGroupKey(cfg.BaseURL, cfg.Datastore, cfg.Namespace, "host", backupID)}, func(waitingFor string) {
			emit(0.01, queuedMessage(restoreLabel, waitingFor))
		})
		defer func() {
			h.Release()
			a.refreshRunningTooltip()
		}()
		if err == nil {
			run.start()
			a.UpdateTrayTooltip(fmt.Sprintf("Restoring: %s", restoreLabel))
			markRestoreStarted()
			defer markRestoreDone()
			restoreStart = time.Now()
			// A restore can fail in surprising ways (corrupt archive, disk
			// full). Recover so a panic surfaces as an error in the UI
			// instead of taking the whole GUI process down.
			func() {
				defer func() {
					if r := recover(); r != nil {
						err = fmt.Errorf("restore panic: %v", r)
						writeDebugLog(fmt.Sprintf("CRITICAL: restore panic: %v\n%s", r, debug.Stack()))
					}
				}()
				// A destination on a network share: connected with its
				// server's saved login for this restore (share_logins.go).
				if restoreMode != RestoreModeOriginal {
					release, serr := a.holdSharesCtx(runCtx, destPath)
					if serr != nil {
						err = serr
						return
					}
					defer release()
				}
				defer targets.release()
				err = RestoreSnapshotInline(opts)
				if restoreMode != RestoreModeOriginal {
					err = shareIOError(destPath, err)
				} else {
					err = targets.ioError(err)
				}
			}()
		}
		// Completed, with details left out: amber, not green.
		warn := restoreWarningsOf(err)
		if warn != nil {
			err = nil
		}
		success := err == nil
		stopped := stoppedByUser(opts.Ctx, err)
		msg := "Restore completed"
		msgKey := MsgRestoreCompleted
		var msgP msgParams
		switch {
		case warn != nil:
			writeDebugLog("Restore: " + warn.Message("Restore"))
			msgKey = ""
			msg = warn.Message("Restore")
		case stopped:
			writeDebugLog(fmt.Sprintf("Restore stopped by the user: %v", err))
			msgKey = MsgRestoreStopped
			msg = restoreStoppedMsg
		case err != nil:
			writeDebugLog(fmt.Sprintf("Restore failed: %v", err))
			msgKey = MsgRestoreFailed
			msgP = msgParams{"error": err.Error()}
			msg = fmt.Sprintf("Restore failed: %s", err.Error())
		}
		restoreLevel, histStatus := stoppedRunOutcome(success, stopped)
		if warn != nil {
			restoreLevel, histStatus = "warning", "warning"
		}
		LogMessage("Restore", restoreLevel, msg, "", msgKey, msgP)
		if verifyAfterRestore {
			if len(verifyFailures) > 0 {
				LogMessage("Restore", "error", fmt.Sprintf("Verification: %d restored file(s) do NOT match the snapshot (%d matched)", len(verifyFailures), verifiedFiles), "", "", nil)
				for i, f := range verifyFailures {
					if i >= 20 {
						LogMessage("Restore", "error", fmt.Sprintf("... and %d more (see the backup log)", len(verifyFailures)-i), "", "", nil)
						break
					}
					LogMessage("Restore", "error", "Verify failed: "+f, "", "", nil)
				}
			} else if success {
				LogMessage("Restore", "info", fmt.Sprintf("Verification: all %d restored files match the snapshot", verifiedFiles), "", "", nil)
			}
		}

		// Record the run on the Reports tab (written before restore:complete
		// so the page's refresh on that event already sees it).
		histDest := destPath
		if restoreMode == RestoreModeOriginal {
			histDest = "(original location)"
		}
		histPaths := includePaths
		if len(histPaths) > 50 {
			histPaths = histPaths[:50]
		}
		if herr := a.appendJobHistory(JobHistory{
			ID:                  fmt.Sprintf("restore-%d", restoreStart.UnixNano()),
			Name:                restoreLabel,
			NameKey:             "reportNameRestore",
			NameParams:          msgParams{"id": backupID, "snapshot": snapshotID},
			Timestamp:           time.Now().Format(time.RFC3339),
			Status:              histStatus,
			Message:             msg,
			MessageKey:          msgKey,
			MessageParams:       msgP,
			BackupID:            backupID,
			Kind:                "restore",
			RestoreSnapshot:     snapshotID,
			RestoreDest:         histDest,
			RestorePaths:        histPaths,
			RestoreFiles:        restoredFiles,
			RestoreBytes:        restoredBytes,
			RestoreVerified:     verifiedFiles,
			RestoreVerifyFailed: len(verifyFailures),
			RestoreVerifyRan:    verifyAfterRestore && (success || len(verifyFailures) > 0),
			DurationSec:         int(time.Since(restoreStart).Seconds()),
		}); herr != nil {
			writeDebugLog(fmt.Sprintf("Restore: failed to record Reports history: %v", herr))
		}

		if a.ctx != nil {
			a.emitEvent("restore:complete", map[string]interface{}{
				"success":        success,
				"warnings":       warn != nil,
				"stopped":        stopped,
				"message":        msg,
				"message_key":    msgKey,
				"message_params": msgP,
				"verify_ran":     verifyAfterRestore,
				"verified":       verifiedFiles,
				"verify_failed":  len(verifyFailures),
				"run":            run.id,
			})
		}

		if warn != nil {
			a.ShowToastNotification("Restore Completed With Warnings", fmt.Sprintf("%s: %s", restoreLabel, msg), false)
		} else if success {
			toastBody := restoreLabel
			if verifyAfterRestore {
				toastBody = fmt.Sprintf("%s (%d files verified)", restoreLabel, verifiedFiles)
			}
			a.ShowToastNotification("Restore Complete", toastBody, false)
		} else if stopped {
			a.ShowToastNotification("Restore Stopped", fmt.Sprintf("%s: %s", restoreLabel, msg), false)
		} else {
			a.ShowToastNotification("Restore Failed", fmt.Sprintf("%s: %s", restoreLabel, msg), true)
		}
		a.RefreshIdleTooltip()
	}()
	return run.id, nil
}

// SearchFiles scans every backup-id matching hostPrefix over the given period
// for entries matching query, and returns the matches. mode is one of "name"
// (substring on file name), "regex", or "path" (substring on full path).
//
// fromUnix/toUnix bound the snapshot period in Unix seconds; pass 0 for an
// open end. When assembleMissing is true, snapshots not already in the local
// listing cache are downloaded + assembled (slow, needs temp space); otherwise
// only cached snapshots are searched. Progress is streamed via "search:progress".
func (a *App) SearchFiles(pbsID, hostPrefix, query, mode string, fromUnix, toUnix int64, assembleMissing bool) (*SearchResult, error) {
	writeDebugLog(fmt.Sprintf("SearchFiles(pbs=%s, prefix=%s, query=%q, mode=%s, from=%d, to=%d, assemble=%v)",
		pbsID, hostPrefix, query, mode, fromUnix, toUnix, assembleMissing))

	cfg, err := a.resolveRestorePBS(pbsID)
	if err != nil {
		return nil, err
	}

	var from, to time.Time
	if fromUnix > 0 {
		from = time.Unix(fromUnix, 0)
	}
	if toUnix > 0 {
		to = time.Unix(toUnix, 0)
	}

	emit := func(percent float64, message string) {
		if a.ctx == nil {
			return
		}
		a.emitEvent("search:progress", map[string]interface{}{
			"percent": percent,
			"message": message,
		})
	}

	opts := SearchOptions{
		BaseURL:         cfg.BaseURL,
		AuthID:          cfg.AuthID,
		Secret:          cfg.Secret,
		Ticket:          cfg.Ticket,
		CSRFToken:       cfg.CSRFToken,
		Datastore:       cfg.Datastore,
		Namespace:       cfg.Namespace,
		CertFingerprint: cfg.CertFingerprint,
		HostPrefix:      hostPrefix,
		Query:           query,
		Mode:            SearchMatchMode(mode),
		From:            from,
		To:              to,
		AssembleMissing: assembleMissing,
		Crypt:           cfg.Crypt,
		OnProgress:      emit,
	}
	return SearchFilesInline(opts)
}

// CancelSearch asks an in-flight SearchFiles to stop at the next snapshot
// boundary. The call returning does not mean the search has stopped yet: the
// search returns its partial result with Cancelled=true.
func (a *App) CancelSearch() {
	writeDebugLog("CancelSearch requested")
	CancelFileSearch()
}
