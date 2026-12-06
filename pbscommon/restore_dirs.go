package pbscommon

import (
	"fmt"
	"os"
	"runtime"
	"sort"
	"time"
)

// ApplyDirTimes sets each restored folder's recorded modification time once
// its contents are written (writing into a folder changes its time), deepest
// first. A folder that keeps its own time (KeepOwnTime) is left as it is.
// For restores that have no progress to show (the text-mode window); the
// app's own pass (gui/restore_dirtimes.go) also reports progress and logs.
func ApplyDirTimes(extracted []PXARExtractedFile) (applied, failed int) {
	var dirs []PXARExtractedFile
	for _, f := range extracted {
		if f.IsDir && !f.Skipped && !f.KeepOwnTime && (f.ModTimeSet || f.ModTime != 0) {
			dirs = append(dirs, f)
		}
	}
	sort.SliceStable(dirs, func(i, j int) bool { return len(dirs[i].Path) > len(dirs[j].Path) })
	for _, d := range dirs {
		t := time.Unix(d.ModTime, int64(d.ModNanos))
		if err := os.Chtimes(OSPath(d.Path), t, t); err != nil {
			failed++
		} else {
			applied++
		}
	}
	return applied, failed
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
	if opt.KeepNewTimes {
		return nil
	}
	var idx map[string]FileMetaEntry
	if meta != nil && opt.Created {
		idx = make(map[string]FileMetaEntry, len(meta.Entries))
		for _, e := range meta.Entries {
			if e.IsDir {
				idx[e.Path] = e
			}
		}
	}
	var dirs []folderTimeJob
	for _, f := range files {
		if !f.IsDir || f.Skipped || f.KeepOwnTime || f.Mode&os.ModeSymlink != 0 || !(f.ModTimeSet || f.ModTime != 0) {
			continue
		}
		j := folderTimeJob{path: f.Path, mod: time.Unix(f.ModTime, int64(f.ModNanos))}
		if e, ok := idx[f.ArchivePath]; ok && f.ArchivePath != "" {
			j.created, j.accessed = e.Created, e.Accessed
		}
		dirs = append(dirs, j)
	}
	sort.SliceStable(dirs, func(i, j int) bool { return len(dirs[i].path) > len(dirs[j].path) })
	return dirs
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
	if runtime.GOOS != "windows" {
		return 0, 0
	}
	for _, j := range folderTimeJobs(files, meta, opt) {
		if err := setFolderTimes(OSPath(j.path), j.mod, j.created, j.accessed); err != nil {
			failed++
		} else {
			applied++
		}
	}
	return applied, failed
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
func FinishDirs(extracted []PXARExtractedFile, owner bool) []string {
	var dirs []PXARExtractedFile
	for _, f := range extracted {
		if f.IsDir && !f.Skipped && !(f.Existed && f.KeepOwnTime) && !f.FixedPerms {
			dirs = append(dirs, f)
		}
	}
	sort.SliceStable(dirs, func(i, j int) bool { return len(dirs[i].Path) > len(dirs[j].Path) })
	var notes []string
	for _, d := range dirs {
		p := OSPath(d.Path)
		for _, n := range applyEntryXattrs(p, d.Meta, d.MetaOpts) {
			notes = append(notes, d.Path+": "+n)
		}
		if owner {
			ApplyDirMetadata(d.Path, d.RawMode, d.UID, d.GID)
		} else {
			applyDirMode(d.Path, d.RawMode, d.PrevMode, d.Unlocked)
		}
		for _, n := range applyEntrySecurity(p, d.Meta, d.MetaOpts) {
			notes = append(notes, d.Path+": "+n)
		}
	}
	return notes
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
	var list []PXARExtractedFile
	for _, f := range extracted {
		if f.Skipped || f.Meta == nil || f.Meta.Flags == 0 || !f.MetaOpts.Attributes {
			continue
		}
		if f.IsDir && (f.Existed && f.KeepOwnTime || f.FixedPerms) {
			continue
		}
		list = append(list, f)
	}
	sort.SliceStable(list, func(i, j int) bool { return len(list[i].Path) > len(list[j].Path) })
	var notes []string
	supported := uint64(0)
	if applyFlagsOS != nil {
		supported = applyFlagsSupported
	}
	// What this system cannot put back at all (Linux attributes such as
	// immutable on Windows) is one note for the whole restore, not one per
	// file.
	var lacking, lackingFlags uint64
	for _, f := range list {
		if left := f.Meta.Flags &^ supported; left != 0 {
			lacking++
			lackingFlags |= left
		}
		flags := f.Meta.Flags & supported
		if flags == 0 {
			continue
		}
		if err := applyFlagsOS(OSPath(f.Path), flags); err != nil {
			notes = append(notes, fmt.Sprintf("%s: file attributes (%s) not restored: %v", f.Path, FlagNames(flags), err))
		}
	}
	if lacking > 0 {
		notes = append(notes, fmt.Sprintf("File attributes (%s) of %d files and folders cannot be restored on %s",
			FlagNames(lackingFlags), lacking, runtime.GOOS))
	}
	return notes
}

// MetaNotes gathers what the restore could not apply of the entries' recorded
// details (PXARExtractedFile.MetaNotes), one line each with the path.
func MetaNotes(extracted []PXARExtractedFile) []string {
	var out []string
	for _, f := range extracted {
		for _, n := range f.MetaNotes {
			out = append(out, f.Path+": "+n)
		}
	}
	return out
}

// RelockDirs gives the folders an extraction opened to write into
// (PXARExtractedFile.Unlocked) their mode before the restore back, deepest
// first. A restore that does not call FinishDirs, or stops before it, calls
// it instead, so that no folder stays more open than it was.
func RelockDirs(extracted []PXARExtractedFile) {
	var dirs []PXARExtractedFile
	for _, f := range extracted {
		if f.Unlocked {
			dirs = append(dirs, f)
		}
	}
	sort.SliceStable(dirs, func(i, j int) bool { return len(dirs[i].Path) > len(dirs[j].Path) })
	for _, d := range dirs {
		relockDir(OSPath(d.Path), d.PrevMode)
	}
}
