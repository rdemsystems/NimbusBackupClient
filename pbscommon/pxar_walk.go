package pbscommon

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// What a folder backup walks, as the official client decides it
// (proxmox-backup pbs-client/src/pxar/create.rs and proxmox-backup-client
// src/main.rs create_backup). On Linux:
//
//   - It stays on the file system of the folder backed up: a folder where
//     another file system is mounted is kept, empty ("skipping mount
//     point"), unless that file system is included (-include-dev) or all
//     are (-all-file-systems). Elsewhere every folder is entered, as before.
//   - Virtual file systems (proc, sysfs, devpts, cgroup and the like) are
//     never entered, and backing one up is refused.
//   - A .pxarexclude file in a folder adds its patterns for that folder and
//     the ones below it (pxar_patterns.go).
//   - The exclusion patterns given for the backup are recorded in the
//     archive: as .pxarexclude-cli at its root, or in a split archive as the
//     prelude ({"exclude-patterns": ...}). A .pxarexclude-cli at the root of
//     the folder backed up is never archived.
//
// The first two are Linux rules (walkRulesOS). The .pxarexclude files and the
// recorded patterns apply on every system (excludeFilesOS): the official
// client only runs on Linux, but nothing about them is Linux's, and a backup
// should honour them the same way on Windows, macOS, the BSDs and Solaris.
//
// On every system lost+found can be left out (SkipLostAndFound), files and
// folders marked chattr +d too (SkipNoDump, Linux), and the exclusion list
// can be read with the official client's rules (OfficialPatterns).

// excludeFilesOS: .pxarexclude files are read and the exclusion patterns
// recorded in the archive (.pxarexclude-cli, or the split archive's prelude)
// on every system.
const excludeFilesOS = true

// WalkSettings are a folder backup's choices about what it walks: the
// command line's -all-file-systems, -include-dev, -skip-lost-and-found,
// -skip-nodump and -exclude-style official, and the same settings of a
// Backup Set in the app.
type WalkSettings struct {
	// AllFileSystems enters every file system mounted inside the folder
	// (Linux); by default only the folder's own file system is backed up.
	AllFileSystems bool `json:"allFileSystems,omitempty"`
	// IncludeDev also backs up the file systems these paths are on.
	IncludeDev []string `json:"includeDev,omitempty"`
	// SkipLostAndFound leaves out every entry named lost+found.
	SkipLostAndFound bool `json:"skipLostAndFound,omitempty"`
	// SkipNoDump leaves out files and folders marked chattr +d (Linux).
	SkipNoDump bool `json:"skipNoDump,omitempty"`
	// OfficialPatterns reads the exclusion list with the official client's
	// rules (case sensitive, a pattern with a / matches at any depth unless
	// it starts with /) instead of this program's own.
	OfficialPatterns bool `json:"officialPatterns,omitempty"`
}

// Problem says why the settings cannot be used together, or "".
func (w WalkSettings) Problem() string {
	if w.AllFileSystems && len(w.IncludeDev) > 0 {
		return "-all-file-systems and -include-dev cannot be used together: all file systems already includes the ones named"
	}
	return ""
}

// Apply sets the archive's walk from the settings. The paths of IncludeDev
// must exist (their file systems are looked up now), as the official client
// requires.
func (w WalkSettings) Apply(a *PXARArchive) error {
	if p := w.Problem(); p != "" {
		return errors.New(p)
	}
	a.SkipLostAndFound = w.SkipLostAndFound
	a.SkipNoDump = w.SkipNoDump
	a.OfficialPatterns = w.OfficialPatterns
	a.OneFileSystem = walkRulesOS && !w.AllFileSystems
	a.IncludeDevices = nil
	if !walkRulesOS {
		return nil
	}
	for _, p := range w.IncludeDev {
		dev, err := pathDevice(p)
		if err != nil {
			return fmt.Errorf("include-dev %s: %w", p, err)
		}
		a.IncludeDevices = append(a.IncludeDevices, dev)
	}
	return nil
}

// walkState is what the walk carries from folder to folder.
type walkState struct {
	// patterns: the official-style patterns in force (the settings' ones,
	// then those of the .pxarexclude files of the folders being walked).
	patterns []pxPattern
	// recorded is the .pxarexclude-cli contents, nil when there are none.
	recorded []byte
	// devices are the file systems that may be entered; nil: all of them.
	devices map[uint64]bool
	curDev  uint64
	hasDev  bool
}

