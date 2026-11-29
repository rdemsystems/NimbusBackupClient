package machinebackup

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// With -pbsusername, the password comes from PBS_PASSWORD when -pbspassword
// is not given (the recovery ISO's backup wizard passes it that way), so the
// run does not stop to ask for it. Standard input is empty: a prompt would
// fail with "reading PBS password". The run goes on to the server, which is
// not there.
func TestCLITicketPasswordFromEnvironment(t *testing.T) {
	cmd := exec.Command(os.Args[0],
		"-baseurl", "https://127.0.0.1:1", "-certfingerprint", "00:11:22",
		"-pbsusername", "backup@pbs", "-datastore", "store",
		"-backupdev", "nosuchdisk.img", "-comment", "PC1 - Full Computer Backup")
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "PBS_") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	// The closed port counts as a lost connection: retried, so with short waits.
	cmd.Env = append(cmd.Env, "MACHINEBACKUP_RUN_MAIN=1", "PBS_PASSWORD=from-env", "MACHINEBACKUP_TEST_RECONNECT_WAIT=10ms")
	cmd.Stdin = bytes.NewReader(nil)
	out, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("expected a non-zero exit, got %v\n%s", err, out)
	}
	if exitErr.ExitCode() == 2 {
		t.Skipf("another backup job holds the process lock on this machine\n%s", out)
	}
	if strings.Contains(string(out), "reading PBS password") || strings.Contains(string(out), "Password for") {
		t.Fatalf("the password was asked for although PBS_PASSWORD was set\n%s", out)
	}
	if strings.Contains(string(out), "Missing options") || strings.Contains(string(out), "flag provided but not defined") {
		t.Fatalf("the options were not taken\n%s", out)
	}
}
