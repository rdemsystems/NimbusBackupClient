package directorybackup

// Progress display of a folder backup (-progress): the bar is drawn from
// clientcommon (the FastCopy one), with the folder walked once beforehand to
// count its files and bytes. Standard input has no size to count, so its bar
// is indeterminate.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"clientcommon"
	"pbscommon"
)

// progressBar is the -progress bar of this run, or nil. Backup jobs run one at
// a time in a process, and a run with several folders draws them one after the
// other, so a run-wide value is enough.
var progressBar *clientcommon.Progress

// notice prints an informational line. With the bar on it goes above the box,
// where it does not push the bar down the screen.
func notice(format string, args ...any) {
	msg := strings.TrimRight(fmt.Sprintf(format, args...), "\r\n")
	if progressBar != nil && progressBar.Active() {
		progressBar.Line("%s", msg)
		return
	}
	fmt.Println(msg)
}

// chunkNotice is the per-chunk trace (New chunk[...], Reuse chunk[...]). It is
// left out while the bar is on: it is one line every 4 MiB at most, and the
// bar shows the same progress.
func chunkNotice(format string, args ...any) {
	if progressBar == nil {
		fmt.Printf(format, args...)
	}
}

// countBackupEntries walks root with archive's walk settings, as the archive
// writer will (PXARArchive.Survey), and counts the entries WriteFile will see
// and the bytes of the regular files, leaving out what the writer leaves
// out: system files and folders, the exclusion patterns, .pxarexclude files,
// other file systems. A link or special file is one entry with no content
// bytes. Walk errors only shorten the count; the backup itself will report
// them.
func countBackupEntries(archive *pbscommon.PXARArchive, root string) (files int, bytes int64) {
	if progressBar != nil {
		progressBar.BeginScan("counting files")
	}
	sum, _ := archive.Survey(root, func(path string, info os.FileInfo) {
		if progressBar != nil && !info.IsDir() {
			progressBar.ScanStep(path)
		}
	})
	return sum.Files, sum.Bytes
}

// progressPath shows a walked path as the user named the folder, also when
// the walk is of a shadow copy.
func progressPath(readRoot, logicalRoot, path string) string {
	rel, err := filepath.Rel(readRoot, path)
	if err != nil || rel == "." {
		return logicalRoot
	}
	return filepath.Join(logicalRoot, rel)
}
