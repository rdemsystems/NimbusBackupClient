//go:build darwin

package main

import (
	"os/exec"
	"regexp"
	"strconv"
	"time"
)

// platformLastUserInput: macOS counts the time since the last keyboard,
// mouse or trackpad use in the HID system's HIDIdleTime (nanoseconds), which
// ioreg prints for any user, root included, with no cgo.
func platformLastUserInput() (time.Time, bool) {
	out, err := exec.Command("/usr/sbin/ioreg", "-c", "IOHIDSystem", "-d", "4", "-k", "HIDIdleTime").Output() // #nosec G204 -- fixed arguments
	if err != nil {
		return time.Time{}, false
	}
	idle, ok := parseHIDIdle(string(out))
	if !ok {
		return time.Time{}, false
	}
	return time.Now().Add(-idle), true
}

var hidIdleRe = regexp.MustCompile(`"HIDIdleTime"\s*=\s*(\d+)`)

// parseHIDIdle reads the first HIDIdleTime of ioreg's output.
func parseHIDIdle(out string) (time.Duration, bool) {
	m := hidIdleRe.FindStringSubmatch(out)
	if m == nil {
		return 0, false
	}
	ns, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil || ns < 0 {
		return 0, false
	}
	return time.Duration(ns), true
}
