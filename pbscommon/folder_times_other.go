//go:build !windows

package pbscommon

import (
	"errors"
	"time"
)

// setFolderTimes is Windows only (ApplyFolderTimesLast does nothing elsewhere).
func setFolderTimes(string, time.Time, int64, int64) error {
	return errors.New("not supported on this system")
}
