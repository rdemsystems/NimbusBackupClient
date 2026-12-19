//go:build !linux

package main

import "os"

// answerOutput is standard output: PAM is not loaded on this system.
func answerOutput() *os.File { return os.Stdout }
