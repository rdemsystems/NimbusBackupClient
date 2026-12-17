//go:build !service && (linux || windows)

package main

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pbscommon"
)

// A backup and a restore against the test PBS with debug logging on, with an
// encryption key: the logs have the header, the per-file decisions, the
// protocol trace and the restore's details, and none of the token's secret,
// the key, or a password. Opt in with PBS_DEBUG_LIVE=1 and the PBS_LIVE_
// variables (livetest_server_test.go).
func TestDebugLoggingLive(t *testing.T) {
	if os.Getenv("PBS_DEBUG_LIVE") == "" {
		t.Skip("set PBS_DEBUG_LIVE=1")
	}
	liveServer(t)
	withLogFolder(t)
	env := debugEnv.Swap(true)
	t.Cleanup(func() { debugEnv.Store(env) })

	key, err := pbscommon.GenerateEncryptionKey()
	if err != nil {
		t.Fatal(err)
	}
	crypt, err := pbscommon.NewCryptConfig(key)
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	src := filepath.Join(base, "src")
	e2eWriteBytes(t, filepath.Join(src, "e2e-marker.txt"), []byte("marker"))
	e2eWriteBytes(t, filepath.Join(src, "docs", "a.txt"), []byte("hello"))
	e2eWriteBytes(t, filepath.Join(src, "docs", "skip.tmp"), []byte("left out"))
	e2eWriteRandom(t, filepath.Join(src, "big.bin"), 3<<20)

	id := fmt.Sprintf("debuglog-test-%d", time.Now().Unix())
	t.Cleanup(func() { forgetLiveGroup(t, id) })
	var rs *BackupStatus
	err = RunBackupInline(BackupOptions{
		BaseURL: e2eBaseURL, AuthID: e2eAuthID, Secret: e2eSecret, Datastore: e2eStore, CertFingerprint: e2eFP,
		BackupObjects: []string{src}, BackupID: id, BackupType: "host", Kind: "directory",
		Compression: "fastest", ExcludeList: []string{"*.tmp"}, Crypt: crypt,
		OnResult: func(s *BackupStatus) { rs = s },
	})
	if err != nil || rs == nil || !rs.Success() {
		t.Fatalf("backup: %v %+v", err, rs)
	}
	dest := filepath.Join(base, "dest")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := RestoreSnapshotInline(RestoreOptions{
		BaseURL: e2eBaseURL, AuthID: e2eAuthID, Secret: e2eSecret, Datastore: e2eStore, CertFingerprint: e2eFP,
		BackupID: id, SnapshotTime: time.Unix(rs.BackupTime, 0).UTC(), DestPath: dest,
		Mode: RestoreModeAlternateAbs, Overwrite: true, Crypt: crypt,
	}); err != nil {
		t.Fatalf("restore: %v", err)
	}

	logs := readAllLogs(t, logDir, backupLogger.path, serviceLogger.path)
	for _, want := range []string{
		"[DEBUG]", "Program: ", "Operating system: ", "File system of " + src,
		"excluded (an exclusion pattern of the settings): " + filepath.Join(src, "docs", "skip.tmp"),
		"backed up: " + filepath.Join(src, "docs", "a.txt") + " (5 bytes",
		"PBS: === SENDING HTTP REQUEST TO PBS ===", "Timing " + src,
		"Restored file: ", "a.txt, 5 bytes", "Restore options: ",
		"Debug logging is on: this run's detail is in " + debugLogName(),
		"Debug logging is on: this restore's detail is in " + debugLogName(),
	} {
		if !strings.Contains(logs, want) {
			t.Errorf("the logs have no %q", want)
		}
	}
	// The debug lines are all in the debug log: the run and backup logs,
	// which any user may read through the service, have none (lines that
	// start with [DEBUG]; a run log's own "[BACKUP] ... [DEBUG] Validating"
	// lines are older and always there).
	others, _ := filepath.Glob(filepath.Join(logDir, "backup-*"))
	for _, p := range others {
		for _, l := range strings.Split(readAllLogs(t, t.TempDir(), p), "\n") {
			if strings.HasPrefix(l, "[DEBUG]") {
				t.Errorf("%s has debug lines: %q", filepath.Base(p), l)
				break
			}
		}
	}
	for name, secret := range map[string]string{
		"the token's secret": e2eSecret,
		"the key (hex)":      hex.EncodeToString(key),
		"the key (base64)":   base64.StdEncoding.EncodeToString(key),
		"the key (raw)":      string(key),
	} {
		if strings.Contains(logs, secret) {
			t.Errorf("%s is in the logs", name)
		}
	}
	t.Logf("%d bytes of logs, %d debug lines", len(logs), strings.Count(logs, "[DEBUG]"))
	if os.Getenv("PBS_DEBUG_SHOW") != "" {
		for _, l := range strings.Split(logs, "\n") {
			if strings.HasPrefix(l, "[DEBUG]") && !strings.Contains(l, "] PBS: ") {
				t.Log(l)
			}
		}
	}
}

// readAllLogs is every log in dir (gzipped ones unpacked) and the files
// named, as one text.
func readAllLogs(t *testing.T, dir string, more ...string) string {
	t.Helper()
	var b bytes.Buffer
	paths, _ := filepath.Glob(filepath.Join(dir, "*"))
	paths = append(paths, more...)
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if strings.HasSuffix(p, ".gz") {
			zr, err := gzip.NewReader(bytes.NewReader(data))
			if err != nil {
				t.Errorf("%s: %v", p, err)
				continue
			}
			// A week file is several gzip members, one per run: the
			// reader reads them all.
			data, err = io.ReadAll(zr)
			if err != nil {
				t.Errorf("%s: %v", p, err)
			}
			b.Write(data)
			continue
		}
		b.Write(data)
	}
	return b.String()
}
