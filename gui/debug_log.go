package main

// The debug log: the [DEBUG] lines go into a file of their own in the log
// folder (debug-service.log for the service, debug-gui.log for the app), not
// into the run logs or the service log. That keeps them apart in three ways:
//
//   - Size. A backup of a NAS with two million files writes hundreds of MB
//     of lines, one per file. The debug log rotates at 10 MB with
//     debugLogParts compressed parts kept, and each run or restore writes at
//     most debugRunDetailLimit of per-entry lines (then one line that says
//     so). The run logs, kept for a year, stay as they are without debug.
//   - Who reads them. The service hands its logs to any user of the computer
//     (api/public_logs.go); the debug log only to a caller with its token
//     (debugLogKind is left out of the lists, reads and bundles of the
//     others), as the file names and scheduler reasons it holds are more
//     than the normal logs say.
//   - How long they stay. Its files are removed a week after their last
//     line (debugLogKeep), whether debug logging was turned off by hand or
//     by its time: turning it off does not delete what it wrote.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// debugLogParts is how many rotated parts of the debug log are kept
	// (compressed, each about 1 MB of the 10 MB it held).
	debugLogParts = 20
	// debugRunDetailLimit is how much per-entry detail one run or restore
	// writes to the debug log.
	debugRunDetailLimit = 50 << 20
	// debugLogKeep is how long after its last line a debug log file stays.
	debugLogKeep = 7 * 24 * time.Hour
	// debugLogKind is the debug log's kind in the log lists (classifyLog).
	debugLogKind = "debug"
)

// debugLogName is this program's debug log's file name.
func debugLogName() string {
	if serviceBuild {
		return "debug-service.log"
	}
	return "debug-gui.log"
}

// isDebugLogName reports whether a log file name is a debug log's (the
// current file or a rotated part, of either program).
func isDebugLogName(name string) bool {
	return strings.HasPrefix(filepath.Base(name), "debug-") && strings.Contains(name, ".log")
}

var (
	debugLogMu  sync.Mutex
	debugLogger *RotatingLogger
)

// debugLog is the debug log, opened when it is first written to (in the
// log folder of now: a test points logDir elsewhere).
func debugLog() *RotatingLogger {
	debugLogMu.Lock()
	defer debugLogMu.Unlock()
	if logDir == "" {
		return nil
	}
	path := filepath.Join(logDir, debugLogName())
	if debugLogger != nil && debugLogger.path == path {
		return debugLogger
	}
	if debugLogger != nil {
		_ = debugLogger.Close()
		debugLogger = nil
	}
	l, err := NewRotatingLogger(path, MaxLogSize, debugLogParts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to open the debug log: %v\n", err)
		return nil
	}
	debugLogger = l
	return l
}

// closeDebugLog lets go of the debug log's file (debug logging is off).
func closeDebugLog() {
	debugLogMu.Lock()
	defer debugLogMu.Unlock()
	if debugLogger != nil {
		_ = debugLogger.Close()
		debugLogger.WaitCompressed()
		debugLogger = nil
	}
}

// debugBudget is what one run or restore has written of per-entry detail.
type debugBudget struct {
	label   string
	used    atomic.Int64
	stopped atomic.Bool
	since   time.Time
}

type debugBudgetKey struct{}

// withDebugBudget gives ctx a budget of its own, for a restore (a backup's
// is its run's), named label in the debug log.
func withDebugBudget(ctx context.Context, label string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, debugBudgetKey{}, &debugBudget{label: label, since: time.Now()})
}

var (
	// debugRunBudgets are the budgets of the runs, by their log.
	debugRunBudgets sync.Map // *RotatingLogger -> *debugBudget
	// debugOtherBudget is the one of lines of neither (browsing a snapshot),
	// renewed each hour.
	debugOtherMu     sync.Mutex
	debugOtherBudget = &debugBudget{since: time.Now()}
)

// debugBudgetOf is the budget the lines of ctx count against.
func debugBudgetOf(ctx context.Context) *debugBudget {
	if ctx != nil {
		if b, ok := ctx.Value(debugBudgetKey{}).(*debugBudget); ok {
			return b
		}
	}
	if v, ok := runFromCtx(ctx); ok && v.log != nil {
		b, _ := debugRunBudgets.LoadOrStore(v.log, &debugBudget{since: time.Now()})
		return b.(*debugBudget)
	}
	debugOtherMu.Lock()
	defer debugOtherMu.Unlock()
	if time.Since(debugOtherBudget.since) > time.Hour {
		debugOtherBudget = &debugBudget{since: time.Now()}
	}
	return debugOtherBudget
}

// forgetDebugRun drops the budget of a run that has ended (EndBackupRunLog).
func forgetDebugRun(logger *RotatingLogger) {
	if logger != nil {
		debugRunBudgets.Delete(logger)
	}
}

// debugLabel names the run (its log's name, so the debug lines and the run
// log can be put side by side) or the restore ctx belongs to, "" for none.
func debugLabel(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if b, ok := ctx.Value(debugBudgetKey{}).(*debugBudget); ok && b.label != "" {
		return b.label
	}
	if v, ok := runFromCtx(ctx); ok && v.log != nil {
		return strings.TrimSuffix(filepath.Base(v.log.path), ".log")
	}
	return ""
}

var lastDebugPrune atomic.Int64

// pruneDebugLogsHourly runs pruneDebugLogs at most once an hour.
func pruneDebugLogsHourly(now time.Time) {
	last := lastDebugPrune.Load()
	if now.Unix()-last < 3600 || !lastDebugPrune.CompareAndSwap(last, now.Unix()) {
		return
	}
	pruneDebugLogs(logDir, now)
}

// pruneDebugLogs removes the debug log files in dir whose last line is older
// than debugLogKeep, except the one open now.
func pruneDebugLogs(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	debugLogMu.Lock()
	open := ""
	if debugLogger != nil {
		open = debugLogger.path
	}
	debugLogMu.Unlock()
	for _, e := range entries {
		if e.IsDir() || !isDebugLogName(e.Name()) {
			continue
		}
		p := filepath.Join(dir, e.Name())
		info, err := e.Info()
		if err != nil || p == open || now.Sub(info.ModTime()) < debugLogKeep {
			continue
		}
		if err := os.Remove(p); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to remove an old debug log %s: %v\n", p, err)
		}
	}
}
