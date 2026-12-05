package tui

import (
	"fmt"
	"time"
)

// RestoreFilesWith in the demo: no server, files are only pretended. An
// in-place restore of the demo backups goes back to a made-up folder.
func (d *demoBackend) RestoreFilesWith(serverID string, s SnapshotInfo, job RestoreJob, progress func(file string)) (RestoreResult, error) {
	var res RestoreResult
	if s.Encrypted && job.Passphrase != demoPassphrase {
		return res, ErrNeedPassphrase
	}
	dest := job.Dest
	if job.InPlace {
		if s.BackupID == "DESKTOP-01-photos" && !job.AllowCrossHost {
			return res, fmt.Errorf("%w: the backup is from LAPTOP-02, this computer is DESKTOP-01", ErrOtherHost)
		}
		dest = `C:\Users\demo\Documents`
	}
	res.Targets = []string{dest}
	n := len(job.Includes)
	if n == 0 {
		n = 9
	}
	for i := 0; i < n; i++ {
		if progress != nil {
			progress(fmt.Sprintf("%s/file-%02d", dest, i))
		}
		time.Sleep(60 * time.Millisecond)
	}
	res.Files = n
	if !job.Choices.Overwrite.Any() && !job.InPlace {
		res.Kept = 1
		res.Files--
	}
	if job.Verify {
		res.Verified = res.Files
	}
	return res, nil
}