// noticef passes a message to the job log, if there is one.
func (a *PXARArchive) noticef(format string, args ...any) {
	a.notice(fmt.Sprintf(format, args...))
}

// debugf passes one line to OnDebug, if set. The arguments are formatted only
// then.
func (a *PXARArchive) debugf(format string, args ...any) {
	if a.OnDebug != nil {
		a.OnDebug(fmt.Sprintf(format, args...))
	}
}

// skip records an entry that is not backed up, or not wholly, and why
// (SkippedFiles), and tells OnDebug.
func (a *PXARArchive) skip(msg string) {
	a.SkippedFiles = append(a.SkippedFiles, msg)
	if a.OnDebug != nil {
		a.OnDebug("skipped: " + msg)
	}
}

// excluded records an entry left out by choice (ExcludedFiles) and tells
// OnDebug why.
func (a *PXARArchive) excluded(path, why string) {
	a.ExcludedFiles = append(a.ExcludedFiles, path)
	if a.OnDebug != nil {
		a.OnDebug("excluded (" + why + "): " + path)
	}
}

// beginWalk sets up the walk of the folder at root (info: its lstat).
func (a *PXARArchive) beginWalk(root string, info os.FileInfo) error {
	a.walk = walkState{}
	if walkRulesOS {
		name, err := virtualFileSystemAt(root)
		if err != nil {
			return fmt.Errorf("cannot read the file system of %s: %w", root, err)
		}
		if name != "" {
			return fmt.Errorf("refusing to back up %s: it is a virtual file system (%s)", root, name)
		}
	}
	if dev, ok := entryDevice(info); ok {
		a.walk.curDev, a.walk.hasDev = dev, true
		if a.OneFileSystem {
			a.walk.devices = map[uint64]bool{dev: true}
			for _, d := range a.IncludeDevices {
				a.walk.devices[d] = true
			}
		}
	}
	var lines []byte
	if a.OfficialPatterns {
		for _, raw := range a.ExcludeList {
			p, sanitized, err := parseOfficialExclude(officialFromFullPath(raw, a.logicalRoot()))
			if err != nil {
				return fmt.Errorf("invalid exclude pattern %q: %w", raw, err)
			}
			if sanitized {
				a.noticef("Sanitized exclude pattern %q: patterns are taken from the folder backed up and should not contain . or .. as path parts", raw)
			}
			a.walk.patterns = append(a.walk.patterns, p)
		}
	} else {
		for _, raw := range a.ExcludeList {
			if pat := strings.TrimSpace(raw); pat != "" {
				lines = append(append(lines, pat...), '\n')
			}
		}
	}
	if a.SkipLostAndFound {
		p, _ := parsePxPattern("lost+found", false)
		a.walk.patterns = append(a.walk.patterns, p)
	}
	if excludeFilesOS {
		lines = append(lines, pxarExcludesCLI(a.walk.patterns)...)
		if len(lines) > 0 {
			a.walk.recorded = lines
		}
	}
	return nil
}

// officialFromFullPath turns a pattern that is the full path of something
// inside the folder backed up (root, as named) into the official form of the
// same place, "/" and the path from the folder: the app's folder tree leaves
// out a subfolder that way, and the official rules would otherwise look for
// the full path inside the archive and match nothing. Any other pattern is
// returned as it is, so "/logs" stays a pattern from the top. This is the one
// place the official style reads a pattern differently from the official
// client, which has no folder tree.
func officialFromFullPath(raw, root string) string {
	if root == "" {
		return raw
	}
	r := strings.TrimSuffix(filepath.ToSlash(filepath.Clean(root)), "/")
	if r == "" || r == "." {
		return raw // the folder backed up is "/": a full path already is one from the top
	}
	p := filepath.ToSlash(raw)
	trailing := strings.HasSuffix(p, "/")
	pc := strings.TrimSuffix(p, "/")
	under := strings.HasPrefix(pc, r+"/")
	if !walkRulesOS && !under && len(pc) > len(r) && pc[len(r)] == '/' {
		under = strings.EqualFold(pc[:len(r)], r) // Windows and macOS names ignore case
	}
	if !under {
		return raw
	}
	out := pc[len(r):]
	if trailing {
		out += "/"
	}
	return out
}

