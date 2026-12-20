package pbscommon

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// dirUnlocks records the folders a restore that does not run as root had to
// open before writing into them: a folder the user owns but may not write
// into or enter, such as a 0555 folder put back by an earlier restore (Go's
// module cache is read-only throughout). Without it a second restore, or a
// Roll back, could not create its temporary files there.
type dirUnlocks struct {
	mu sync.Mutex
	// prev holds each opened folder's mode before the restore.
	prev map[string]os.FileMode
	// seen holds every folder already looked at, opened or not.
	seen map[string]bool
}

// writableDir creates dir and its missing parents, as os.MkdirAll does, after
// making sure the restore may write into it, or into the folder that receives
// the first missing one (unlockDir). When that folder's protective flags
// refuse the new folder (an immutable folder restored into), they are
// cleared as for a file made in it (createPartFile) and it is tried again.
func (pr *PXARReader) writableDir(dir string) error {
	if dirUnlockApplies() && !pr.dirSeen(dir) {
		if _, err := os.Lstat(dir); err == nil {
			pr.unlockDir(dir)
		} else if p := existingParent(dir); p != "" {
			pr.unlockDir(p)
		}
	}
	err := os.MkdirAll(dir, 0755)
	if err == nil || !errors.Is(err, fs.ErrPermission) {
		return err
	}
	if p := existingParent(dir); p != "" && pr.flagUnlocks.open(p) {
		return os.MkdirAll(dir, 0755)
	}
	return err
}

// existingParent is the nearest folder above dir that exists, "" if none.
func existingParent(dir string) string {
	for p := dir; filepath.Dir(p) != p; {
		p = filepath.Dir(p)
		if _, err := os.Lstat(p); err == nil {
			return p
		}
	}
	return ""
}

// dirSeen reports whether unlockDir has already looked at dir, so that a
// folder holding many files costs one look, not one per file.
func (pr *PXARReader) dirSeen(dir string) bool {
	pr.unlocks.mu.Lock()
	defer pr.unlocks.mu.Unlock()
	return pr.unlocks.seen[filepath.Clean(dir)]
}

// unlockDir opens dir for the restore once (openDirForRestore) and remembers
// its earlier mode.
func (pr *PXARReader) unlockDir(dir string) {
	dir = filepath.Clean(dir)
	u := &pr.unlocks
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.seen[dir] {
		return
	}
	if u.seen == nil {
		u.seen = map[string]bool{}
	}
	u.seen[dir] = true
	if prev, ok := openDirForRestore(dir); ok {
		if u.prev == nil {
			u.prev = map[string]os.FileMode{}
		}
		u.prev[dir] = prev
	}
}

// settleUnlocks runs when an extraction ends. After a successful one, a
// folder it opened that the archive restores keeps its earlier mode in
// PrevMode, for FinishDirs to apply the recorded mode from (or RelockDirs to
// put it back). Every other one (a folder on the way to the selection, or
// one that was already there and keeps its own time), and every one after a
// failed extraction, gets its earlier mode back now, deepest first. So does
// one from an archive that records no real permissions (FixedPerms), which
// FinishDirs leaves alone.
//
// Known limit: a folder its owner may not even enter (no u+x, which nothing
// makes by itself) that is on the way to a folder handed to FinishDirs is
// closed before FinishDirs reaches that folder, which then stays opened.
func (pr *PXARReader) settleUnlocks(res *ExtractedList, err error) {
	u := &pr.unlocks
	u.mu.Lock()
	prev := u.prev
	u.prev, u.seen = nil, nil
	u.mu.Unlock()
	if len(prev) == 0 {
		return
	}
	if err == nil && res != nil {
		type change struct {
			i int
			f PXARExtractedFile
		}
		var changes []change
		// A failure to read the list back leaves the rest to be closed below.
		_ = res.Each(func(i int, f *PXARExtractedFile) bool {
			p := filepath.Clean(OSPath(f.Path))
			m, ok := prev[p]
			if !ok || !f.IsDir || f.Skipped || (f.Existed && f.KeepOwnTime) || f.FixedPerms {
				return true
			}
			c := *f
			c.Unlocked, c.PrevMode = true, m
			changes = append(changes, change{i, c})
			delete(prev, p)
			return true
		})
		for _, c := range changes {
			res.Set(c.i, c.f)
		}
	}
	paths := make([]string, 0, len(prev))
	for p := range prev {
		paths = append(paths, p)
	}
	sort.Slice(paths, func(i, j int) bool { return len(paths[i]) > len(paths[j]) })
	for _, p := range paths {
		relockDir(p, prev[p])
	}
}

// relockDir gives an opened folder its earlier mode back, if it is still a
// folder: a symbolic link put in its place meanwhile is not followed.
func relockDir(path string, prev os.FileMode) {
	if fi, err := os.Lstat(path); err == nil && fi.IsDir() {
		_ = os.Chmod(path, prev)
	}
}

