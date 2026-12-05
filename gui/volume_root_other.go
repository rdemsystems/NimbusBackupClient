//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"syscall"
)

// rollbackVolumeRoot returns the top folder of the filesystem holding dir (its mount
// point), where Roll back keeps its safety copies so that moving a file there
// is a rename, not a copy.
func rollbackVolumeRoot(dir string) string {
	root := mountRootOf(dir)
	// macOS: "/" is the sealed, read-only system volume, and the folders
	// people keep their files in (/Users, /private, /Applications...) are
	// on the data volume, joined to it by firmlinks, so the walk up ends at
	// "/". The data volume's own top folder takes the safety copies there.
	if root == "/" && runtime.GOOS == "darwin" {
		if dev, ok := deviceOf(dir); ok {
			if ddev, ok := deviceOf(macDataVolume); ok && ddev == dev {
				return macDataVolume
			}
		}
	}
	return root
}

// macDataVolume is where macOS mounts the data volume of its system.
const macDataVolume = "/System/Volumes/Data"

// mountRootOf walks up from dir while the parent is on the same device.
func mountRootOf(dir string) string {
	cur := filepath.Clean(dir)
	dev, ok := deviceOf(cur)
	if !ok {
		return filepath.Dir(cur)
	}
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return cur
		}
		pdev, ok := deviceOf(parent)
		if !ok || pdev != dev {
			return cur
		}
		cur = parent
	}
}

func deviceOf(p string) (uint64, bool) {
	fi, err := os.Stat(p)
	if err != nil {
		return 0, false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(st.Dev), true
}
