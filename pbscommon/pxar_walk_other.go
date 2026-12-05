//go:build !linux

package pbscommon

import (
	"errors"
	"os"
)

// walkRulesOS: the official client's walk rules (pxar_walk.go) are Linux
// rules; elsewhere a folder backup walks as it always has.
const walkRulesOS = false

func virtualFileSystemAt(string) (string, error) { return "", nil }

func entryDevice(os.FileInfo) (uint64, bool) { return 0, false }

func pathDevice(string) (uint64, error) {
	return 0, errors.New("file system choices are made on Linux only")
}

func hasNoDumpFlag(string, os.FileInfo) bool { return false }

func processOwner() (uint32, uint32) { return 1000, 1000 }
