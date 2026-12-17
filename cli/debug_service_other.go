//go:build !linux && !darwin && !windows

package main

// serviceManagerRunning: not known on this system; the API's answer alone
// tells.
func serviceManagerRunning() (running, known bool) { return false, false }