// enterDir is called for each folder below the top before it is read. skip
// is true when its contents are not backed up: another file system that is
// not included, or a virtual one. leave restores the walk's state.
func (a *PXARArchive) enterDir(path string, info os.FileInfo) (skip bool, leave func()) {
	leave = func() {}
	if !a.walk.hasDev {
		return false, leave
	}
	dev, ok := entryDevice(info)
	if !ok || dev == a.walk.curDev {
		return false, leave
	}
	old := a.walk.curDev
	a.walk.curDev = dev
	leave = func() { a.walk.curDev = old }
	if name, err := virtualFileSystemAt(path); err == nil && name != "" {
		a.skip(fmt.Sprintf("Mount point of a virtual file system (%s), contents not backed up: %s", name, path))
		return true, leave
	}
	if a.walk.devices != nil && !a.walk.devices[dev] {
		a.skip(fmt.Sprintf("Mount point of another file system, contents not backed up: %s", path))
		return true, leave
	}
	a.debugf("entering another file system, which is included: %s", path)
	return false, leave
}

// readPxarExclude adds the patterns of dir's .pxarexclude file, if it has
// one, for the folder and the ones below; the returned func takes them away
// again. As create.rs read_pxar_excludes: a file that cannot be read is
// ignored with a warning, a bad line is reported and skipped.
func (a *PXARArchive) readPxarExclude(dir string) (restore func()) {
	mark := len(a.walk.patterns)
	restore = func() { a.walk.patterns = a.walk.patterns[:mark] }
	if !excludeFilesOS {
		return restore
	}
	file := filepath.Join(dir, PxarExcludeName)
	data, err := os.ReadFile(OSPath(file))
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			a.noticef("Ignoring %s: %v", file, err)
		}
		return restore
	}
	relDir := a.archivePath(dir)
	if relDir == "." {
		relDir = ""
	}
	for _, line := range bytes.Split(data, []byte("\n")) {
		p, sanitized, ok, err := pxarExcludeLine(line, relDir)
		if err != nil {
			a.noticef("Bad pattern in %s: %v", file, err)
			continue
		}
		if !ok {
			continue
		}
		if sanitized {
			a.noticef("Sanitized pattern in %s: patterns are taken from the folder backed up and should not contain . or .. as path parts", file)
		}
		a.walk.patterns = append(a.walk.patterns, p)
	}
	return restore
}

// filterChildren drops the entries of dir the walk leaves out by choice:
// the exclusion patterns (this program's or the official client's, and those
// of .pxarexclude files), chattr +d with SkipNoDump, and a .pxarexclude-cli
// at the top. Each is recorded in ExcludedFiles.
func (a *PXARArchive) filterChildren(dir string, files []os.DirEntry) []os.DirEntry {
	ours := len(a.ExcludeList) > 0 && !a.OfficialPatterns
	top := dir == a.root
	if !ours && len(a.walk.patterns) == 0 && !a.SkipNoDump && !(top && excludeFilesOS) {
		return files
	}
	kept := files[:0:0]
	for _, f := range files {
		name := f.Name()
		child := filepath.Join(dir, name)
		if top && excludeFilesOS && name == PxarExcludeCLIName {
			continue // the official client's own file, never archived
		}
		if ours && isExcluded(relExcludePath(a.root, child), name, a.ExcludeRoot, a.ExcludeList, f.IsDir()) {
			a.excluded(child, "an exclusion pattern of the settings")
			continue
		}
		if len(a.walk.patterns) > 0 {
			if matched, excluded := matchPxPatterns(a.walk.patterns, "/"+a.archivePath(child), f.IsDir()); matched && excluded {
				a.excluded(child, "a pattern: the settings', a .pxarexclude file's or lost+found")
				continue
			}
		}
		if a.SkipNoDump {
			if info, err := f.Info(); err == nil && hasNoDumpFlag(child, info) {
				a.excluded(child, "marked no dump, chattr +d")
				continue
			}
		}
		kept = append(kept, f)
	}
	return kept
}

// writeRecordedExcludes writes .pxarexclude-cli at the root of a classic
// archive made with exclusion patterns, as the official client does: last
// in the root folder, mode 0600, owned by the user running the backup, time
// 0. It returns the catalog entry and whether one was written.
func (a *PXARArchive) writeRecordedExcludes() (CatalogFile, bool, error) {
	if a.Split || a.walk.recorded == nil {
		return CatalogFile{}, false, nil
	}
	uid, gid := processOwner()
	f, err := a.writeVirtualFileAs(PxarExcludeCLIName, a.walk.recorded, IFREG|0o600, uid, gid, 0)
	return f, err == nil, err
}

