//go:build !windows && !darwin

package clientcommon

import (
	"os"
	"path/filepath"
	"strings"
)

// osReleaseName is PRETTY_NAME (or NAME and VERSION) of /etc/os-release.
func osReleaseName() string {
	kv := keyValues("/etc/os-release")
	if kv == nil {
		kv = keyValues("/usr/lib/os-release")
	}
	if kv == nil {
		return ""
	}
	if p := kv["PRETTY_NAME"]; p != "" {
		return p
	}
	return strings.TrimSpace(kv["NAME"] + " " + kv["VERSION"])
}

// mountOf is the mount table entry (file system type and mount point) a
// path is on, from a Linux mounts file's lines: the longest mount point that
// holds it, the last of those mounted there. Device names and options are
// not reported.
func mountOf(mounts []string, path string) (fsType, mountPoint string) {
	best := -1
	for _, line := range mounts {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		mp := strings.ReplaceAll(f[1], `\040`, " ")
		if !pathUnder(path, mp) || len(mp) < best {
			continue
		}
		best, fsType, mountPoint = len(mp), f[2], mp
	}
	return fsType, mountPoint
}

func pathUnder(path, dir string) bool {
	if dir == "/" {
		return strings.HasPrefix(path, "/")
	}
	return path == dir || strings.HasPrefix(path, dir+"/")
}

// fileSystemOfMounts reads /proc/self/mounts for path.
func fileSystemOfMounts(path string) string {
	data, err := os.ReadFile("/proc/self/mounts")
	if err != nil {
		return "unknown (" + err.Error() + ")"
	}
	abs, err := filepath.Abs(path)
	if err == nil {
		if r, rerr := filepath.EvalSymlinks(abs); rerr == nil {
			abs = r
		}
	}
	t, mp := mountOf(strings.Split(string(data), "\n"), abs)
	if t == "" {
		return "unknown"
	}
	return t + " (mounted at " + mp + ")"
}
