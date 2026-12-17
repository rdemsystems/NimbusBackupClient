//go:build darwin

package main

import (
	"errors"
	"os/exec"
	"strings"
)

// serviceLaunchdTarget is the service's launchd daemon.
const serviceLaunchdTarget = "system/net.salvanza.service"

// serviceManagerRunning asks launchd whether the service's daemon runs:
// known is false when launchctl does not tell.
func serviceManagerRunning() (running, known bool) {
	out, err := exec.Command("/bin/launchctl", "print", serviceLaunchdTarget).Output() // #nosec G204 -- fixed arguments
	if err != nil {
		// Not loaded (launchctl fails for a daemon it does not know).
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return false, true
		}
		return false, false
	}
	return strings.Contains(string(out), "state = running"), true
}
