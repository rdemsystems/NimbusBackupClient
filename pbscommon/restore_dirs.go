package pbscommon

import (
	"fmt"
	"os"
	"runtime"
	"sort"
	"time"
)

// The passes below read the restore's list once, in order, and keep only what
// they act on (the folders, the entries with attributes): the list itself may
// be on disk (ExtractedList). Each has a form for a slice, as before, and one
// for any list (the name ending in Of), which also returns a failure to read
// the list back.

// ApplyDirTimes sets each restored folder's recorded modification time once
// its contents are written (writing into a folder changes its time), deepest
// first. A folder that keeps its own time (KeepOwnTime) is left as it is.
// For restores that have no progress to show (the text-mode window); the
// app's own pass (gui/restore_dirtimes.go) also reports progress and logs.
func ApplyDirTimes(extracted []PXARExtractedFile) (applied, failed int) {
	applied, failed, _ = ApplyDirTimesOf(FileSlice(extracted))
	return applied, failed
}

// ApplyDirTimesOf is ApplyDirTimes for any list.
func ApplyDirTimesOf(extracted RestoredFiles) (applied, failed int, err error) {
	dirs, err := DirsForTimes(extracted)
	if err != nil {
		return 0, 0, err
	}
	guard := placeGuardOf(extracted)
	for _, d := range dirs {
		if guardAsk(guard, d.Path) != "" {
			failed++
			continue
		}
		t := time.Unix(d.ModTime, int64(d.ModNanos))
		if err := os.Chtimes(OSPath(d.Path), t, t); err != nil {
			failed++
		} else {
			applied++
		}
	}
	return applied, failed, nil
}

// DirsForTimes lists the folders whose recorded time the folder times pass
// sets, deepest first.
func DirsForTimes(extracted RestoredFiles) ([]PXARExtractedFile, error) {
	return deepestFirst(extracted, func(f *PXARExtractedFile) bool {
		return f.IsDir && !f.Skipped && !f.KeepOwnTime && (f.ModTimeSet || f.ModTime != 0)
	})
}

