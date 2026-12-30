package main

// Symbolic links and junctions in the folders of a machine Backup Set, for
// Undelete and Roll back and for Undo of a roll back. They work in the set's
// folders as an administrator, or as the service (SYSTEM, root), while the
// folders may belong to someone else, who could put a link in the place of a
// folder, or of the set's folder itself, between the preview and the run:
// what the run writes, moves or removes there would then land where the link
// leads (C:\Windows\System32, /etc). So:
//
//   - a set's folder that is a link, or is reached through one (a folder above
//     it), stops the scan, the preview and the run before anything is looked
//     at or changed (checkSetFolderLinks), and again just before the files are
//     moved and each restore starts (recheckSetFolders), as the folders chosen
//     for a run are (run_folders.go). A link above it that the system placed
//     where no user can change it is not refused (osPlacedLink);
//   - below the set's folder, a file or folder with a link on the way
//     (linkOnTheWay), or in its place, is left as it is, and named, and the
//     run completes with warnings: one the roll back would set aside, a file
//     or folder it or an undelete would restore (narrowThroughLinks, asked
//     again by the restore itself before it writes each one: setLinkGuard),
//     and what Undo puts back or removes (linkCheckedDirs). The preview of a
//     roll back and the scan of an undelete ask the same guard, and count
//     and name those files apart (previewLinks);
//   - while a restore runs, each set's folder must stay the folder it was when
//     the run started (setLinkGuard.rootChanged), so a folder above it swapped
//     for a link meanwhile is seen too.
//
// A link that is itself an entry of the backup is made again as a link, as
// before, never followed: only the folders above it are looked at, and where
// it leads is not judged here. The disk image's file list leaves links out,
// and the walk of a live folder never goes into one (walkLiveFolder). Folder
// Backup Sets are not changed here. Delete kept versions works only in the
// roll back's safety folders (safetyChainLink), so a set's folder that has
// become a link does not stop it.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"pbscommon"
)

// osPlacedLink reports whether the symbolic link or junction p (fi its
// Lstat) was placed by the system where no user can change it
// (systemPlacedLink, per system). A variable so the tests decide.
var osPlacedLink = systemPlacedLink

