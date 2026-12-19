package main

// RestoreSnapshotWith starts a restore with every option salvanza-cli
// restore has (RestoreSnapshot's switches, each detail on its own, and
// the overwrite choice by kind). Progress and the end come as events, as
// with RestoreSnapshot (restore_app.go). The app's window and the service's
// web page both call it.
func (a *App) RestoreSnapshotWith(req RestoreRequest) error {
	return a.restoreFor(appActor, req)
}

// restoreFor is RestoreSnapshotWith for who: the app's own user, or the
// account signed in to the web page (actor.go).
func (a *App) restoreFor(who actor, req RestoreRequest) error {
	if req.Mode != string(RestoreModeOriginal) && req.DestPath != "" {
		if err := who.mayWrite(req.DestPath); err != nil {
			return err
		}
	}
	c := req.Choices
	return a.startRestore(req.PBSID, req.BackupID, req.SnapshotID, req.DestPath, req.Mode, req.IncludePaths,
		req.AllowCrossHost, false, false, false, false, req.Verify, &c)
}