// writePrelude writes the prelude of a split archive made with exclusion
// patterns, right after the format version, as the official client does.
func (a *PXARArchive) writePrelude() error {
	if !a.Split || a.walk.recorded == nil {
		return nil
	}
	body, err := pxarPreludeJSON(a.walk.recorded)
	if err != nil {
		return err
	}
	var hdr [16]byte
	binary.LittleEndian.PutUint64(hdr[:8], PXAR_PRELUDE)
	binary.LittleEndian.PutUint64(hdr[8:], uint64(16+len(body)))
	a.buffer.Write(hdr[:])
	a.buffer.Write(body)
	return nil
}

// WalkSummary is what a walk without a backup (Survey) found.
type WalkSummary struct {
	Files   int   // files and other entries that are not folders
	Folders int   // folders below the top
	Bytes   int64 // the size of the regular files
	// Excluded are the paths left out by choice (patterns, chattr +d);
	// Skipped says what else was not backed up and why (mount points,
	// system folders, unreadable folders).
	Excluded []string
	Skipped  []string
}

// Survey walks root with the archive's walk settings and reports what a
// backup would hold, without reading any file or writing anything: the
// command line's -dry-run, and its -progress count. onEntry, if set, sees
// each entry that would be backed up.
func (a *PXARArchive) Survey(root string, onEntry func(path string, info os.FileInfo)) (WalkSummary, error) {
	s := &PXARArchive{
		ExcludeList:      a.ExcludeList,
		ExcludeRoot:      a.ExcludeRoot,
		OneFileSystem:    a.OneFileSystem,
		IncludeDevices:   a.IncludeDevices,
		SkipLostAndFound: a.SkipLostAndFound,
		SkipNoDump:       a.SkipNoDump,
		OfficialPatterns: a.OfficialPatterns,
		OnNotice:         a.OnNotice,
		Split:            a.Split,
		root:             root,
	}
	var sum WalkSummary
	info, err := os.Lstat(OSPath(root))
	if err != nil {
		return sum, err
	}
	if err := s.beginWalk(root, info); err != nil {
		return sum, err
	}
	err = s.surveyDir(root, info, true, &sum, onEntry)
	sum.Excluded, sum.Skipped = s.ExcludedFiles, s.SkippedFiles
	return sum, err
}

func (a *PXARArchive) surveyDir(path string, info os.FileInfo, toplevel bool, sum *WalkSummary, onEntry func(string, os.FileInfo)) error {
	if !toplevel {
		skip, leave := a.enterDir(path, info)
		defer leave()
		if skip {
			return nil
		}
	}
	files, err := readDirSource(OSPath(path))
	if err != nil {
		if toplevel {
			return fmt.Errorf("cannot read backup root directory: %s: %w", path, err)
		}
		a.skip(fmt.Sprintf("Cannot read directory: %s (Error: %v)", path, err))
		return nil
	}
	defer a.readPxarExclude(path)()
	for _, f := range a.filterChildren(path, files) {
		child := filepath.Join(path, f.Name())
		fi, err := f.Info()
		if err != nil {
			a.skip(fmt.Sprintf("Cannot stat: %s (Error: %v)", child, err))
			continue
		}
		if f.IsDir() {
			if shouldSkipSystemFolderAt(f.Name(), path == a.root && IsVolumeRoot(a.logicalRoot())) {
				a.skip(fmt.Sprintf("System folder (auto-excluded): %s", child))
				continue
			}
			if isLinkEntry(child, fi) {
				a.skip(fmt.Sprintf("%s (skipped): %s", linkKind(fi), child))
				continue
			}
			sum.Folders++
			if onEntry != nil {
				onEntry(child, fi)
			}
			if err := a.surveyDir(child, fi, false, sum, onEntry); err != nil {
				return err
			}
			continue
		}
		if shouldSkipSystemFile(f.Name()) {
			a.skip(fmt.Sprintf("System file (auto-excluded): %s", child))
			continue
		}
		sum.Files++
		if fi.Mode().IsRegular() {
			sum.Bytes += fi.Size()
		}
		if onEntry != nil {
			onEntry(child, fi)
		}
	}
	return nil
}