// deepestFirst copies the records keep is true for, the longest path first.
func deepestFirst(files RestoredFiles, keep func(f *PXARExtractedFile) bool) ([]PXARExtractedFile, error) {
	var out []PXARExtractedFile
	err := files.Each(func(_ int, f *PXARExtractedFile) bool {
		if keep(f) {
			out = append(out, *f)
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool { return len(out[i].Path) > len(out[j].Path) })
	return out, nil
}

// folderTimeJob is one folder's times for the last pass.
type folderTimeJob struct {
	path string
	mod  time.Time
	// created and accessed are FILETIMEs from the side-car, 0 when not recorded
	// or not to be put back.
	created, accessed int64
}

// folderTimeJobs lists the folders whose times the last pass sets, deepest
// first: every folder the restore wrote (or, for an in-place restore, the
// original top folder) that does not keep its own time. meta (may be nil) gives
// the creation and last access times, put back only with opt.Created.
func folderTimeJobs(files []PXARExtractedFile, meta *BackupFileMeta, opt FileMetaApplyOptions) []folderTimeJob {
	jobs, _ := folderTimeJobsOf(FileSlice(files), meta, opt)
	return jobs
}

func folderTimeJobsOf(files RestoredFiles, meta *BackupFileMeta, opt FileMetaApplyOptions) ([]folderTimeJob, error) {
	if opt.KeepNewTimes {
		return nil, nil
	}
	// The folders' recorded times by path (a copy of each whole entry took
	// much more memory with millions of them).
	type times struct{ created, accessed int64 }
	var idx map[string]times
	if meta != nil && opt.Created {
		idx = map[string]times{}
		if err := meta.EachEntry(func(e *FileMetaEntry) bool {
			if e.IsDir {
				idx[e.Path] = times{e.Created, e.Accessed}
			}
			return true
		}); err != nil {
			return nil, err
		}
	}
	var dirs []folderTimeJob
	err := files.Each(func(_ int, f *PXARExtractedFile) bool {
		if !f.IsDir || f.Skipped || f.KeepOwnTime || f.Mode&os.ModeSymlink != 0 || !(f.ModTimeSet || f.ModTime != 0) {
			return true
		}
		j := folderTimeJob{path: f.Path, mod: time.Unix(f.ModTime, int64(f.ModNanos))}
		if e, ok := idx[f.ArchivePath]; ok && f.ArchivePath != "" {
			j.created, j.accessed = e.created, e.accessed
		}
		dirs = append(dirs, j)
		return true
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(dirs, func(i, j int) bool { return len(dirs[i].path) > len(dirs[j].path) })
	return dirs, nil
}

// ApplyFolderTimesLast sets every restored folder's modification time, and on
// Windows its last access and creation time too (opt.Created, from meta), as the
// very last step of a restore. Anything done to a folder after its times were
// set changes them again: a short (8.3) name, object ID, case flag or stream
// given to something inside it, a file made in it, its own permissions. So the
// restore runs this after every other step (the command line, the text window
// and the app alike). It does nothing on other systems, whose folder times the
// earlier pass (ApplyDirTimes) leaves final, and with opt.KeepNewTimes. A
// failure on one folder is counted, never fatal.
func ApplyFolderTimesLast(files []PXARExtractedFile, meta *BackupFileMeta, opt FileMetaApplyOptions) (applied, failed int) {
	applied, failed, _ = ApplyFolderTimesLastOf(FileSlice(files), meta, opt)
	return applied, failed
}

// ApplyFolderTimesLastOf is ApplyFolderTimesLast for any list.
func ApplyFolderTimesLastOf(files RestoredFiles, meta *BackupFileMeta, opt FileMetaApplyOptions) (applied, failed int, err error) {
	if runtime.GOOS != "windows" {
		return 0, 0, nil
	}
	jobs, err := folderTimeJobsOf(files, meta, opt)
	if err != nil {
		return 0, 0, err
	}
	guard := placeGuardOf(files)
	for _, j := range jobs {
		if guardAsk(guard, j.path) != "" {
			failed++
			continue
		}
		if err := setFolderTimes(OSPath(j.path), j.mod, j.created, j.accessed); err != nil {
			failed++
		} else {
			applied++
		}
	}
	return applied, failed, nil
}

// FinishDirs applies the restored folders' recorded mode (and, with owner,
// their owner) once their contents are written, deepest first, so that a
// read-only folder does not stop its own restore. Every restore path calls
// it after extracting (the app's Restore, Undelete and Roll back).
//
// With owner, a root restore on Unix, it puts back the owner and the full
// mode, setuid, setgid and sticky included (ApplyDirMetadata). Otherwise it
// applies the permission bits only, and never opens a folder more than it
// already is (ApplyDirMode): a private 0700 folder comes back 0700, and a
// 0777 folder from a Windows backup stays at the default 0755. A folder the
// extraction had to open to write into (PXARExtractedFile.Unlocked, such as
// a 0555 folder put back by an earlier restore) is measured against its
// mode before the restore, so it is 0555 again.
//
// A folder that was already there and keeps its own time (an ancestor of
// the selection, or a folder the restore may not overwrite) is left as it
// is, and so is one from an archive that records no real permissions
// (FixedPerms). Failures are ignored: the content is already on disk.
//
// A folder's details recorded in the archive (PXARExtractedFile.Meta) are
// applied here too, as the official client applies them when it leaves a
// folder (extract.rs leave_directory): its extended attributes before its
// mode, its ACL (default ACL included), file capabilities and project id
// after it. Only now, so files written into it did not inherit its default
// ACL. The returned notes say what could not be applied, one per line with
// the folder's path; file attributes come later (ApplyEntryFlags).
//
// A folder in Synology ACL mode (KeepACLMode) gets its owner but no mode,
// unless the extraction had to open it (Unlocked), which took it out of ACL
// mode: then its recorded mode, and the side-car pass puts it back in ACL
// mode with its archive bits.
func FinishDirs(extracted []PXARExtractedFile, owner bool) []string {
	notes, _ := FinishDirsOf(FileSlice(extracted), owner)
	return notes
}

// FinishDirsOf is FinishDirs for any list.
func FinishDirsOf(extracted RestoredFiles, owner bool) ([]string, error) {
	dirs, err := deepestFirst(extracted, func(f *PXARExtractedFile) bool {
		return f.IsDir && !f.Skipped && !(f.Existed && f.KeepOwnTime) && !f.FixedPerms
	})
	if err != nil {
		return nil, err
	}
	var notes []string
	guard := placeGuardOf(extracted)
	for _, d := range dirs {
		// Asked right before: the folder may have been swapped for a link
		// since it was made (WithPlaceGuard).
		if why := guardAsk(guard, d.Path); why != "" {
			notes = append(notes, d.Path+": its details, mode and owner are not set: "+why)
			continue
		}
		p := OSPath(d.Path)
		for _, n := range applyEntryXattrs(p, d.Meta, d.MetaOpts) {
			notes = append(notes, d.Path+": "+n)
		}
		raw := d.RawMode
		if d.KeepACLMode || d.SynoClosed {
			// In Synology ACL mode: 000 whatever its recorded mode
			// (synoClosedMode), until the side-car pass sets its bits.
			raw = synoClosedMode(raw)
		}
		switch {
		case d.KeepACLMode && owner:
			chownLink(d.Path, d.UID, d.GID) // no chmod: it stays in Synology ACL mode
		case d.KeepACLMode && d.Unlocked:
			// Opening it took it out of ACL mode: closed again, and the
			// side-car pass sets its archive bits (filemeta_syno_linux.go).
			applyDirMode(d.Path, raw, d.PrevMode, true)
		case d.KeepACLMode:
		case owner:
			ApplyDirMetadata(d.Path, raw, d.UID, d.GID)
		default:
			applyDirMode(d.Path, raw, d.PrevMode, d.Unlocked)
		}
		for _, n := range applyEntrySecurity(p, d.Meta, d.MetaOpts) {
			notes = append(notes, d.Path+": "+n)
		}
	}
	return notes, nil
}

// ApplyEntryFlags sets the recorded file attributes (immutable, append-only,
// no-dump and the others, and FAT attributes) of every restored file and
// folder, deepest first. It is the last step of a restore: an immutable or
// append-only file or folder cannot be changed afterwards, not even to add a
// hard link to it (official: metadata.rs apply runs apply_flags last). Unlike
// the official client, whose default restore flags leave no-dump out, no-dump
// is set back too, so the restored tree is the same as the source. Only
// entries restored with Attributes on (SetRestoreDetails) are touched; the
// notes say what could not be set.
func ApplyEntryFlags(extracted []PXARExtractedFile) []string {
	notes, _ := ApplyEntryFlagsOf(FileSlice(extracted))
	return notes
}

// ApplyEntryFlagsOf is ApplyEntryFlags for any list. A file the details pass
// left with these very attributes (flagMarks) is not looked at again.
func ApplyEntryFlagsOf(extracted RestoredFiles) ([]string, error) {
	var notes []string
	supported := uint64(0)
	if applyFlagsOS != nil {
		supported = applyFlagsSupported
	}
	// What this system cannot put back at all (Linux attributes such as
	// immutable on Windows) is one note for the whole restore, not one per
	// file.
	var lacking, lackingFlags uint64
	guard := placeGuardOf(extracted)
	apply := func(path string, recorded uint64, done bool) {
		if left := recorded &^ supported; left != 0 {
			lacking++
			lackingFlags |= left
		}
		flags := recorded & supported
		if flags == 0 || done {
			return
		}
		if why := guardAsk(guard, path); why != "" {
			notes = append(notes, fmt.Sprintf("%s: file attributes (%s) not set: %s", path, FlagNames(flags), why))
			return
		}
		if err := applyFlagsOS(OSPath(path), flags); err != nil {
			notes = append(notes, fmt.Sprintf("%s: file attributes (%s) not restored: %v", path, FlagNames(flags), err))
		}
	}
	// A file's attributes are set as the list is read: nothing else in the
	// restore changes it afterwards. A folder's wait until everything in it
	// has its own (an immutable folder takes no more changes), so only the
	// folders are kept, with just their path and attributes: a copy of every
	// record took 750 MB for 2 million files whose FAT attributes are recorded.
	type dirFlags struct {
		path  string
		flags uint64
	}
	var dirs []dirFlags
	marked := flagsMarked(extracted)
	err := extracted.Each(func(i int, f *PXARExtractedFile) bool {
		if f.Skipped || f.Meta == nil || f.Meta.Flags == 0 || !f.MetaOpts.Attributes {
			return true
		}
		switch {
		case !f.IsDir:
			apply(f.Path, f.Meta.Flags, marked(i))
		case !(f.Existed && f.KeepOwnTime || f.FixedPerms):
			dirs = append(dirs, dirFlags{f.Path, f.Meta.Flags})
		}
		return true
	})
	if err != nil {
		return notes, err
	}
	sort.SliceStable(dirs, func(i, j int) bool { return len(dirs[i].path) > len(dirs[j].path) })
	for _, d := range dirs {
		apply(d.path, d.flags, false)
	}
	if lacking > 0 {
		notes = append(notes, fmt.Sprintf("File attributes (%s) of %d files and folders cannot be restored on %s",
			FlagNames(lackingFlags), lacking, runtime.GOOS))
	}
	return notes, nil
}

// MetaNotes gathers what the restore could not apply of the entries' recorded
// details (PXARExtractedFile.MetaNotes), one line each with the path.
func MetaNotes(extracted []PXARExtractedFile) []string {
	out, _ := MetaNotesOf(FileSlice(extracted))
	return out
}

// MetaNotesOf is MetaNotes for any list.
func MetaNotesOf(extracted RestoredFiles) ([]string, error) {
	var out []string
	err := extracted.Each(func(_ int, f *PXARExtractedFile) bool {
		for _, n := range f.MetaNotes() {
			out = append(out, f.Path+": "+n)
		}
		return true
	})
	return out, err
}

// RelockDirs gives the folders an extraction opened to write into
// (PXARExtractedFile.Unlocked) their mode before the restore back, deepest
// first. A restore that does not call FinishDirs, or stops before it, calls
// it instead, so that no folder stays more open than it was.
func RelockDirs(extracted []PXARExtractedFile) {
	_ = RelockDirsOf(FileSlice(extracted))
}

// RelockDirsOf is RelockDirs for any list.
func RelockDirsOf(extracted RestoredFiles) error {
	dirs, err := deepestFirst(extracted, func(f *PXARExtractedFile) bool { return f.Unlocked })
	guard := placeGuardOf(extracted)
	for _, d := range dirs {
		if guardAsk(guard, d.Path) != "" {
			continue
		}
		relockDir(OSPath(d.Path), d.PrevMode)
	}
	return err
}
