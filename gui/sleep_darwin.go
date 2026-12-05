//go:build darwin

package main

import (
	"fmt"
	"os/exec"
	"time"
)

// caffeinate holds a power assertion for as long as the program it starts
// runs: here cat on a pipe we hold, so closing the pipe ends it, and so does
// the service dying (cat then reads the end of its input). The same pattern
// as systemd-inhibit on Linux (sleep_linux.go), with no cgo.
//
// -i keeps the Mac from going to sleep when it is idle, -m keeps the disk
// spinning, and -s keeps the whole system awake while it is on mains power
// (macOS honours that one only on mains: a laptop on battery still sleeps
// when its lid is closed).
func platformAcquireSleepLock(reason string) (func(), error) {
	caffeinate, err := exec.LookPath("/usr/bin/caffeinate")
	if err != nil {
		return nil, fmt.Errorf("caffeinate is not available")
	}
	cmd := exec.Command(caffeinate, "-i", "-m", "-s", "/bin/cat") // #nosec G204 -- fixed program names
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("caffeinate: %w", err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil, fmt.Errorf("caffeinate exited at once: the power assertion was not taken")
	case <-time.After(300 * time.Millisecond):
	}
	_ = reason // caffeinate names the assertion after itself; the run's log says why
	return func() {
		_ = stdin.Close()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
	}, nil
}
