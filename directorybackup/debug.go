package directorybackup

// -debug: lines marked DEBUG on standard error for a problem report, with
// the protocol's trace (as -verbose). Standard output stays as it is
// without -debug, so a script that reads it is not upset.

import (
	"fmt"
	"os"
	"strings"
	"time"

	"clientcommon"
	"pbscommon"
)

// debugOn is -debug.
var debugOn bool

// debugNotice writes one DEBUG line on standard error (above the bar when
// -progress draws one), and nothing without -debug.
func debugNotice(format string, args ...any) {
	if !debugOn {
		return
	}
	msg := "DEBUG: " + strings.TrimRight(fmt.Sprintf(format, args...), "\r\n")
	if progressBar != nil && progressBar.Active() {
		progressBar.Line("%s", msg)
		return
	}
	fmt.Fprintln(os.Stderr, msg)
}

// debugHeader writes the system and the run's options, never a secret: the
// server's address, user and datastore are already in the normal output.
func debugHeader(cfg *Config) {
	if !debugOn {
		return
	}
	for _, l := range clientcommon.SystemReport("salvanza-cli backup-folder", version, cfg.Dirs()) {
		debugNotice("%s", l)
	}
	debugNotice("Run options: backup id %q, folders %q, stream %q, VSS %v, change detection %q, compression %q, %d exclusion patterns, exclude style %q, all file systems %v, include dev %q, skip lost+found %v, skip nodump %v, read-ahead %d, no mtime %v, encrypted %v, crypt mode %q",
		cfg.BackupID, cfg.Dirs(), cfg.BackupStreamName, cfg.UseVSS, cfg.ChangeDetectionMode, cfg.Compression,
		len(cfg.ExcludeList), cfg.ExcludeStyle, cfg.AllFileSystems, cfg.IncludeDev, cfg.SkipLostAndFound, cfg.SkipNoDump,
		cfg.ReadAhead, cfg.NoMTime, cfg.KeyFile != "" || cfg.KeyFD != nil, cfg.CryptMode)
}

// debugArchive sends the archive's per-file lines to debugNotice, by the
// names the user knows (not a shadow copy's).
func debugArchive(archive *pbscommon.PXARArchive, vssUsed bool, backupdir, originalPath string) {
	if !debugOn {
		return
	}
	archive.OnDebug = func(msg string) {
		if vssUsed {
			msg = strings.ReplaceAll(msg, backupdir, originalPath)
		}
		debugNotice("%s", msg)
	}
	debugNotice("Folder %s: archive %s, file system %s", originalPath, archive.ArchiveName, clientcommon.FileSystemOf(originalPath))
}

// debugStage writes how long a stage took and the chunk counts so far, and
// returns the time for the next stage.
func debugStage(folder, what string, since time.Time, newChunks, reused uint64) time.Time {
	now := time.Now()
	debugNotice("Timing %s: %s took %s; chunks so far: %d new, %d reused", folder, what, now.Sub(since).Round(time.Millisecond), newChunks, reused)
	return now
}
