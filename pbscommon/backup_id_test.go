package pbscommon

import (
	"os"
	"testing"
)

func TestDefaultBackupIDPrefersTheVariable(t *testing.T) {
	t.Setenv(BackupIDEnv, "  my-nas  ")
	if got := DefaultBackupID(); got != "my-nas" {
		t.Fatalf("DefaultBackupID() = %q, want my-nas", got)
	}
	t.Setenv(BackupIDEnv, "")
	h, _ := os.Hostname()
	if got := DefaultBackupID(); got != h {
		t.Fatalf("DefaultBackupID() without the variable = %q, want the hostname %q", got, h)
	}
}

func TestLooksLikeRandomContainerHostname(t *testing.T) {
	for h, want := range map[string]bool{
		"3f2a9c1b7e4d":  true,
		"0123456789ab":  true,
		"my-nas":        false,
		"3F2A9C1B7E4D":  false, // Docker's are lowercase
		"3f2a9c1b7e4":   false,
		"3f2a9c1b7e4d0": false,
		"3f2a9c1b7e4g":  false,
	} {
		if got := LooksLikeRandomContainerHostname(h); got != want {
			t.Errorf("LooksLikeRandomContainerHostname(%q) = %v, want %v", h, got, want)
		}
	}
}

func TestRandomBackupIDWarningNeedsAContainer(t *testing.T) {
	t.Setenv("SALVANZA_CONTAINER", "1")
	t.Setenv(BackupIDEnv, "my-nas")
	if w := RandomBackupIDWarning(); w != "" {
		t.Fatalf("warning with %s set: %q", BackupIDEnv, w)
	}
	t.Setenv(BackupIDEnv, "")
	h, _ := os.Hostname()
	w := RandomBackupIDWarning()
	if LooksLikeRandomContainerHostname(h) != (w != "") {
		t.Fatalf("hostname %q: warning %q", h, w)
	}
}
