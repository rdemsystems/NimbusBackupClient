package pbscommon

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
)

var (
	machineIDOnce sync.Once
	machineID     string
)

// MachineID is a stable, anonymous name for this installation of the
// system: a SHA-256 of the system's own machine identifier (MachineGuid on
// Windows, /etc/machine-id on Linux, kern.uuid on macOS, kern.hostuuid on
// FreeBSD), so the raw identifier is never stored in a backup. Empty when the
// system has none. A reinstalled system gets a new one; a cloned virtual
// machine may share its source's.
func MachineID() string {
	machineIDOnce.Do(func() {
		raw := strings.ToLower(strings.TrimSpace(rawMachineID()))
		if raw == "" {
			return
		}
		sum := sha256.Sum256([]byte("salvanza-machine-id:" + raw))
		machineID = hex.EncodeToString(sum[:16])
	})
	return machineID
}
