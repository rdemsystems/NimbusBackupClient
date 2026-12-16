//go:build linux

package pbscommon

import (
	"os"
	"path/filepath"
	"sync"
	"time"
)

// synoMounts finds the mount a path is on and whether it has Synology ACLs,
// from /proc/self/mountinfo (every processor; only the calls are x86_64).
// The mounts are read again when older than mountsFresh, so a service that
// runs for weeks sees new ones. A path's folder is resolved once (symbolic
// links, resolveExisting) and remembered for the next entry in it.
type synoMounts struct {
	mu     sync.Mutex
	read   time.Time
	mounts []synoMount
	any    bool
	dirs   map[string]string // folder -> the folder with its links resolved
}

const (
	mountsFresh    = 30 * time.Second
	synoDirsCached = 4096
)

// find returns the mount point of path's volume and whether it has Synology
// ACLs ("" and false when no mount has them).
func (s *synoMounts) find(path string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mounts == nil || time.Since(s.read) > mountsFresh {
		s.mounts, s.any, s.dirs = []synoMount{}, false, nil
		if b, err := os.ReadFile("/proc/self/mountinfo"); err == nil {
			s.mounts = parseMountInfo(string(b))
			s.any = anySynoACL(s.mounts)
		}
		s.read = time.Now()
	}
	if !s.any {
		return "", false
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	dir, base := filepath.Split(filepath.Clean(path))
	dir = filepath.Clean(dir)
	r, ok := s.dirs[dir]
	if !ok {
		r = resolveExisting(dir)
		if s.dirs == nil || len(s.dirs) >= synoDirsCached {
			s.dirs = map[string]string{}
		}
		s.dirs[dir] = r
	}
	return synoMountOf(s.mounts, filepath.Join(r, base))
}
