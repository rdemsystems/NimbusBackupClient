package main

// Symbolic links and junctions in the folders of a machine Backup Set, for
// Undelete and Roll back and for Undo and Delete kept versions of a roll back.
// They work in the set's folders as an administrator, or as the service
// (SYSTEM, root), while the folders may belong to someone else, who could put
// a link in the place of a folder, or of the set's folder itself, between
// the preview and the run: what the run writes, moves or removes there would
// then land where the link leads (C:\Windows\System32, /etc). So:
//
//   - a set's folder that is a link, or is reached through one (a folder above
//     it), stops the scan, the preview and the run before anything is looked
//     at or changed (checkSetFolderLinks), and again just before the files are
//     moved and each restore starts (recheckSetFolders), as the folders chosen
//     for a run are (run_folders.go);
//   - below the set's folder, a file or folder with a link on the way
//     (linkOnTheWay) is left as it is, and named, and the run completes with
//     warnings: one the roll back would set aside, a file it or an undelete
//     would restore (narrowThroughLinks, asked again by the restore itself
//     before it writes each file: setLinkPlaceGuard), and what Undo puts back
//     or removes (linkCheckedDirs).
//
// A link that is itself an entry of the backup is made again as a link, as
// before, never followed: only the folders above it are looked at. The disk
// image's file list leaves links out, and the walk of a live folder never
// goes into one (walkLiveFolder). Folder Backup Sets are not changed here.

import (
	"fmt"
	"path/filepath"
	"strings"
)

// setFolderLinkProblem refuses the machine set's folder dir when it, or a
// folder above it, is a symbolic link or junction (linkInChain), or a
// volume mounted in a folder. A folder that is not there, or one this
// computer cannot look at, is not refused here: the walk and the restore meet
// the same answer of the system, and reach nothing through it.
func setFolderLinkProblem(dir string) error {
	clean := filepath.Clean(dir)
	p, mounted, err := linkInChain(clean)
	switch {
	case err != nil || p == "":
		return nil
	case mounted && p == clean:
		return fmt.Errorf("the Backup Set's folder %s is a volume mounted in a folder, where Undelete and Roll back do not work: edit the set to give a folder on a drive with a letter", quotePath(clean))
	case mounted:
		return fmt.Errorf("the Backup Set's folder %s is on %s, a volume mounted in a folder, where Undelete and Roll back do not work: edit the set to give a folder on a drive with a letter", quotePath(clean), quotePath(p))
	case p == clean:
		return fmt.Errorf("the Backup Set's folder %s is a symbolic link or junction, and Undelete and Roll back work through none: edit the set to give the folder it leads to", quotePath(clean))
	}
	return fmt.Errorf("the Backup Set's folder %s is reached through %s, a symbolic link or junction, and Undelete and Roll back work through none: edit the set to give the folder it leads to", quotePath(clean), quotePath(p))
}

// linkCheckedDirs are the folders of job below which nothing is written,
// moved or removed through a link (linkOnTheWay): the folders of a roll back
// of folders chosen for it being undone (runDirs), and every folder of a
// machine set (those chosen for a run included). None of a folder set's.
func linkCheckedDirs(job ScheduledJob) []string {
	dirs := append([]string(nil), job.runDirs...)
	if job.BackupType == "machine" {
		dirs = append(dirs, setWriteDirs(job, "")...)
	}
	return dirs
}

// checkSetFolderLinks is setFolderLinkProblem for each folder of the machine
// set job (nil for a folder set).
func checkSetFolderLinks(job ScheduledJob) error {
	if job.BackupType != "machine" {
		return nil
	}
	for _, d := range linkCheckedDirs(job) {
		if err := setFolderLinkProblem(d); err != nil {
			return err
		}
	}
	return nil
}

// recheckSetFolders checks the folders of job again just before they are
// walked, moved or written: those chosen for a run (recheckRunFolders), then
// every folder of a machine set (checkSetFolderLinks).
func recheckSetFolders(job ScheduledJob) error {
	if err := recheckRunFolders(job); err != nil {
		return err
	}
	return checkSetFolderLinks(job)
}

