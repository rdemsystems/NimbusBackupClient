//go:build !windows

package pbscommon

import (
	"os"
	"time"
)

// Only Windows gives files a second, short name.

func (pr *restoreNames) shortNameInWay(string, string) string { return "" }

func isShortNameOfAnother(string) bool { return false }

func (pr *restoreNames) putInPlace(tmp, osp, _ string, _ bool) error { return replaceFile(tmp, osp) }

// timeBeforePlacing: see restore_shortname_windows.go.
func (pr *PXARReader) timeBeforePlacing(bool, string, PXARTreeEntry) bool { return false }

func (pr *PXARReader) setFileTime(osp string, e PXARTreeEntry) []string {
	if !pr.keepNewTimes && (e.ModTimeSet || e.ModTime != 0) { // 0 from the archive = 1970-01-01; negative = pre-1970
		t := time.Unix(e.ModTime, int64(e.ModNanos))
		_ = os.Chtimes(osp, t, t)
	}
	return nil
}
