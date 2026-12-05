//go:build !service

package main

// RestoreSnapshotWith starts a restore with every option salvanza-cli
// restore has (RestoreSnapshot's switches, each detail on its own, and
// the overwrite choice by kind). Progress and the end come as events, as
// with RestoreSnapshot (main.go, which the service build leaves out too).
func (a *App) RestoreSnapshotWith(req RestoreRequest) error {
	c := req.Choices
	return a.startRestore(req.PBSID, req.BackupID, req.SnapshotID, req.DestPath, req.Mode, req.IncludePaths,
		req.AllowCrossHost, false, false, false, false, req.Verify, &c)
}