// setLinkOnTheWay is linkOnTheWay for the first of dirs that holds p ("" when
// none of them has a link on the way to it). p may be in the \\?\ form.
func setLinkOnTheWay(dirs []string, p string) string {
	clean := filepath.Clean(plainDrivePath(p))
	for _, d := range dirs {
		if why := linkOnTheWay(d, clean); why != "" {
			return why
		}
	}
	return ""
}

// plainDrivePath is p without the \\?\ before a drive letter (the long form
// pbscommon.OSPath gives), as the set's folders are written.
func plainDrivePath(p string) string {
	if strings.HasPrefix(p, `\\?\`) && len(p) >= 7 && isDriveLetter(p[4]) && p[5] == ':' && p[6] == '\\' {
		return p[4:]
	}
	return p
}

// setLinkPlaceGuard is the place guard (RestoreOptions.PlaceGuard) of an
// Undelete or Roll back of job: for a machine set, a place with a link on the
// way from one of its folders (setLinkOnTheWay) is refused, then place (who's
// own, nil for the app) is asked. The restore asks it when it first looks at
// an entry and again before it writes, so a folder swapped for a link during
// the run is not written through. It keeps nothing between calls. A folder
// set's restores get place as it is.
func setLinkPlaceGuard(job ScheduledJob, place func(string) string) func(string) string {
	dirs := linkCheckedDirs(job)
	if job.BackupType != "machine" || len(dirs) == 0 {
		return place
	}
	return func(fullPath string) string {
		if why := setLinkOnTheWay(dirs, fullPath); why != "" {
			return why
		}
		if place != nil {
			return place(fullPath)
		}
		return ""
	}
}

// narrowThroughLinks leaves out of the restore o, which puts files back in
// the folders of a machine set (o.ArchiveRoots), each file with a link on
// the way to it from its folder (linkOnTheWay), looked at just before the
// restore starts; skipped is told of each one with the reason. It reports
// whether any file is left: a restore of none is not run, as a restore
// without includes would restore everything.
func narrowThroughLinks(o *RestoreOptions, skipped func(path, why string)) bool {
	left := 0
	out := make(map[string][]string, len(o.ArchiveIncludes))
	for archive, rels := range o.ArchiveIncludes {
		root := o.ArchiveRoots[archive]
		var keep []string
		for _, rel := range rels {
			if root != "" {
				full := filepath.Join(root, filepath.FromSlash(rel))
				if why := linkOnTheWay(root, full); why != "" {
					skipped(full, why)
					continue
				}
			}
			keep = append(keep, rel)
		}
		if len(keep) > 0 {
			out[archive] = keep
			left += len(keep)
		}
	}
	o.ArchiveIncludes = out
	return left > 0
}

// linkSkipsLogged is how many of the files one run leaves as they were for a
// link on the way (noteLinkSkip) are named in the log; the debug log names
// every one.
const linkSkipsLogged = 20

// noteLinkSkip reports path, which a run of what ("Undelete", "Roll back")
// left as it was for why (a link on the way to it): in the debug log, and in
// the log while n, the number so far with this one, is at most
// linkSkipsLogged.
func noteLinkSkip(what, path, why string, n int) {
	line := fmt.Sprintf("%s: %s was not restored: %s", what, path, why)
	writeDebugLog(line)
	if n <= linkSkipsLogged {
		LogMessage("Restore", "warning", line, "", "", nil)
	}
}

// notRestoredWarning says how many files a run left as they were because a
// link or junction is on the way to them ("" for none).
func notRestoredWarning(n int) string {
	switch n {
	case 0:
		return ""
	case 1:
		return "1 file was not restored, as a symbolic link or junction is in the place of a folder on the way to it"
	}
	return fmt.Sprintf("%d files were not restored, as a symbolic link or junction is in the place of a folder on the way to them", n)
}
