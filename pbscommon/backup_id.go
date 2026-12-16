package pbscommon

import (
	"os"
	"strings"
)

// BackupIDEnv names the environment variable that sets the backup ID a run
// uses when its Backup Set leaves the ID empty. It is meant for containers:
// Docker gives every new container a random hostname, so without it each
// recreated container would back up into a new backup group.
const BackupIDEnv = "SALVANZA_BACKUP_ID"

// DefaultBackupID is the backup ID a run uses when none is set: BackupIDEnv
// when it is set, else this computer's hostname ("" if neither is known).
func DefaultBackupID() string {
	if id := strings.TrimSpace(os.Getenv(BackupIDEnv)); id != "" {
		return id
	}
	h, _ := os.Hostname()
	return h
}

// InContainer reports whether this process runs in a Docker or Podman
// container (or the Salvanza image, which sets SALVANZA_CONTAINER=1).
func InContainer() bool {
	if os.Getenv("SALVANZA_CONTAINER") == "1" {
		return true
	}
	for _, p := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// LooksLikeRandomContainerHostname reports whether h has the shape of the
// hostname Docker gives a container that has none set: the first 12
// lowercase hex digits of its ID.
func LooksLikeRandomContainerHostname(h string) bool {
	if len(h) != 12 {
		return false
	}
	for _, c := range h {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// RandomBackupIDWarning is the warning to show when this process runs in a
// container whose default backup ID would be Docker's random hostname, or ""
// when there is nothing to warn about.
func RandomBackupIDWarning() string {
	if !InContainer() || strings.TrimSpace(os.Getenv(BackupIDEnv)) != "" {
		return ""
	}
	h, _ := os.Hostname()
	if !LooksLikeRandomContainerHostname(h) {
		return ""
	}
	return "Hostname " + h + " looks random (Docker's): set " + BackupIDEnv + " or hostname:, or each new container backs up to a new group"
}

// SnapshotModuleAvailable reports whether a Linux block snapshot module's
// control device (elastio-snap or dattobd) is present. A container sees it
// only when the host loaded the module and passed the device through.
func SnapshotModuleAvailable() bool {
	for _, p := range []string{"/dev/elastio-snap-ctl", "/dev/datto-ctl"} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}
