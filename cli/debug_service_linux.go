//go:build linux

package main

import (
	"os"
	"path/filepath"
	"strings"
)

// serviceProgram is the service's program name, as /proc/<pid>/comm has it.
const serviceProgram = "salvanza-svc"

// serviceManagerRunning reports whether the service's program runs on
// this computer, from /proc (also in a container, which may have no
// service manager): known is false when /proc cannot be read.
func serviceManagerRunning() (running, known bool) {
	comms, err := filepath.Glob("/proc/[0-9]*/comm")
	if err != nil || len(comms) == 0 {
		return false, false
	}
	for _, p := range comms {
		data, err := os.ReadFile(p) // #nosec G304 -- /proc/<pid>/comm
		if err != nil {
			continue
		}
		if strings.TrimSpace(string(data)) == serviceProgram {
			return true, true
		}
	}
	return false, true
}
