//go:build linux

package main

import (
	"os"
	"syscall"
)

// answerOutput makes a private, close-on-exec copy of standard output for
// the answer, and points standard output (fd 1) at standard error. When that
// cannot be done the answer goes to standard output as before.
func answerOutput() *os.File {
	fd, err := syscall.Dup(1)
	if err != nil {
		return os.Stdout
	}
	syscall.CloseOnExec(fd)
	if err := syscall.Dup3(2, 1, 0); err != nil {
		_ = syscall.Close(fd)
		return os.Stdout
	}
	return os.NewFile(uintptr(fd), "answer")
}
