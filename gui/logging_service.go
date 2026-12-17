//go:build service
// +build service

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

var (
	backupLogger  *RotatingLogger
	serviceLogger *RotatingLogger
	logDir        string
)

func init() {
	// The -last-input helper runs as the signed-in user (user_input_windows.go)
	// and writes no log: a standard user cannot open the service's, and an
	// administrator would write it alongside the service.
	if isLastInputHelper(os.Args) {
		return
	}
	// Setup log directory for SERVICE
	if testing.Testing() {
		logDir = testLogDir()
	} else if runtime.GOOS == "windows" {
		// The settings folder, C:\ProgramData\<brand>. Asking for it first
		// lets the service take over an earlier install's folder before the
		// log file below creates the new one (serviceStateDir).
		if dir, err := serviceStateDir(); err == nil {
			logDir = dir
		} else {
			logDir = filepath.Join("C:\\ProgramData", folderName())
		}
	} else if runtime.GOOS == "darwin" {
		// /Library/Logs/<brand folder>, where Console lists it (service_names.go).
		logDir = macServiceLogsDir
		// launchd keeps standard error in a file of its own in the same
		// folder, which nothing rotates: the lines go to the log files here
		// only, and standard error keeps what goes wrong outside them.
		echoLogsToStderr = isatty(os.Stderr)
	} else {
		logDir = "/var/log/" + folderNameLower()
		adoptPlainFolder(logDir, []string{"/var/log/proxmoxbackupclient"})
	}
	// #nosec G703 -- ProgramData is a trusted Windows system environment variable
	_ = os.MkdirAll(logDir, 0700)

	// Initialize rotating loggers
	var err error
	backupLogger, err = NewRotatingLogger(
		filepath.Join(logDir, "backup-service.log"),
		MaxLogSize,
		MaxLogFiles,
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to create backup logger: %v\n", err)
	}

	serviceLogger, err = NewRotatingLogger(
		filepath.Join(logDir, "service-service.log"),
		MaxLogSize,
		MaxLogFiles,
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to create service logger: %v\n", err)
	}

	// Compress any per-run or rotated log files left behind by a previous
	// crash/kill so operators get a full, inspectable .gz.
	RecoverOrphanLogs(logDir)
	// Run logs of earlier runs (also those from before the week files) go
	// into their week files, and weeks past those kept are removed. No run
	// has started yet. In the background: the first time there may be
	// hundreds.
	go foldRunLogs(logDir, "")
}

// GetServiceLogPath returns the path to the service log file
func GetServiceLogPath() string {
	return filepath.Join(logDir, "service-service.log")
}

// GetBackupLogPath returns the path to the backup log file
func GetBackupLogPath() string {
	return filepath.Join(logDir, "backup-service.log")
}

// StartBackupRunLog creates a dedicated log file for a backup run. The run
// carries it in its context (withRunLog) and writes to it with runLog, so two
// runs at once each keep their own file. Returns the logger so the caller can
// close/compress it at the end of the run.
// If the backup produces > MaxLogSize bytes of log, the file is rotated internally.
func StartBackupRunLog(backupID string) *RotatingLogger {
	timestamp := time.Now().Format("20060102-150405")
	name := fmt.Sprintf("backup-%s-%s.log", timestamp, sanitizeForFilename(backupID))
	path := filepath.Join(logDir, name)

	logger, err := NewRotatingLogger(path, MaxLogSize, runLogParts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to create per-run backup logger %s: %v\n", path, err)
		return nil
	}
	return logger
}

// EndBackupRunLog closes the per-run backup logger and compresses the log file.
// Safe to call with a nil logger.
func EndBackupRunLog(logger *RotatingLogger) {
	if logger == nil {
		return
	}

	path := logger.path
	forgetDebugRun(logger)
	_ = logger.Close()
	logger.WaitCompressed()

	// Synchronous compression: after a multi-hour backup, an extra second
	// to flush a gzip footer is acceptable, and it guarantees that a
	// service stop/kill right after EndBackupRunLog returns can't leave a
	// truncated .log.gz on disk.
	if err := compressLogFile(path); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to compress backup run log %s: %v\n", path, err)
	}
	// Then into its week's file (log_weekly.go).
	foldRunLogs(filepath.Dir(path), filepath.Base(path))
}

// writeDebugLog writes to service log (scheduler, general operations)
func writeDebugLog(message string) {
	writeLogToLogger(serviceLogger, "SERVICE", message)
}

// writeBackupLog writes to the shared backup log (restores, browsing, and
// anything outside a backup run). A backup run's own lines go to its own file
// through runLog.
func writeBackupLog(message string) {
	writeLogToLogger(backupLogger, "BACKUP", message)
}

func writeLogToLogger(logger *RotatingLogger, prefix string, message string) {
	timestamp := time.Now().Format("2006-01-02 15:04:05")
	logLine := fmt.Sprintf("[%s] [%s] %s\n", prefix, timestamp, message)

	// Fallback to stderr if logger is not initialized
	if logger == nil {
		fmt.Fprint(os.Stderr, logLine)
		return
	}

	// Write to rotating logger
	if err := logger.Write(logLine); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to write log: %v\n", err)
		fmt.Fprint(os.Stderr, logLine)
	}

	// Also write to stderr for console output
	if echoLogsToStderr {
		fmt.Fprint(os.Stderr, logLine)
	}
}

// echoLogsToStderr: every log line is also written to standard error, which
// systemd's journal and the Windows console take. Not under launchd on macOS
// (see init).
var echoLogsToStderr = true

// isatty reports whether f is a terminal (a character device): the service
// run by hand rather than by launchd.
func isatty(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
