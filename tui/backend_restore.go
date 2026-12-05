package tui

// The Restore screen's options (the same as salvanza-cli restore and the
// app's): an extra interface beside Backend, so RestoreFiles stays as it is.
// The screen type-asserts it; a backend without it restores as before.

// restoreWithBackend restores with every option of the Restore screen.
type restoreWithBackend interface {
	RestoreFilesWith(serverID string, s SnapshotInfo, job RestoreJob, progress func(file string)) (RestoreResult, error)
}

func (b *serviceBackend) RestoreFilesWith(serverID string, s SnapshotInfo, job RestoreJob, progress func(file string)) (RestoreResult, error) {
	acc, err := b.access(serverID)
	if err != nil {
		return RestoreResult{}, err
	}
	return restoreFilesWith(acc, s, job, progress)
}
