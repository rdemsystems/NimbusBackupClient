package machinebackup

import (
	"clientcommon"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A backup that worked, with -mail-on failure (issue #183), sends no report:
// it says so, does not contact the mail server (a port with nothing on it,
// which would fail) and leaves the snapshot's PBS comment without the mail
// warning. It backs up a small file as the device. Needs a PBS:
// PBS_LIVE_URL, PBS_LIVE_AUTHID, PBS_LIVE_SECRET, PBS_LIVE_FINGERPRINT and
// PBS_LIVE_DATASTORE.
func TestMailOnFailureSkipsGoodRun(t *testing.T) {
	url := os.Getenv("PBS_LIVE_URL")
	if url == "" {
		t.Skip("set PBS_LIVE_URL, PBS_LIVE_AUTHID, PBS_LIVE_SECRET, PBS_LIVE_FINGERPRINT, PBS_LIVE_DATASTORE")
	}
	dev := filepath.Join(t.TempDir(), "disk.img")
	if err := os.WriteFile(dev, []byte(strings.Repeat("machine backup mail-on test\n", 400000)), 0o600); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := fmt.Sprint(ln.Addr().(*net.TCPAddr).Port)
	_ = ln.Close()

	const backupID = "machine-mail-on-test"
	cmd := exec.Command(os.Args[0],
		"-baseurl", url,
		"-certfingerprint", os.Getenv("PBS_LIVE_FINGERPRINT"),
		"-authid", os.Getenv("PBS_LIVE_AUTHID"),
		"-secret", os.Getenv("PBS_LIVE_SECRET"),
		"-datastore", os.Getenv("PBS_LIVE_DATASTORE"),
		"-backupdev", dev,
		"-backup-id", backupID,
		"-mail-host", "127.0.0.1",
		"-mail-port", closedPort,
		"-mail-from", "backup@example.com",
		"-mail-to", "admin@example.com",
		"-mail-on", "failure",
	)
	cmd.Env = append(os.Environ(), "MACHINEBACKUP_RUN_MAIN=1")
	out, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 2 {
		t.Skipf("another backup job holds the process lock on this machine\n%s", out)
	}
	if err != nil {
		t.Fatalf("exit %v, want 0\n%s", err, out)
	}
	if !strings.Contains(string(out), clientcommon.MailNotWantedNote) || strings.Contains(string(out), "mail server") {
		t.Errorf("a good run under -mail-on failure must say no mail is wanted and not try one\n%s", out)
	}
	if comment := liveComment(t, backupID); strings.Contains(comment, clientcommon.MailFailedNote) {
		t.Errorf("snapshot comment %q has the mail warning, though no mail was wanted", comment)
	}
	t.Logf("%s", out)
}
