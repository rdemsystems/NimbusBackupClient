//go:build unix

package pbscommon

import (
	"os"
	"syscall"
)

// diskUsage is the space a file takes on disk, from its block count.
func diskUsage(st os.FileInfo) (int64, bool) {
	s, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int64(s.Blocks) * 512, true
}