// setFolderLinkProblem refuses the machine set's folder dir when it, or a
// folder above it, is a symbolic link or junction (linkInChain), or a
// volume mounted in a folder, or cannot be looked at. A folder that is not
// there is not refused: the walk and the restore find nothing there.
func setFolderLinkProblem(dir string) error {
	clean := filepath.Clean(dir)
	p, mounted, err := linkInChain(clean)
	switch {
	case err != nil:
		return fmt.Errorf("the Backup Set's folder %s cannot be checked, as %s cannot be looked at (%v): Undelete and Roll back do not work in a folder that cannot be checked", quotePath(clean), quotePath(p), err)
	case p == "":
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

// plainDrivePath is p without the \\?\ before a drive letter, and with
// \\?\UNC\ given as \\ (the long forms pbscommon.OSPath gives), as the set's
// folders are written.
func plainDrivePath(p string) string {
	if strings.HasPrefix(p, `\\?\`) && len(p) >= 7 && isDriveLetter(p[4]) && p[5] == ':' && p[6] == '\\' {
		return p[4:]
	}
	if len(p) > 8 && strings.EqualFold(p[:8], `\\?\UNC\`) {
		return `\\` + p[8:]
	}
	return p
}

// linkInPlaceTail ends the reason linkInPlaceOf gives, by which the run
// knows it (setLinkGuard.expected).
const linkInPlaceTail = ", and nothing is restored through one or over one in the folders of a Backup Set"

// linkInPlaceOf says why nothing is restored at p, a file or folder that a
// restore in the folders of a machine set makes or has made: a symbolic link
// or junction is in its place, and what is written there, or the details put
// on it, would land where that leads. "" when there is none, or p is not
// there, or cannot be looked at (the change meets that answer itself).
func linkInPlaceOf(p string) string {
	fi, err := os.Lstat(pbscommon.OSPath(p))
	if err != nil || !pbscommon.IsLinkEntry(p, fi) {
		return ""
	}
	return fmt.Sprintf("%s is a symbolic link or junction in the place of what is restored there%s", plainDrivePath(p), linkInPlaceTail)
}

// noLinksInPlaceGuard is guard (nil: none) for the passes after a restore
// with NoLinksInPlace (folder times, details, owners): a folder or file of
// extracted that is a link now (linkInPlaceOf) is refused too, unless it is
// one the restore made as a link (an entry of the backup that is one).
func noLinksInPlaceGuard(extracted pbscommon.RestoredFiles, guard func(string) string) func(string) string {
	if extracted == nil {
		return guard
	}
	made := map[string]bool{}
	_ = extracted.Each(func(_ int, f *pbscommon.PXARExtractedFile) bool {
		if !f.Skipped && f.Mode&os.ModeSymlink != 0 {
			made[pathKey(f.Path)] = true
		}
		return true
	})
	return func(p string) string {
		if guard != nil {
			if why := guard(p); why != "" {
				return why
			}
		}
		if made[pathKey(p)] {
			return ""
		}
		return linkInPlaceOf(p)
	}
}

// setLinkGuard is what an Undelete or Roll back in the folders of a machine
// set asks before it writes: the place guard (Place), which refuses a place
// with a link on the way from one of the set's folders, or below a set's
// folder that is no longer the one the run started with, and then asks who's
// own guard; which of its answers leave a file out as expected, with a
// warning, not as failed (Expected); and the guard for where a restored link
// leads (Target), which is who's own only. For a folder set it adds nothing.
type setLinkGuard struct {
	dirs  []string            // the folders, cleaned (linkCheckedDirs)
	place func(string) string // who's own guard (nil for the app)

	mu sync.Mutex
	// ids are the identities of dirs (readFolderID) when the run started,
	// or when the restore first found them there (nil: not there yet).
	ids []*folderID
	// links are the answers given for a link on the way, or a folder
	// replaced by another.
	links map[string]bool
}

// folderID is what tells one folder from another on this computer: the
// device and inode, or on Windows the volume serial number and the file ID
// (fileHi its high 64 bits, where the file system has 128 bit IDs).
type folderID struct {
	volume, file uint64
	fileHi       uint64 //nolint:unused // set only on Windows; compared with the rest
}

// newSetLinkGuard is the setLinkGuard of a run of job by who (place: who's
// own place guard). The identity of each of the set's folders is read now,
// once for the run: the restore, the moves and Undo must find each the same
// folder later (rootChanged). A folder whose identity cannot be read, or
// that is a link, refuses the run; one that is not there is taken when it
// is first found.
func newSetLinkGuard(job ScheduledJob, place func(string) string) (*setLinkGuard, error) {
	g := &setLinkGuard{place: place, links: map[string]bool{}}
	if job.BackupType != "machine" {
		return g, nil
	}
	for _, d := range linkCheckedDirs(job) {
		clean := filepath.Clean(d)
		id, link, err := readFolderID(clean)
		switch {
		case link:
			return nil, fmt.Errorf("the Backup Set's folder %s is a symbolic link or junction, and Undelete and Roll back work through none: edit the set to give the folder it leads to", quotePath(clean))
		case err != nil && !os.IsNotExist(err):
			return nil, fmt.Errorf("the Backup Set's folder %s cannot be checked (%v): Undelete and Roll back do not work in a folder that cannot be checked", quotePath(clean), err)
		}
		var known *folderID
		if err == nil {
			known = &id
		}
		g.dirs = append(g.dirs, clean)
		g.ids = append(g.ids, known)
	}
	return g, nil
}

// Place is the place guard to give the restore (RestoreOptions.PlaceGuard):
// place itself for a folder set's restore. nil for a nil guard (not made
// yet), as Target and Expected.
func (g *setLinkGuard) Place() func(string) string {
	switch {
	case g == nil:
		return nil
	case len(g.dirs) == 0:
		return g.place
	}
	return g.refuse
}

// Target is the guard for where a restored link leads
// (RestoreOptions.LinkTargetGuard): who's own only, as the links of the
// backup are made again wherever they lead. nil for a folder set's restore
// (place is asked there, as before).
func (g *setLinkGuard) Target() func(string) string {
	switch {
	case g == nil || len(g.dirs) == 0:
		return nil
	case g.place == nil:
		return func(string) string { return "" }
	}
	return g.place
}

// Expected is RestoreOptions.ExpectedSkip: true for an answer of the guard
// for a link or a changed folder, and for linkInPlaceOf's. nil for a folder
// set's restore.
func (g *setLinkGuard) Expected() func(why string) bool {
	if g == nil || len(g.dirs) == 0 {
		return nil
	}
	return func(why string) bool {
		if strings.HasSuffix(why, linkInPlaceTail) {
			return true
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		return g.links[why]
	}
}

// refuse says why nothing may be written at fullPath (check), then asks
// who's own guard. "" lets it be written. The restore asks when it first
// looks at an entry and again right before it writes, so a folder swapped
// for a link during the run is not written through.
func (g *setLinkGuard) refuse(fullPath string) string {
	if why, _ := g.check(fullPath); why != "" {
		return why
	}
	if g != nil && g.place != nil {
		return g.place(fullPath)
	}
	return ""
}

// check says why nothing may be written, moved or removed at fullPath (which
// may be in the \\?\ form), with link set when the reason is a symbolic link
// or junction, or a set's folder replaced by another: the set's folder that
// holds it is not the one the run started with (rootChanged, its identity
// read once for this call), or a folder between that and fullPath is a link
// or cannot be looked at (linkOnTheWayOf). Only a link answer leaves a file
// out as expected (Expected): a folder that cannot be looked at, or is gone,
// is an ordinary failure. The paths are looked at, not held open: a link
// swapped in at the very moment between this answer and the change it
// allows can still be followed, and asking before each change keeps that
// moment short.
func (g *setLinkGuard) check(fullPath string) (why string, link bool) {
	_, why, link = g.checkAt(fullPath)
	return why, link
}

// checkAt is check, with at the folder it answers for: the link or folder on
// the way (linkOnTheWayAt), or the set's folder whose identity has changed.
func (g *setLinkGuard) checkAt(fullPath string) (at, why string, link bool) {
	if g == nil {
		return "", "", false
	}
	clean := filepath.Clean(plainDrivePath(fullPath))
	for i, d := range g.dirs {
		if !pathWithin(clean, d) {
			continue
		}
		at = d
		why, link = g.rootChanged(i)
		if why == "" {
			at, why, link = linkOnTheWayAt(d, clean)
		}
		if why != "" {
			if link {
				g.mu.Lock()
				g.links[why] = true
				g.mu.Unlock()
			}
			return at, why, link
		}
	}
	return "", "", false
}

// rootChanged says why nothing may be written below the folder dirs[i], its
// identity read once (readFolderID): it is a link now, or another folder
// than when the run started (moved or replaced, perhaps a folder above it
// by a link), link set then; or it is gone, or cannot be looked at, link
// not set. A folder that was not there when the run started is looked at
// whole, up to the root of its drive, each time until it is found
// (setFolderChain): a link put in the place of a folder above it would have
// it made, or found, where that leads. When it is found (made by the
// restore or by Undo) its identity is taken, and the folders above it are
// looked at once more after that, so what is taken is the folder in its
// own place.
func (g *setLinkGuard) rootChanged(i int) (why string, link bool) {
	d := g.dirs[i]
	g.mu.Lock()
	unseen := g.ids[i] == nil
	g.mu.Unlock()
	if unseen {
		if why, link := setFolderChain(d); why != "" {
			return why, link
		}
	}
	id, isLink, err := readFolderID(d)
	g.mu.Lock()
	defer g.mu.Unlock()
	was := g.ids[i]
	switch {
	case isLink:
		return fmt.Sprintf("%s is now a symbolic link or junction, so nothing is changed in it", d), true
	case err != nil && os.IsNotExist(err) && was == nil:
		return "", false
	case err != nil && os.IsNotExist(err):
		return fmt.Sprintf("%s is gone since this run started, so nothing is changed in it", d), false
	case err != nil:
		return fmt.Sprintf("%s cannot be checked (%v), so nothing is changed in it", d, err), false
	case was == nil:
		if why, link := setFolderChain(d); why != "" {
			return why, link
		}
		g.ids[i] = &id
		return "", false
	case *was != id:
		return fmt.Sprintf("%s is not the folder this run started with (it, or a folder above it, has been replaced, perhaps by a symbolic link or junction), so nothing is changed in it", d), true
	}
	return "", false
}

// setFolderChain says why nothing may be changed in the set's folder dir,
// looked at with the folders above it up to the root of its drive
// (linkInChain): it or one of them is a link or a volume mounted in a
// folder, link set then, or one cannot be looked at. "" when none.
func setFolderChain(dir string) (why string, link bool) {
	p, mounted, err := linkInChain(dir)
	switch {
	case err != nil:
		return fmt.Sprintf("%s cannot be checked (%v), so nothing is changed in the Backup Set's folder %s", p, err, dir), false
	case p == "":
		return "", false
	case mounted:
		return fmt.Sprintf("the Backup Set's folder %s is reached through %s, a volume mounted in a folder, so nothing is changed in it", dir, p), true
	case p == dir:
		return fmt.Sprintf("the Backup Set's folder %s is a symbolic link or junction, so nothing is changed in it", dir), true
	}
	return fmt.Sprintf("the Backup Set's folder %s is reached through %s, a symbolic link or junction, so nothing is changed in it", dir, p), true
}

// narrowThroughLinks leaves out of the restore o, which puts files back in
// the folders of a machine set (o.ArchiveRoots), each file or folder with a
// link on the way to it from its folder (linkOnTheWay), or in its place
// (linkInPlaceOf), looked at just before the restore starts; skipped is told
// of each one with the reason. It reports whether any is left: a restore of
// none is not run, as a restore without includes would restore everything.
func narrowThroughLinks(o *RestoreOptions, skipped func(path, why string)) bool {
	left := 0
	out := make(map[string][]string, len(o.ArchiveIncludes))
	for archive, rels := range o.ArchiveIncludes {
		root := o.ArchiveRoots[archive]
		var keep []string
		for _, rel := range rels {
			if root != "" {
				full := filepath.Join(root, filepath.FromSlash(rel))
				why := linkOnTheWay(root, full)
				if why == "" {
					why = linkInPlaceOf(full)
				}
				if why != "" {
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

// eachLinkSkip calls fn with each entry of extracted that the restore left
// out as the guard expects (setLinkGuard.Expected: a link on the way, or in
// its place), with the reason.
func eachLinkSkip(extracted []pbscommon.PXARExtractedFile, expected func(why string) bool, fn func(path, why string)) {
	if expected == nil {
		return
	}
	for _, f := range extracted {
		if f.Skipped && expected(f.SkipReason()) {
			fn(f.Path, f.SkipReason())
		}
	}
}

// previewLinks says, for the preview of a roll back and the scan of an
// undelete, which files the run would leave as they are because of a
// symbolic link or junction, so the preview counts what the run does: the
// run's own guard (setLinkGuard.check) for each file, and for a file to be
// restored also a link in its place (linkInPlaceOf), as narrowThroughLinks
// asks. Only a link answer counts: a folder that cannot be looked at fails
// the file in the run, and is not said here. The answer for the way to a
// file is kept by its folder, so a folder of many files below a link is
// looked at once. A nil previewLinks (a folder set's) finds none.
type previewLinks struct {
	g     *setLinkGuard
	byDir map[string]string // pathKey of a folder: the link on the way to its files, "" none
}

// previewLinksListed is how many of the links found a preview names.
const previewLinksListed = 20

// newPreviewLinks is the previewLinks of job: nil for a folder set. The
// identities of the set's folders are read now (newSetLinkGuard), and its
// error is the run's.
func newPreviewLinks(job ScheduledJob) (*previewLinks, error) {
	if job.BackupType != "machine" {
		return nil, nil
	}
	g, err := newSetLinkGuard(job, nil)
	if err != nil {
		return nil, err
	}
	return &previewLinks{g: g, byDir: map[string]string{}}, nil
}

// at is the symbolic link or junction for which the run leaves full as it
// is ("" for none). restored: full is a file the run would restore, where a
// link in its place stops it too.
func (l *previewLinks) at(full string, restored bool) string {
	if l == nil {
		return ""
	}
	dir := pathKey(filepath.Dir(full))
	link, seen := l.byDir[dir]
	if !seen {
		// The way to full is the way to every file of its folder: the guard
		// looks at the folders above full, never at full itself.
		at, _, isLink := l.g.checkAt(full)
		if isLink {
			link = plainDrivePath(at)
		}
		l.byDir[dir] = link
	}
	if link == "" && restored && linkInPlaceOf(full) != "" {
		link = plainDrivePath(full)
	}
	return link
}

// addLink adds link to links, the first previewLinksListed links found, each
// once.
func addLink(links []string, link string) []string {
	if link == "" || len(links) >= previewLinksListed {
		return links
	}
	for _, l := range links {
		if pathKey(l) == pathKey(link) {
			return links
		}
	}
	return append(links, link)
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

// notRestoredWarning says how many files and folders a run left as they were
// because a link or junction is on the way to them, or in their place ("" for
// none).
func notRestoredWarning(n int) string {
	switch n {
	case 0:
		return ""
	case 1:
		return "1 file or folder was not restored, as a symbolic link or junction is on the way to it or in its place"
	}
	return fmt.Sprintf("%d files or folders were not restored, as a symbolic link or junction is on the way to them or in their place", n)
}

// linkLeftWarning says how many files a roll back left as they are, not set
// aside and not rolled back, because a link or junction is on the way to
// them ("" for none).
func linkLeftWarning(n int) string {
	switch n {
	case 0:
		return ""
	case 1:
		return "1 file was left as it is and not rolled back, as a symbolic link or junction is on the way to it"
	}
	return fmt.Sprintf("%d files were left as they are and not rolled back, as a symbolic link or junction is on the way to them", n)
}
