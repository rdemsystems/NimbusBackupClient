//go:build !windows

package main

import "os"

// debugIsAdmin: root.
func debugIsAdmin() bool { return os.Geteuid() == 0 }
