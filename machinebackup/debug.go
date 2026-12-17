package machinebackup

// -debug: lines marked DEBUG on standard error for a problem report, with
// the protocol's trace (as -verbose). Standard output stays as it is.

import (
	"fmt"
	"os"
	"strings"

	"clientcommon"
	"machinebackuplib"
)

// debugOn is -debug.
var debugOn bool

// debugLine writes one DEBUG line on standard error (above the bar when
// -progress draws one), and nothing without -debug.
func debugLine(bar *clientcommon.Progress, format string, args ...any) {
	if !debugOn {
		return
	}
	msg := "DEBUG: " + strings.TrimRight(fmt.Sprintf(format, args...), "\r\n")
	if bar != nil && bar.Active() {
		bar.Line("%s", msg)
		return
	}
	fmt.Fprintln(os.Stderr, msg)
}

// debugHeader writes the system and the run's options, never a secret.
func debugHeader(cfg *machinebackuplib.Config, bar *clientcommon.Progress) {
	if !debugOn {
		return
	}
	for _, l := range clientcommon.SystemReport("salvanza-cli backup-disk", version, nil) {
		debugLine(bar, "%s", l)
	}
	skips := 0
	for _, s := range cfg.SkipPartitions {
		skips += len(s)
	}
	debugLine(bar, "Run options: backup id %q, type %q, disks %q, %d partitions left out, live read %v, read free space %v, compression %q, encrypted %v",
		cfg.BackupID, cfg.BackupType, cfg.BackupDevices, skips, cfg.LiveRead, cfg.ReadFreeSpace, cfg.CompressionLevel, cfg.Crypt != nil)
}