// unlockOS, where the system has such flags, clears those of path that stop
// it being replaced or removed, or a folder being written into: the BSD file
// flags uchg, schg, uappnd, sappnd, uunlnk and sunlnk (macOS, FreeBSD,
// NetBSD) and the Solaris attributes immutable, appendonly and nounlink. It
// returns which it cleared, for relockOS; ok is false when there was nothing
// to clear or it could not be cleared (schg needs root, and a raised
// securelevel keeps it). Nil on other systems.
var unlockOS func(path string) (cleared uint64, ok bool)

// relockOS sets the flags unlockOS cleared on path again (relockFlags), if
// path is not a symbolic link, keeping its other flags. A path that has one
// of the protective flags set by then keeps what it has: the restore put the
// backup's own flags on it. It returns the names of the flags it set, "" when
// it set none.
var relockOS func(path string, cleared uint64) string

// relockFlags decides what relockOS sets: cur, the protective flags a path
// has now (of those in protects), with cleared, those unlockOS took off, put
// back. ok is false, and nothing is to be set, when cur already has one of
// the protective flags: a restore that applied the backup's flags to the
// folder protected it, and the backup's flags win. A backup that records no
// protective flag for the folder (it was not protected then, came from
// another system, or the restore left flags out) does not take away the
// protection the folder had before the restore.
func relockFlags(cur, cleared, protects uint64) (want uint64, ok bool) {
	if cleared == 0 || cur&protects != 0 {
		return cur, false
	}
	return cur | cleared, true
}

// flagUnlocks records the folders whose protective flags an extraction
// cleared to make its temporary files in them (createPartFile), with what it
// cleared. The parallel extraction's workers share it.
type flagUnlocks struct {
	mu      sync.Mutex
	cleared map[string]uint64
}

// open clears dir's protective flags for the extraction, once, and reports
// whether the extraction has cleared them, now or for an earlier file (a
// worker writing into the same folder at the same time waits for the first).
func (u *flagUnlocks) open(dir string) bool {
	if unlockOS == nil {
		return false
	}
	dir = filepath.Clean(dir)
	u.mu.Lock()
	defer u.mu.Unlock()
	if _, ok := u.cleared[dir]; ok {
		return true
	}
	c, ok := unlockOS(dir)
	if !ok {
		return false
	}
	if u.cleared == nil {
		u.cleared = map[string]uint64{}
	}
	u.cleared[dir] = c
	return true
}

// take empties the record and returns what it held.
func (u *flagUnlocks) take() map[string]uint64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	m := u.cleared
	u.cleared = nil
	return m
}

// settleFlagUnlocks runs when an extraction ends, after settleUnlocks (a
// folder's mode cannot be set back once it is immutable again). After a
// successful one, the folders whose protective flags it cleared go with its
// list (ExtractedList.relocks): they get them back at the end of the restore
// (RelockFolderFlags), after the passes that set the folders' modes, times
// and the backup's own flags, or when the list is closed. After a failed
// extraction they get them back now.
func (pr *PXARReader) settleFlagUnlocks(res *ExtractedList, err error) {
	m := pr.flagUnlocks.take()
	if len(m) == 0 {
		return
	}
	if err != nil || res == nil {
		relockFolders(m, pr.placeGuard)
		return
	}
	if res.relocks == nil {
		res.relocks = map[string]uint64{}
	}
	for p, c := range m {
		res.relocks[p] |= c
	}
}

// relockFolders sets the cleared flags of each folder back (relockOS), if it
// is still a folder and the place guard (may be nil, WithPlaceGuard) lets
// it be changed, and returns one line for each that got them back.
func relockFolders(m map[string]uint64, guard func(string) string) []string {
	if relockOS == nil || len(m) == 0 {
		return nil
	}
	paths := make([]string, 0, len(m))
	for p := range m {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var lines []string
	for _, p := range paths {
		if fi, err := os.Lstat(p); err != nil || !fi.IsDir() || guardAsk(guard, p) != "" {
			continue
		}
		if what := relockOS(p, m[p]); what != "" {
			lines = append(lines, fmt.Sprintf("Folder protection (%s), lifted to restore into the folder, put back as it was: %s", what, p))
		}
	}
	return lines
}

// relockFolders gives the list's folders their protective flags back, once.
func (l *ExtractedList) relockFolders() []string {
	if l == nil {
		return nil
	}
	m := l.relocks
	l.relocks = nil
	return relockFolders(m, l.guard)
}

// RelockFolderFlags is the last step of a restore on a system with
// protective file flags (macOS, FreeBSD, NetBSD, Solaris): a folder the
// extraction had to clear immutable, append only or no unlink on to write
// into it (an existing protected folder restored into, such as the target
// itself) gets them back, unless the backup's own flags, applied meanwhile,
// protect it (relockFlags). It runs after the folders' details and flags are
// set, and returns one line for each folder whose protection it put back.
// files is the restore's list: the ExtractedList of each extraction, or a
// RestoredSet of them; a plain slice holds no such folders (sliceOfList put
// them back already). Running it again does nothing.
func RelockFolderFlags(files RestoredFiles) []string {
	switch l := files.(type) {
	case *ExtractedList:
		return l.relockFolders()
	case RestoredSet:
		var lines []string
		for _, s := range l {
			if s != nil {
				lines = append(lines, RelockFolderFlags(s)...)
			}
		}
		return lines
	}
	return nil
}
