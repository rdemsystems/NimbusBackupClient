//go:build !windows

package main

import "os"

// isAdministrator: root.
func isAdministrator() bool { return os.Geteuid() == 0 }
