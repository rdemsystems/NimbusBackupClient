//go:build !unix

package api

import "os"

// keepFileOwner: on Windows the replacing file takes the folder's
// permissions (the service's settings folder is the administrators' and
// the service's), and the mode only marks it read-only or not.
func keepFileOwner(tmp *os.File, _ string) error { return tmp.Chmod(0o600) }
