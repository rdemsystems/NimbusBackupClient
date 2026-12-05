package directorybackup

import (
	"fmt"
	"os"
	"strings"

	"clientcommon"
	"pbscommon"
)

// dryRun is -dry-run: it walks each folder with the run's settings, as the
// backup would (pbscommon's PXARArchive.Survey), and says what would be
// backed up and what would be left out, without connecting to the server
// or uploading anything. The official client's --dry-run only names the
// archives it would upload; this one walks the folders too. It returns the
// exit code: 0, or 1 when a folder cannot be walked.
func dryRun(cfg *Config) int {
	code := 0
	split := pbscommon.SplitArchiveMode(cfg.ChangeDetectionMode)
	archiveName := "backup.pxar.didx"
	if split {
		archiveName = "backup.mpxar.didx (with backup.ppxar.didx)"
	}
	for _, dir := range cfg.Dirs() {
		archive := &pbscommon.PXARArchive{
			ExcludeList: cfg.ExcludeList,
			ExcludeRoot: dir,
			Split:       split,
			OnNotice:    func(msg string) { fmt.Println(msg) },
		}
		if err := cfg.Walk().Apply(archive); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", dir, err)
			code = 1
			continue
		}
		sum, err := archive.Survey(dir, nil)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", dir, err)
			code = 1
			continue
		}
		fmt.Printf("Would back up folder %s as %s: %d files, %d folders, %s\n",
			dir, archiveName, sum.Files, sum.Folders, clientcommon.FormatBytes(sum.Bytes))
		for _, s := range sum.Skipped {
			fmt.Printf("  Not backed up: %s\n", s)
		}
		if len(sum.Excluded) > 0 {
			fmt.Printf("  Left out by the exclusion settings (%d):\n", len(sum.Excluded))
			for _, e := range sum.Excluded {
				fmt.Printf("    %s\n", e)
			}
		}
	}
	if name := strings.TrimSpace(cfg.BackupStreamName); name != "" && len(cfg.Dirs()) == 0 {
		if !strings.HasSuffix(name, ".didx") {
			name += ".didx"
		}
		fmt.Printf("Would back up standard input as %s\n", name)
	}
	fmt.Println("Dry run: nothing was uploaded.")
	return code
}
