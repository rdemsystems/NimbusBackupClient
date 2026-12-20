package main

// RestoreSnapshotWith starts a restore with every option salvanza-cli
// restore has (RestoreSnapshot's switches, each detail on its own, and
// the overwrite choice by kind). Progress and the end come as events, as
// with RestoreSnapshot (restore_app.go). The app's window and the service's
// web page both call it. It returns the run's id: Stop on the restore's card
// passes it to CancelRestoreRun (restore_runs.go).
func (a *App) RestoreSnapshotWith(req RestoreRequest) (string, error) {
	return a.restoreFor(appActor, req)
}

// restoreFor is RestoreSnapshotWith for who: the app's own user, or the
// account signed in to the web page (actor.go).
func (a *App) restoreFor(who actor, req RestoreRequest) (string, error) {
	if err := who.mayChange(); err != nil {
		return "", err
	}
	if req.Mode != string(RestoreModeOriginal) && req.DestPath != "" {
		if err := who.mayWrite(req.DestPath); err != nil {
			return "", err
		}
	}
	owners, err := restoreOwnersFor(who, req)
	if err != nil {
		return "", err
	}
	c := req.Choices
	return a.startRestore(who, req.PBSID, req.BackupID, req.SnapshotID, req.DestPath, req.Mode, req.IncludePaths,
		req.AllowCrossHost, false, false, false, false, req.Verify, &c, owners)
}

// restoreOwnersFor is where the owner map of req comes from: the request's
// own fields, and for the web page always those (none: as recorded), never
// the map pending from SetRestoreOwnerMap, which another person's call could
// have set.
func restoreOwnersFor(who actor, req RestoreRequest) (restoreOwnerSource, error) {
	if req.Owners == nil && !who.Web {
		return restoreOwnerSource{}, nil
	}
	var o RestoreOwners
	if req.Owners != nil {
		o = *req.Owners
	}
	m, err := parseRestoreOwners(o)
	if err != nil {
		return restoreOwnerSource{}, err
	}
	return restoreOwnerSource{own: true, m: m}, nil
}
