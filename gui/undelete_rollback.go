package main

// Undelete (bring back files that are in a Backup Set's snapshots but gone
// from disk) and Roll back (put a Backup Set's folders back as a snapshot has
// them). Both compare snapshots with the live folders (set_compare.go,
// set_index.go) and then restore a list of files with RestoreSnapshotInline.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"pbscommon"
)

// ---- scan progress and cancel ---------------------------------------------

// setScans are the running Undelete scans and Roll back previews, each with
// its own stop flag and its owner (scanOwner): a stop reaches its owner's
// scans only, never another person's.
var setScans = struct {
	sync.Mutex
	m map[*atomic.Bool]string
}{m: map[*atomic.Bool]string{}}

// webScanSlots limits the scans and previews from the web page running at
// once: each walks a set's folders.
var webScanSlots = make(chan struct{}, 2)

// errWebScansBusy: the web page's scans are all taken.
var errWebScansBusy = errors.New("two scans or previews from the web page are running already: try again when one has finished")

// scanOwner is whose a scan is: the app's, or a web account's.
func scanOwner(who actor) string {
	if who.Web {
		return "web:" + who.Account
	}
	return "app"
}

// startSetScan registers a scan of who: cancelled reports its own stop,
// done ends it. From the web page it takes one of webScanSlots, or is
// refused with errWebScansBusy.
func startSetScan(who actor) (cancelled func() bool, done func(), err error) {
	if who.Web {
		select {
		case webScanSlots <- struct{}{}:
		default:
			return nil, nil, errWebScansBusy
		}
	}
	flag := new(atomic.Bool)
	setScans.Lock()
	setScans.m[flag] = scanOwner(who)
	setScans.Unlock()
	return flag.Load, func() {
		setScans.Lock()
		delete(setScans.m, flag)
		setScans.Unlock()
		if who.Web {
			<-webScanSlots
		}
	}, nil
}

// cancelSetScans stops the running scans of who.
func cancelSetScans(who actor) {
	owner := scanOwner(who)
	setScans.Lock()
	defer setScans.Unlock()
	for f, o := range setScans.m {
		if o == owner {
			f.Store(true)
		}
	}
}

// CancelSetScan stops the app's running Undelete scan or Roll back preview.
func (a *App) CancelSetScan() { cancelSetScans(appActor) }

// In the service they go to the web page (emitEvent).
func (a *App) scanProgress(phase, detail string, done, total int) {
	if a.ctx == nil {
		return
	}
	a.emitEvent("setscan:progress", map[string]interface{}{
		"phase": phase, "detail": detail, "done": done, "total": total,
	})
}

// ListSetSnapshots returns a folder Backup Set's snapshots, newest first.
func (a *App) ListSetSnapshots(jobID string) ([]SetSnapshot, error) {
	return a.listSetSnapshotsRunFor(appActor, jobID, nil)
}

// listSetSnapshotsRunFor is ListSetSnapshots for the folders chosen for a
// run of who (setJobForRun; none: the set's own): the snapshots holding the
// disks of those folders.
func (a *App) listSetSnapshotsRunFor(who actor, jobID string, folders []string) ([]SetSnapshot, error) {
	job, _, err := a.setJobForRun(who, jobID, folders)
	if err != nil {
		return nil, err
	}
	cfg, err := a.resolvePBS(job.PBSServerID)
	if err != nil {
		return nil, err
	}
	return listSetSnapshots(cfg, job)
}

// liveFolders walks every folder of a set. The progress events carry the
// number of files and folders found so far and, as an estimate of the total,
// how many the snapshot idx has for that folder (0 when unknown). A folder
// the logged in user may not open is marked NotOpened and the others are
// still walked; only when none of them opens is that an error.
func (a *App) liveFolders(job ScheduledJob, idx snapshotIndex, snap SetSnapshot, cancel func() bool) (map[string]*LiveIndex, error) {
	// A machine set's folder that is a symbolic link or junction, or is
	// reached through one, is not walked (set_folder_links.go): the scan,
	// the preview and the roll back stop here.
	if err := checkSetFolderLinks(job); err != nil {
		return nil, err
	}
	out := map[string]*LiveIndex{}
	folders := setFoldersOf(job)
	var notOpened []string
	for _, f := range folders {
		dir := f.Dir
		expected := len(idx[archiveFor(snap, f.Base)])
		report := func(n int) { a.scanProgress("walk", dir, n, expected) }
		report(0)
		// A machine set's file list comes from the disk image, which leaves
		// links out; a folder set's archive keeps them where its backup does.
		keepLinks := pbscommon.KeepsSymlinks && job.BackupType != "machine"
		li, err := walkLive(f.Dir, job.ExcludeList, keepLinks, cancel, report)
		if err != nil && job.runFolders && os.IsNotExist(err) {
			// A folder chosen for this run that is gone altogether: all the
			// backup has there is missing (checkRunFolders let it through).
			li, err = &LiveIndex{Root: filepath.Clean(f.Dir)}, nil
		}
		if err != nil {
			if errors.Is(err, errCompareCancelled) {
				return nil, err
			}
			if isLoginRefusal(err) {
				// The app runs as the logged in user, who may not reach a
				// share that only the backups' saved login (used by the
				// service) can.
				writeDebugLog(fmt.Sprintf("Set scan: cannot open %s as the logged in user: %v", f.Dir, err))
				out[f.Base] = &LiveIndex{Root: f.Dir, NotOpened: true}
				notOpened = append(notOpened, f.Dir)
				continue
			}
			return nil, fmt.Errorf("cannot read %s: %w", f.Dir, err)
		}
		out[f.Base] = li
	}
	if len(folders) > 0 && len(notOpened) == len(folders) {
		return nil, notOpenedError(notOpened)
	}
	return out, nil
}

// walkLive is walkLiveFolder; tests replace it to stand for a folder the
// user may not open, whatever account they run as.
var walkLive = walkLiveFolder

// notOpenedError says which folders the logged in user could not open and
// what usually cures it.
func notOpenedError(dirs []string) error {
	browser := "File Explorer"
	if runtime.GOOS != "windows" {
		browser = "the file manager"
	}
	return fmt.Errorf("Couldn't open %s as the logged in user. If it is a network share, open it once in %s, then try again", strings.Join(dirs, ", "), browser) //nolint:staticcheck // ST1005: a sentence shown to the user as it is
}

// notOpenedDirs lists the set's folders that live has as NotOpened.
func notOpenedDirs(folders []setFolder, live map[string]*LiveIndex) []string {
	var out []string
	for _, f := range folders {
		if li := live[f.Base]; li != nil && li.NotOpened {
			out = append(out, f.Dir)
		}
	}
	return out
}

// archiveFor returns the raw name of the set folder's archive in a snapshot.
func archiveFor(snap SetSnapshot, base string) string {
	for _, n := range snap.Archives {
		if archiveBaseOf(n) == base {
			return n
		}
	}
	return ""
}

// ---- Undelete ----------------------------------------------------------------

// UndeleteFile is a file that is in a snapshot but not on disk.
type UndeleteFile struct {
	Folder       string `json:"folder"`  // the set's folder, as typed in the set
	Archive      string `json:"archive"` // raw archive name in SnapshotID
	Path         string `json:"path"`    // relative to Folder, forward slashes
	Size         uint64 `json:"size"`
	MTime        int64  `json:"mtime"`
	SnapshotID   string `json:"snapshotId"`   // the newest snapshot that has it
	SnapshotUnix int64  `json:"snapshotUnix"` // ditto
	// GoneByUnix is the oldest snapshot that no longer has it; 0 means it was
	// still there at the newest snapshot (deleted since).
	GoneByUnix int64  `json:"goneByUnix"`
	MovedTo    string `json:"movedTo,omitempty"` // a live file with the same name, size and time
	// Link is the symbolic link or junction on the way to it, or in its
	// place, in a machine set's folder (previewLinks): put back where it was
	// it is not restored; to another folder it is.
	Link string `json:"link,omitempty"`
}

// UndeleteScan is the result of ScanUndelete.
type UndeleteScan struct {
	Files             []UndeleteFile `json:"files"`
	SnapshotsChecked  int            `json:"snapshotsChecked"`
	NewestUnix        int64          `json:"newestUnix"`
	OldestUnix        int64          `json:"oldestUnix"`
	Unknown           int            `json:"unknown"`           // under folders that could not be read
	UnreadableFolders []string       `json:"unreadableFolders"` // "<folder>\<relative>"
	NotOpened         []string       `json:"notOpened"`         // set folders the logged in user could not open: not checked
	// LinkCount is how many of Files have a Link: put back where they were,
	// they are not restored. Links names the first previewLinksListed links.
	LinkCount int      `json:"linkCount"`
	LinkBytes uint64   `json:"linkBytes"`
	Links     []string `json:"links"`
}

// ScanUndelete lists the files of a Backup Set that are in its snapshots but
// not on disk. days = 0 checks the newest snapshot only; otherwise every
// snapshot of the last days days (and always the newest). Each file comes
// from the NEWEST snapshot that still has it.
func (a *App) ScanUndelete(jobID string, days int) (*UndeleteScan, error) {
	return a.scanUndeleteFor(appActor, jobID, days)
}

// scanUndeleteFor is ScanUndelete for who: from the web page, a set with a
// folder the page may not reach (actor.mayReadSet) is refused before any of
// its folders is looked at.
func (a *App) scanUndeleteFor(who actor, jobID string, days int) (*UndeleteScan, error) {
	return a.scanUndeleteRunFor(who, jobID, days, nil)
}

// scanUndeleteRunFor is scanUndeleteFor in the folders chosen for the run
// (setJobForRun; none: the set's own).
func (a *App) scanUndeleteRunFor(who actor, jobID string, days int, folders []string) (*UndeleteScan, error) {
	cancel, done, err := startSetScan(who)
	if err != nil {
		return nil, err
	}
	defer done()
	job, _, err := a.setJobForRun(who, jobID, folders)
	if err != nil {
		return nil, err
	}
	if err := who.mayReadSet(job); err != nil {
		return nil, err
	}
	release, err := a.holdShares(setWriteDirs(job, "")...)
	if err != nil {
		return nil, err
	}
	defer release()
	cfg, err := a.resolveRestorePBS(job.PBSServerID)
	if err != nil {
		return nil, err
	}
	a.scanProgress("snapshots", "", 0, 0)
	snaps, err := listSetSnapshots(cfg, job)
	if err != nil {
		return nil, err
	}
	if len(snaps) == 0 {
		return nil, fmt.Errorf("Backup Set %q has no snapshots on this server yet", job.Name) //nolint:staticcheck // ST1005: starts with the feature name
	}
	if days > 0 {
		cutoff := time.Now().Add(-time.Duration(days) * 24 * time.Hour).Unix()
		n := 1
		for n < len(snaps) && snaps[n].Unix >= cutoff {
			n++
		}
		snaps = snaps[:n]
	} else {
		snaps = snaps[:1]
	}

	return a.scanUndelete(cfg, job, snaps, cancel)
}

// scanUndelete checks snaps (newest first) against the live folders.
func (a *App) scanUndelete(cfg *Config, job ScheduledJob, snaps []SetSnapshot, cancel func() bool) (*UndeleteScan, error) {
	if cancel == nil {
		cancel = func() bool { return false }
	}
	// The newest file list first: it says roughly how many entries the walk
	// of each folder will find, so the walk can show "x of about y".
	a.scanProgress("index", snaps[0].ID, 0, len(snaps))
	newest, err := loadSnapshotIndex(cfg, job, snaps[0], cancel)
	if err != nil {
		return nil, err
	}
	live, err := a.liveFolders(job, newest, snaps[0], cancel)
	if err != nil {
		return nil, err
	}
	folders := setFoldersOf(job)
	res := &UndeleteScan{NewestUnix: snaps[0].Unix, OldestUnix: snaps[len(snaps)-1].Unix, NotOpened: notOpenedDirs(folders, live)}
	for _, f := range folders {
		for _, u := range live[f.Base].Unreadable {
			res.UnreadableFolders = append(res.UnreadableFolders, filepath.Join(f.Dir, filepath.FromSlash(u)))
		}
	}
	found := map[string]bool{}
	unknown := map[string]bool{}
	for si, snap := range snaps {
		if cancel() {
			return nil, errCompareCancelled
		}
		idx := newest
		if si > 0 {
			newest = nil // only one file list in memory at a time
			a.scanProgress("index", snap.ID, si, len(snaps))
			if idx, err = loadSnapshotIndex(cfg, job, snap, cancel); err != nil {
				return nil, err
			}
		}
		res.SnapshotsChecked++
		var goneBy int64
		if si > 0 {
			goneBy = snaps[si-1].Unix
		}
		for _, f := range folders {
			archive := archiveFor(snap, f.Base)
			if archive == "" {
				continue
			}
			li := live[f.Base]
			if li.NotOpened {
				continue // said once, in NotOpened, not counted file by file
			}
			for _, e := range idx[archive] {
				if e.IsDir || e.Path == backupMetaFileName {
					continue
				}
				if li.HasFile(e.Path) {
					continue
				}
				key := f.Base + "|" + pathKey(e.Path)
				if found[key] {
					continue
				}
				if li.unknownAt(e.Path) {
					unknown[key] = true
					continue
				}
				found[key] = true
				res.Files = append(res.Files, UndeleteFile{
					Folder: f.Dir, Archive: archive, Path: e.Path, Size: e.Size, MTime: e.MTime,
					SnapshotID: snap.ID, SnapshotUnix: snap.Unix, GoneByUnix: goneBy,
				})
			}
		}
	}
	res.Unknown = len(unknown)

	// Moved or renamed: same name, size and time somewhere else in the folder.
	a.scanProgress("compare", "", 0, 0)
	byFolder := map[string][]int{}
	for i, u := range res.Files {
		byFolder[u.Folder] = append(byFolder[u.Folder], i)
	}
	for _, f := range folders {
		ids := byFolder[f.Dir]
		if len(ids) == 0 {
			continue
		}
		missing := make([]IndexEntry, len(ids))
		for k, i := range ids {
			u := res.Files[i]
			missing[k] = IndexEntry{Path: u.Path, Size: u.Size, MTime: u.MTime}
		}
		hints := moveHints(missing, live[f.Base].Entries)
		for _, i := range ids {
			if to, ok := hints[res.Files[i].Path]; ok {
				res.Files[i].MovedTo = to
			}
		}
	}
	sort.Slice(res.Files, func(i, j int) bool {
		if res.Files[i].Folder != res.Files[j].Folder {
			return res.Files[i].Folder < res.Files[j].Folder
		}
		return pathKey(res.Files[i].Path) < pathKey(res.Files[j].Path)
	})
	// A machine set's files that an undelete to where they were leaves out,
	// as a symbolic link or junction is on the way or in the place (the
	// run's own guard): marked, so the page and the command line say so
	// before it runs. Restored to another folder they are not refused.
	links, err := newPreviewLinks(job)
	if err != nil {
		return nil, err
	}
	res.markLinks(links)
	writeDebugLog(fmt.Sprintf("Undelete scan of %s: %d snapshot(s), %d file(s) missing from disk, %d unknown, %d with a link on the way",
		job.Name, res.SnapshotsChecked, len(res.Files), res.Unknown, res.LinkCount))
	return res, nil
}

// markLinks sets the Link of each file of res that an undelete to where it
// was leaves out for a link (links.at), and counts them.
func (res *UndeleteScan) markLinks(links *previewLinks) {
	for i := range res.Files {
		u := &res.Files[i]
		if u.Link = links.at(filepath.Join(u.Folder, filepath.FromSlash(u.Path)), true); u.Link != "" {
			res.LinkCount++
			res.LinkBytes += u.Size
			res.Links = addLink(res.Links, u.Link)
		}
	}
}

// UndeleteItem is one file to bring back (from an UndeleteScan).
type UndeleteItem struct {
	Archive      string `json:"archive"`
	Path         string `json:"path"`
	SnapshotUnix int64  `json:"snapshotUnix"`
}

// StartUndelete restores the given files, each from its own snapshot. dest ""
// puts them back where they were (never replacing a file that has come back
// since); otherwise they go under dest, in a folder per set folder.
func (a *App) StartUndelete(jobID string, items []UndeleteItem, dest string, verify bool) (string, error) {
	return a.undeleteFor(appActor, jobID, items, dest, verify)
}

// undeleteFor is StartUndelete for who (actor.go): the folders it writes to
// are dest, or the set's own folders.
func (a *App) undeleteFor(who actor, jobID string, items []UndeleteItem, dest string, verify bool) (string, error) {
	return a.undeleteRunFor(who, jobID, items, dest, verify, RunFolders{})
}

// undeleteRunFor is undeleteFor in the folders chosen for the run
// (setJobForRun; none: the set's own), with what their guards need
// (checkRunFolderGuards): only the files of those folders are restored.
func (a *App) undeleteRunFor(who actor, jobID string, items []UndeleteItem, dest string, verify bool, run RunFolders) (string, error) {
	if err := who.mayChange(); err != nil {
		return "", err
	}
	job, infos, err := a.setJobForRunAs(who, jobID, run.Folders, false)
	if err != nil {
		return "", err
	}
	if err := checkSetFolderLinks(job); err != nil {
		return "", err
	}
	if len(items) == 0 {
		return "", fmt.Errorf("no files selected")
	}
	if err := who.mayWriteSet(job, dest); err != nil {
		return "", err
	}
	if err := checkRunFolderGuards(a, who, "undelete", jobID, infos, run); err != nil {
		return "", err
	}
	// Through the service: the ticket for these folders (step 1's, or the
	// one the password just checked gave).
	if err := a.requireRunFolderTicket(who, job); err != nil {
		return "", err
	}
	cfg, err := a.resolveRestorePBS(job.PBSServerID)
	if err != nil {
		return "", err
	}
	roots := archiveRootsFor(job)
	bySnap := map[int64]map[string][]string{}
	for _, it := range items {
		if it.Path == "" || strings.Contains(it.Path, "..") {
			return "", fmt.Errorf("invalid path %q", it.Path)
		}
		if _, ok := roots[archiveBaseOf(it.Archive)]; !ok {
			return "", fmt.Errorf("%s is not one of this set's folders", it.Archive)
		}
		if bySnap[it.SnapshotUnix] == nil {
			bySnap[it.SnapshotUnix] = map[string][]string{}
		}
		bySnap[it.SnapshotUnix][it.Archive] = append(bySnap[it.SnapshotUnix][it.Archive], it.Path)
	}
	unixes := make([]int64, 0, len(bySnap))
	for u := range bySnap {
		unixes = append(unixes, u)
	}
	sort.Slice(unixes, func(i, j int) bool { return unixes[i] > unixes[j] })

	runs := undeleteRuns(cfg, job, bySnap, unixes, dest, verify, a.config != nil && a.config.ParallelRestore)
	histDest := dest
	if dest == "" {
		histDest = "(original location)"
	}
	// Put back where they were in a machine set's folders: a file with a
	// symbolic link or junction on the way to it is left out, and named, just
	// before each restore starts (narrowThroughLinks).
	var narrow func(o *RestoreOptions) bool
	linkSkipped := 0
	if dest == "" && job.BackupType == "machine" {
		narrow = func(o *RestoreOptions) bool {
			return narrowThroughLinks(o, func(path, why string) {
				linkSkipped++
				noteLinkSkip("Undelete", path, why, linkSkipped)
			})
		}
	}
	// Nothing written through a link put on the way since, or in the place
	// of what is restored (machine sets); what the restore leaves out so is a
	// warning, counted with those left out above.
	links, err := newSetLinkGuard(job, who.placeGuard())
	if err != nil {
		return "", err
	}
	id := a.runSetRestore(setRestoreOp{
		Label:      fmt.Sprintf("Undelete: %s (%d files)", job.Name, len(items)),
		NameKey:    "reportNameUndelete",
		NameParams: msgParams{"set": job.Name, "files": len(items)},
		Kind:       "undelete",
		BackupID:   setBackupID(job),
		Snapshot:   time.Unix(unixes[0], 0).UTC().Format("2006-01-02T15:04:05Z"),
		Dest:       histDest,
		Verify:     verify,
		Runs:       runs,
		Shares:     setWriteDirs(job, dest),
		LinkGuard:  who.linkGuard(),
		// The guards of a machine set's folders (setLinkGuard).
		PlaceGuard:      links.Place(),
		LinkTargetGuard: links.Target(),
		NoLinksInPlace:  dest == "" && job.BackupType == "machine",
		ExpectedSkip:    links.Expected(),
		// The folders chosen for the run, and a machine set's own folders,
		// checked again just before each restore reads into them.
		Recheck: func() error {
			if err := recheckSetFolders(job); err != nil {
				return fmt.Errorf("%w. Nothing more was restored", err)
			}
			return nil
		},
		Narrow: narrow,
		Finish: func(_ bool, extracted []pbscommon.PXARExtractedFile, _ error) string {
			eachLinkSkip(extracted, links.Expected(), func(path, why string) {
				linkSkipped++
				noteLinkSkip("Undelete", path, why, linkSkipped)
			})
			return ""
		},
		Warnings: func() string { return notRestoredWarning(linkSkipped) },
	})
	return id, nil
}

// setWriteDirs are the folders an undelete or a roll back of job writes to:
// dest, or with dest "" the set's own folders.
func setWriteDirs(job ScheduledJob, dest string) []string {
	if dest != "" {
		return []string{dest}
	}
	var out []string
	for _, f := range setFoldersOf(job) {
		out = append(out, f.Dir)
	}
	return out
}

// undeleteRuns builds one restore per snapshot (unixes, newest first).
func undeleteRuns(cfg *Config, job ScheduledJob, bySnap map[int64]map[string][]string, unixes []int64, dest string, verify, parallel bool) []RestoreOptions {
	roots := archiveRootsFor(job)
	backupID := setBackupID(job)
	var runs []RestoreOptions
	for _, u := range unixes {
		o := restoreOptsFor(cfg, backupID, u)
		o.ArchiveIncludes = bySnap[u]
		o.RestoreACLs = true
		o.VerifyAfterRestore = verify
		o.ParallelExtraction = parallel
		// The folders' own paths: where Original puts them back, and for a
		// machine set also how its volume is found in an older image.
		o.ArchiveRoots = map[string]string{}
		for archive := range bySnap[u] {
			o.ArchiveRoots[archive] = roots[archiveBaseOf(archive)]
		}
		if dest == "" {
			o.Mode = RestoreModeOriginal
			o.KeepExisting = true
		} else {
			o.Mode = RestoreModeAlternateAbs
			o.DestPath = dest
		}
		runs = append(runs, o)
	}
	return runs
}

func archiveRootsFor(job ScheduledJob) map[string]string {
	roots := map[string]string{}
	for _, f := range setFoldersOf(job) {
		roots[f.Base] = f.Dir
	}
	return roots
}

// ---- Roll back -------------------------------------------------------------

// RollbackItem is one file in a roll back preview.
type RollbackItem struct {
	Folder    string `json:"folder"`
	Path      string `json:"path"`
	Size      uint64 `json:"size"`      // the snapshot's (missing, changed) or the live one's (new)
	MTime     int64  `json:"mtime"`     // ditto
	LiveSize  uint64 `json:"liveSize"`  // changed files: the version on disk now
	LiveMTime int64  `json:"liveMtime"` // ditto
	// Of the files left as they are for a link (RollbackPreview.Linked):
	// Kind is "missing", "changed" or "new", Link the symbolic link or
	// junction on the way to it or in its place.
	Kind string `json:"kind,omitempty"`
	Link string `json:"link,omitempty"`
}

// RollbackPreview is what a roll back to a snapshot would do.
type RollbackPreview struct {
	SnapshotID    string         `json:"snapshotId"`
	SnapshotUnix  int64          `json:"snapshotUnix"`
	Unchanged     int            `json:"unchanged"`
	MissingCount  int            `json:"missingCount"`
	MissingBytes  uint64         `json:"missingBytes"`
	ChangedCount  int            `json:"changedCount"`
	ChangedBytes  uint64         `json:"changedBytes"`
	NewCount      int            `json:"newCount"`
	NewBytes      uint64         `json:"newBytes"`
	NewDirCount   int            `json:"newDirCount"`
	Unknown       int            `json:"unknown"`
	NotOpened     []string       `json:"notOpened"` // set folders the logged in user could not open: left alone
	Missing       []RollbackItem `json:"missing"`   // first previewListLimit of each
	Changed       []RollbackItem `json:"changed"`
	New           []RollbackItem `json:"new"`
	SafetyFolders []string       `json:"safetyFolders"`
	// Files of a machine set the roll back leaves as they are, because a
	// symbolic link or junction is on the way to them or in their place
	// (previewLinks): they are not in the counts and lists above. Missing
	// ones are not restored, changed ones not replaced, new ones not removed.
	LinkMissingCount int            `json:"linkMissingCount"`
	LinkMissingBytes uint64         `json:"linkMissingBytes"`
	LinkChangedCount int            `json:"linkChangedCount"`
	LinkChangedBytes uint64         `json:"linkChangedBytes"`
	LinkNewCount     int            `json:"linkNewCount"`
	LinkNewBytes     uint64         `json:"linkNewBytes"`
	Links            []string       `json:"links"`  // the links, the first previewLinksListed found
	Linked           []RollbackItem `json:"linked"` // first previewListLimit, with Kind and Link
}

// add counts c, the comparison of the set's folder dir with the snapshot,
// into pv: each file the roll back leaves as it is for a link (links.at) in
// the Link counts and in Linked, the others in Missing, Changed and New.
func (pv *RollbackPreview) add(dir string, c CompareResult, links *previewLinks) {
	linked := func(it RollbackItem, kind string, restored bool) bool {
		link := links.at(filepath.Join(it.Folder, filepath.FromSlash(it.Path)), restored)
		if link == "" {
			return false
		}
		switch kind {
		case "missing":
			pv.LinkMissingCount++
			pv.LinkMissingBytes += it.Size
		case "changed":
			pv.LinkChangedCount++
			pv.LinkChangedBytes += it.Size
		default:
			pv.LinkNewCount++
			pv.LinkNewBytes += it.Size
		}
		pv.Links = addLink(pv.Links, link)
		if len(pv.Linked) < previewListLimit {
			it.Kind, it.Link = kind, link
			pv.Linked = append(pv.Linked, it)
		}
		return true
	}
	pv.Unchanged += c.Unchanged
	pv.Unknown += c.Unknown
	pv.NewDirCount += len(c.NewDirs)
	for _, m := range c.Missing {
		it := RollbackItem{Folder: dir, Path: m.Path, Size: m.Size, MTime: m.MTime}
		if linked(it, "missing", true) {
			continue
		}
		pv.MissingCount++
		pv.MissingBytes += m.Size
		if len(pv.Missing) < previewListLimit {
			pv.Missing = append(pv.Missing, it)
		}
	}
	for _, ch := range c.Changed {
		it := RollbackItem{Folder: dir, Path: ch.Snap.Path, Size: ch.Snap.Size, MTime: ch.Snap.MTime, LiveSize: ch.Live.Size, LiveMTime: ch.Live.MTime}
		if linked(it, "changed", false) {
			continue
		}
		pv.ChangedCount++
		pv.ChangedBytes += ch.Snap.Size
		if len(pv.Changed) < previewListLimit {
			pv.Changed = append(pv.Changed, it)
		}
	}
	for _, n := range c.New {
		it := RollbackItem{Folder: dir, Path: n.Path, Size: n.Size, MTime: n.MTime}
		if linked(it, "new", false) {
			continue
		}
		pv.NewCount++
		pv.NewBytes += n.Size
		if len(pv.New) < previewListLimit {
			pv.New = append(pv.New, it)
		}
	}
}

// linkedFor is how many files, and their bytes, the roll back with policy
// leaves as they are for a link (the counts the policy acts on).
func (pv *RollbackPreview) linkedFor(policy string) (int, uint64) {
	n, b := pv.LinkMissingCount, pv.LinkMissingBytes
	if policy != rollbackMissing {
		n, b = n+pv.LinkChangedCount, b+pv.LinkChangedBytes
	}
	if policy == rollbackExact {
		n, b = n+pv.LinkNewCount, b+pv.LinkNewBytes
	}
	return n, b
}

const previewListLimit = 2000

type rollbackPlan struct {
	job      ScheduledJob
	cfg      *Config
	snap     SetSnapshot
	folders  []setFolder
	compares map[string]CompareResult // by folder base
	preview  *RollbackPreview
	// recorded, when set, is told of the roll back's record once it is first
	// written, before anything is moved (a roll back with folders chosen for
	// it records them in the service's own store: runFolderRecord); an
	// error stops the roll back there, and the record and the safety
	// folders it made are removed again.
	recorded func(manifestPath string, m *rollbackManifest) error
	// recheck, when set, is asked just before the first file is moved (the
	// folders chosen for the run, checked again: recheckRunFolders); an
	// error stops the roll back there as recorded's does, and forget takes
	// back what recorded kept.
	recheck func() error
	forget  func(manifestPath string)
	// links, when set, is the guard of the run in a machine set's folders
	// (setLinkGuard): each file is checked with it right before it is set
	// aside or removed. Without it applyRollbackMoves makes one.
	links *setLinkGuard
}

// planRollbackJob compares the snapshot with the folders of the set job as it
// was loaded and checked (actor.mayReadSet, mayWriteSet): its folders are not
// read again from the settings, which another request may have changed since.
func (a *App) planRollbackJob(job ScheduledJob, snapshotUnix int64, cancel func() bool) (*rollbackPlan, error) {
	cfg, err := a.resolveRestorePBS(job.PBSServerID)
	if err != nil {
		return nil, err
	}
	return a.planRollbackFor(cfg, job, snapshotUnix, cancel)
}

// planRollbackFor compares one snapshot of the set with its live folders.
func (a *App) planRollbackFor(cfg *Config, job ScheduledJob, snapshotUnix int64, cancel func() bool) (*rollbackPlan, error) {
	if cancel == nil {
		cancel = func() bool { return false }
	}
	a.scanProgress("snapshots", "", 0, 0)
	snaps, err := listSetSnapshots(cfg, job)
	if err != nil {
		return nil, err
	}
	var snap *SetSnapshot
	for i := range snaps {
		if snaps[i].Unix == snapshotUnix {
			snap = &snaps[i]
		}
	}
	if snap == nil {
		return nil, fmt.Errorf("snapshot %s of %q not found", time.Unix(snapshotUnix, 0).UTC().Format(time.RFC3339), job.Name)
	}
	a.scanProgress("index", snap.ID, 0, 1)
	idx, err := loadSnapshotIndex(cfg, job, *snap, cancel)
	if err != nil {
		return nil, err
	}
	live, err := a.liveFolders(job, idx, *snap, cancel)
	if err != nil {
		return nil, err
	}
	a.scanProgress("compare", "", 0, 0)
	p := &rollbackPlan{job: job, cfg: cfg, snap: *snap, folders: setFoldersOf(job), compares: map[string]CompareResult{}}
	pv := &RollbackPreview{SnapshotID: snap.ID, SnapshotUnix: snap.Unix, NotOpened: notOpenedDirs(p.folders, live)}
	// A machine set's files the run would leave as they are for a symbolic
	// link or junction (its own guard, set_folder_links.go): counted apart,
	// so the counts say what the run does. A file below a link is not walked,
	// so it is mostly missing ones, but a link put in place since the walk
	// is met here too.
	links, err := newPreviewLinks(job)
	if err != nil {
		return nil, err
	}
	safety := map[string]bool{}
	for _, f := range p.folders {
		archive := archiveFor(*snap, f.Base)
		if archive == "" || live[f.Base].NotOpened {
			// Added to the set after the snapshot (nothing to roll back to),
			// or not openable as the logged in user: leave it alone. With no
			// entry in compares, the roll back itself skips it too.
			continue
		}
		c := compareIndexes(idx[archive], live[f.Base])
		p.compares[f.Base] = c
		pv.add(f.Dir, c, links)
		safety[rollbackSafetyRoot(f.Dir)] = true // where this roll back will keep its copies
	}
	if len(p.compares) == 0 && len(pv.NotOpened) > 0 {
		// The folders that opened are not in this snapshot: the ones that
		// matter are the ones that did not open.
		return nil, notOpenedError(pv.NotOpened)
	}
	for s := range safety {
		pv.SafetyFolders = append(pv.SafetyFolders, s)
	}
	sort.Strings(pv.SafetyFolders)
	p.preview = pv
	return p, nil
}

// PreviewRollback compares a snapshot with the live folders. Nothing is written.
func (a *App) PreviewRollback(jobID string, snapshotUnix int64) (*RollbackPreview, error) {
	return a.previewRollbackFor(appActor, jobID, snapshotUnix)
}

// previewRollbackFor is PreviewRollback for who: from the web page, a set
// with a folder the page may not reach (actor.mayReadSet) is refused before
// any of its folders is looked at. The set is loaded once, and the one
// checked is the one compared (planRollbackJob).
func (a *App) previewRollbackFor(who actor, jobID string, snapshotUnix int64) (*RollbackPreview, error) {
	return a.previewRollbackRunFor(who, jobID, snapshotUnix, nil)
}

// previewRollbackRunFor is previewRollbackFor of the folders chosen for the
// run (setJobForRun; none: the set's own).
func (a *App) previewRollbackRunFor(who actor, jobID string, snapshotUnix int64, folders []string) (*RollbackPreview, error) {
	cancel, done, err := startSetScan(who)
	if err != nil {
		return nil, err
	}
	defer done()
	job, _, err := a.setJobForRun(who, jobID, folders)
	if err != nil {
		return nil, err
	}
	if err := who.mayReadSet(job); err != nil {
		return nil, err
	}
	release, err := a.holdShares(setWriteDirs(job, "")...)
	if err != nil {
		return nil, err
	}
	defer release()
	p, err := a.planRollbackJob(job, snapshotUnix, cancel)
	if err != nil {
		return nil, err
	}
	previewNotOpened.Store(previewKey(runKey(job), snapshotUnix), p.preview.NotOpened)
	return p.preview, nil
}

// previewNotOpened holds, by set and snapshot, the folders the last preview
// left alone because they did not open. The roll back itself compares
// again; a folder that opens by then was never previewed, so it stops.
var previewNotOpened sync.Map

func previewKey(jobID string, snapshotUnix int64) string {
	return fmt.Sprintf("%s@%d", jobID, snapshotUnix)
}

// openedSincePreview lists the folders the preview left alone that now open.
func openedSincePreview(previewed, now []string) []string {
	still := map[string]bool{}
	for _, d := range now {
		still[d] = true
	}
	var opened []string
	for _, d := range previewed {
		if !still[d] {
			opened = append(opened, d)
		}
	}
	return opened
}

// Roll back policies.
const (
	rollbackReplace = "replace" // restore missing files and replace changed ones; keep files added since
	rollbackMissing = "missing" // restore missing files only
	rollbackExact   = "exact"   // replace and also remove files added since
)

// rollbackManifest is written into the safety folder (rollback.json) so a
// roll back can be undone, also after the app has been restarted.
type rollbackManifest struct {
	JobID       string         `json:"jobId"`
	SetName     string         `json:"setName"`
	SnapshotID  string         `json:"snapshotId"`
	Policy      string         `json:"policy"`
	Created     time.Time      `json:"created"`
	Status      string         `json:"status"` // "moving", "restoring", "done", "failed", "undone"
	Moved       []rollbackMove `json:"moved"`
	MoveFailed  []string       `json:"moveFailed,omitempty"`
	LinkLeft    []string       `json:"linkLeft,omitempty"`    // "<path>: <why>", not set aside: a link or junction on the way
	NotRestored []string       `json:"notRestored,omitempty"` // "<path>: <why>", a link or junction on the way or in the place
	Restored    []string       `json:"restored"`
	CreatedDirs []string       `json:"createdDirs,omitempty"`
	RemovedDirs []string       `json:"removedDirs,omitempty"`
	SafetyRoots []string       `json:"safetyRoots"`
	Message     string         `json:"message,omitempty"`
}

type rollbackMove struct {
	From string `json:"from"`
	To   string `json:"to"`
	Kind string `json:"kind"` // "replaced" or "removed"
}

var unsafeNameChars = regexp.MustCompile(`[^A-Za-z0-9._ -]+`)

func safetyName(setName string) string {
	n := strings.TrimSpace(unsafeNameChars.ReplaceAllString(setName, "_"))
	if n == "" || n == "." || n == ".." {
		n = "set"
	}
	if len(n) > 60 {
		n = n[:60]
	}
	return n
}

// StartRollback puts the set's folders back as snapshotUnix has them, with
// policy replace, missing or exact. Every file it replaces or removes is
// first moved into the safety folder on the same volume, so UndoRollback can
// put everything back. backupFirst runs the set once before anything changes.
// For exact, confirmRemove must equal the number of files to be removed (the
// number the user confirmed in the preview); if the folders changed since,
// nothing is done.
func (a *App) StartRollback(jobID string, snapshotUnix int64, policy string, backupFirst bool, confirmRemove int, verify bool) (string, error) {
	return a.rollbackFor(appActor, jobID, snapshotUnix, policy, backupFirst, confirmRemove, verify)
}

// rollbackFor is StartRollback for who (actor.go).
func (a *App) rollbackFor(who actor, jobID string, snapshotUnix int64, policy string, backupFirst bool, confirmRemove int, verify bool) (string, error) {
	return a.rollbackRunFor(who, jobID, snapshotUnix, policy, backupFirst, confirmRemove, verify, RunFolders{})
}

// rollbackRunFor is rollbackFor of the folders chosen for the run
// (setJobForRun; none: the set's own), with what their guards need
// (checkRunFolderGuards). Only those folders are rolled back, and they are
// recorded for the roll back's record in the service's own store, so Undo
// and Delete kept versions accept them (checkRollbackRecordWith).
func (a *App) rollbackRunFor(who actor, jobID string, snapshotUnix int64, policy string, backupFirst bool, confirmRemove int, verify bool, run RunFolders) (string, error) {
	if err := who.mayChange(); err != nil {
		return "", err
	}
	switch policy {
	case rollbackReplace, rollbackMissing, rollbackExact:
	default:
		return "", fmt.Errorf("unknown roll back policy %q", policy)
	}
	job, infos, err := a.setJobForRunAs(who, jobID, run.Folders, false)
	if err != nil {
		return "", err
	}
	if err := checkSetFolderLinks(job); err != nil {
		return "", err
	}
	if err := who.mayWriteSet(job, ""); err != nil {
		return "", err
	}
	if err := checkRunFolderGuards(a, who, "rollback", jobID, infos, run); err != nil {
		return "", err
	}
	// Through the service: the ticket for these folders (step 1's, or the
	// one the password just checked gave), which then keeps and forgets this
	// roll back's folders in the service's store.
	ticket, err := a.checkRunTicket(who, job, true)
	if err != nil {
		return "", err
	}
	// The guard of the set's folders: every file set aside, removed and
	// restored is checked with it, and what the restore leaves out for a link
	// is named in the record and makes a warning, not a failure. It is made
	// in Prepare, after the backup first and the folders' recheck, so a folder
	// made again during a long backup is the one taken; Prepare runs before
	// the restore, so the restore's guards below always find it set.
	var links *setLinkGuard
	runningJobsMutex.Lock()
	busy := runningJobs[job.ID]
	runningJobsMutex.Unlock()
	if busy {
		return "", fmt.Errorf("Backup Set %q is running a backup; roll back when it has finished", job.Name) //nolint:staticcheck // ST1005: starts with the feature name
	}
	if _, loaded := rollbackHolds.LoadOrStore(job.ID, true); loaded {
		return "", fmt.Errorf("a roll back of %q is already running", job.Name)
	}
	if backupFirst {
		// The backup is started before the hold, or the hold would stop it.
		rollbackHolds.Delete(job.ID)
		if err := a.RunScheduledJobNow(job.ID); err != nil {
			return "", fmt.Errorf("could not start the backup before the roll back: %w", err)
		}
	}
	started := time.Now()
	snapID := time.Unix(snapshotUnix, 0).UTC().Format("2006-01-02T15:04:05Z")
	label := fmt.Sprintf("Roll back: %s to %s", job.Name, time.Unix(snapshotUnix, 0).Format("2006-01-02 15:04"))

	var manifest *rollbackManifest
	var manifestPath string
	// The restore of a machine set's folders: a file with a symbolic link or
	// junction put on the way to it since its old version was set aside is
	// left out, and named in the record (narrowThroughLinks); Undo puts the
	// old version back.
	var narrow func(o *RestoreOptions) bool
	notRestored := func(path, why string) {
		if manifest == nil {
			return
		}
		manifest.NotRestored = append(manifest.NotRestored, fmt.Sprintf("%s: %s", path, why))
		noteLinkSkip("Roll back", path, why, len(manifest.NotRestored))
	}
	// The restore's guards: who's own for a folder set, as before; for a
	// machine set the guard made in Prepare, asked through links when the
	// restore runs.
	placeGuard := who.placeGuard()
	var targetGuard func(string) string
	var expectedSkip func(string) bool
	if job.BackupType == "machine" {
		narrow = func(o *RestoreOptions) bool {
			return narrowThroughLinks(o, notRestored)
		}
		placeGuard = func(p string) string { return links.refuse(p) }
		targetGuard = func(p string) string {
			if f := links.Target(); f != nil {
				return f(p)
			}
			return ""
		}
		expectedSkip = func(why string) bool {
			f := links.Expected()
			return f != nil && f(why)
		}
	}
	id := a.runSetRestore(setRestoreOp{
		Label:      label,
		NameKey:    "reportNameRollback",
		NameParams: msgParams{"set": job.Name, "at": time.Unix(snapshotUnix, 0).Format("2006-01-02 15:04")},
		Kind:       "rollback",
		BackupID:   setBackupID(job),
		Snapshot:   snapID,
		Dest:       "(original location)",
		Verify:     verify,
		Shares:     setWriteDirs(job, ""),
		LinkGuard:  who.linkGuard(),
		// Nothing written through a link put on the way since, or in the
		// place of what is restored (machine sets: setLinkGuard).
		PlaceGuard:      placeGuard,
		LinkTargetGuard: targetGuard,
		NoLinksInPlace:  job.BackupType == "machine",
		ExpectedSkip:    expectedSkip,
		// The folders chosen for the run, and a machine set's own folders,
		// once more before the restore writes into them (the files already
		// set aside stay, for Undo).
		Recheck: func() error {
			if err := recheckSetFolders(job); err != nil {
				return fmt.Errorf("%w. Nothing was restored; Undo puts back the files already set aside", err)
			}
			return nil
		},
		Narrow: narrow,
		BeforeSlot: func(ctx context.Context, emit func(float64, string), stage func(string, string)) error {
			if !backupFirst {
				return nil
			}
			// Outside the operation slot: the backup needs it.
			stage("backupfirst", "")
			emit(0.01, fmt.Sprintf("Backing up %s before the roll back...", job.Name))
			if err := a.waitForSetRun(ctx, job, started); err != nil {
				return err
			}
			rollbackHolds.Store(job.ID, true)
			return nil
		},
		Prepare: func(ctx context.Context, emit func(float64, string), stage func(string, string)) ([]RestoreOptions, error) {
			cancel := func() bool { return ctx.Err() != nil }
			stage("comparing", "")
			emit(0.02, "Comparing the snapshot with the folders...")
			// The folders chosen for the run, and a machine set's own
			// folders, as they are now (the backup first may have taken a
			// while): nothing is compared through a link put in place of one
			// since they were checked.
			if err := recheckSetFolders(job); err != nil {
				return nil, fmt.Errorf("%w. Nothing was changed", err)
			}
			// The set's folders' identities, read now: what the moves and
			// the restore below change is in these folders.
			g, err := newSetLinkGuard(job, who.placeGuard())
			if err != nil {
				return nil, fmt.Errorf("%w. Nothing was changed", err)
			}
			links = g
			// The set as checked above (mayWriteSet), not read again.
			plan, err := a.planRollbackJob(job, snapshotUnix, cancel)
			if err != nil {
				return nil, err
			}
			if job.runFolders || job.BackupType == "machine" {
				plan.recheck = func() error { return recheckSetFolders(job) }
			}
			plan.links = links
			if job.runFolders {
				plan.recorded = func(manifestPath string, m *rollbackManifest) error {
					return a.recordRunFolders(runFolderRecordOf(job, manifestPath, m), ticket)
				}
				plan.forget = func(manifestPath string) { a.forgetRunFoldersWith(job.ID, manifestPath, ticket) }
			}
			if policy == rollbackExact && plan.preview.NewCount != confirmRemove {
				return nil, fmt.Errorf("the folders have changed since the preview: %d files would now be removed, not %d. Nothing was changed; preview again", plan.preview.NewCount, confirmRemove)
			}
			if v, ok := previewNotOpened.Load(previewKey(runKey(job), snapshotUnix)); ok {
				if opened := openedSincePreview(v.([]string), plan.preview.NotOpened); len(opened) > 0 {
					return nil, fmt.Errorf("the folders have changed since the preview: %s can be opened now, and the preview left it alone. Nothing was changed; preview again", strings.Join(opened, ", "))
				}
			}
			stage("safety", "")
			m, mpath, runs, err := a.applyRollbackMoves(ctx, plan, policy, verify, emit, who.linkGuard(), who.placeGuard())
			manifest, manifestPath = m, mpath
			return runs, err
		},
		Finish: func(success bool, extracted []pbscommon.PXARExtractedFile, runErr error) string {
			rollbackHolds.Delete(job.ID)
			if manifest == nil {
				return ""
			}
			for _, f := range extracted {
				if !f.Skipped && !f.IsDir && f.Path != "" {
					manifest.Restored = append(manifest.Restored, f.Path)
				}
			}
			eachLinkSkip(extracted, links.Expected(), notRestored)
			if success {
				manifest.Status = "done"
			} else {
				manifest.Status = "failed"
				if runErr != nil {
					manifest.Message = runErr.Error()
				}
			}
			if err := writeRollbackManifest(manifestPath, manifest); err != nil {
				writeDebugLog(fmt.Sprintf("Roll back: could not update %s: %v", manifestPath, err))
			}
			return rollbackSummary(manifest, manifestPath)
		},
		// Files that could not be set aside, or had a link on the way, were
		// left as they are, and files with a link on the way or in their
		// place were not restored: the roll back is not all done.
		Warnings: func() string {
			if manifest == nil {
				return ""
			}
			var warns []string
			switch n := len(manifest.MoveFailed); n {
			case 0:
			case 1:
				warns = append(warns, "1 file could not be set aside and was left as it is")
			default:
				warns = append(warns, fmt.Sprintf("%d files could not be set aside and were left as they are", n))
			}
			for _, w := range []string{linkLeftWarning(len(manifest.LinkLeft)), notRestoredWarning(len(manifest.NotRestored))} {
				if w != "" {
					warns = append(warns, w)
				}
			}
			return strings.Join(warns, "; ")
		},
	})
	return id, nil
}

// rollbackSummary is what the roll back of m did, for its message in the
// app, the web page and the text window: the files restored that were
// missing, those that replaced a changed one, those removed, and what was
// left undone (not restored, as a link or junction is on the way or in the
// place; set aside but not restored, which Undo puts back; left as it is).
func rollbackSummary(m *rollbackManifest, manifestPath string) string {
	restored := make(map[string]bool, len(m.Restored))
	for _, p := range m.Restored {
		restored[pathKey(filepath.Clean(plainDrivePath(p)))] = true
	}
	replaced, removed, setAside := 0, 0, 0
	for _, mv := range m.Moved {
		switch {
		case mv.Kind == "removed":
			removed++
		case restored[pathKey(filepath.Clean(plainDrivePath(mv.From)))]:
			replaced++
		default:
			setAside++
		}
	}
	summary := fmt.Sprintf("Restored %d files, replaced %d, removed %d", len(restored)-replaced, replaced, removed)
	if n := len(m.NotRestored); n > 0 {
		summary += fmt.Sprintf("; %d not restored, as a symbolic link or junction is on the way or in the place", n)
	}
	if setAside > 0 {
		summary += fmt.Sprintf("; %d set aside and not restored again, which Undo puts back", setAside)
	}
	if n := len(m.LinkLeft); n > 0 {
		summary += fmt.Sprintf("; %d left as they are, as a symbolic link or junction is on the way", n)
	}
	if len(m.MoveFailed) > 0 {
		summary += fmt.Sprintf("; first file not set aside: %s", m.MoveFailed[0])
	}
	return summary + ". Previous versions kept in " + filepath.Dir(manifestPath)
}

// waitForSetRun waits for the run of job started at or after since to finish,
// reading the job history (the run may be in this process or the service).
func (a *App) waitForSetRun(ctx context.Context, job ScheduledJob, since time.Time) error {
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("roll back cancelled while waiting for the backup")
		case <-tick.C:
		}
		hist, err := a.GetJobHistory()
		if err != nil {
			continue
		}
		for _, h := range hist {
			if !runOfSet(h, job) || h.Status == "running" {
				continue
			}
			ts, err := time.Parse(time.RFC3339, h.Timestamp)
			if err != nil || ts.Before(since.Add(-2*time.Second)) {
				continue
			}
			if h.Status == "success" || h.Status == "warning" {
				return nil
			}
			return fmt.Errorf("the backup before the roll back did not succeed (%s); nothing was changed", h.Status)
		}
	}
}

// applyRollbackMoves moves every file the roll back will replace or remove
// into the safety folder, records it in rollback.json, removes folders an
// exact roll back empties, and returns the restores still to run. guard, when
// set (the web page), is asked about the folder of each file before it is
// moved or removed (RestoreOptions.LinkGuard): a file in a folder reached
// through a link it refuses is left where it is. place, when set (the web
// page), is asked about each file and folder itself before it is moved or
// removed (RestoreOptions.PlaceGuard), and the restores get it.
func (a *App) applyRollbackMoves(ctx context.Context, p *rollbackPlan, policy string, verify bool, emit func(float64, string), guard, place func(string) string) (*rollbackManifest, string, []RestoreOptions, error) {
	stamp := time.Now().Format("20060102-150405")
	m := &rollbackManifest{
		JobID: p.job.ID, SetName: p.job.Name, SnapshotID: p.snap.ID, Policy: policy,
		Created: time.Now(), Status: "moving",
	}
	type folderWork struct {
		f       setFolder
		archive string
		safety  string // this folder's own safety subfolder
	}
	var work []folderWork
	var manifestPath string
	// made are the safety folders this roll back makes, top first: if it
	// stops before anything is moved, they go again (only while empty).
	var made []string
	noteMade := func(dirs ...string) {
		for _, d := range dirs {
			if _, err := os.Lstat(pbscommon.OSPath(d)); os.IsNotExist(err) {
				made = append(made, d)
			}
		}
	}
	unmake := func() {
		for i := len(made) - 1; i >= 0; i-- {
			_ = os.Remove(pbscommon.OSPath(made[i]))
		}
	}
	for _, f := range p.folders {
		archive := archiveFor(p.snap, f.Base)
		if _, planned := p.compares[f.Base]; archive == "" || !planned {
			continue
		}
		// The safety folder first, locked down, then the set's folders in it
		// (they inherit its permissions).
		// A link at any of its folders is refused, before and after they are
		// made: MkdirAll and the lock down would follow it (safetyFolderLink).
		safetyTop := rollbackSafetyRoot(f.Dir)
		setSafety := filepath.Join(safetyTop, safetyName(p.job.Name))
		root := filepath.Join(setSafety, stamp)
		linked := func() error {
			for _, d := range []string{safetyTop, setSafety, root} {
				if why := safetyFolderLink(d); why != "" {
					return fmt.Errorf("%s. Nothing was changed", why)
				}
			}
			return nil
		}
		if err := linked(); err != nil {
			unmake()
			return nil, "", nil, err
		}
		ours := false
		for _, r := range m.SafetyRoots {
			ours = ours || r == root
		}
		if p.recorded != nil && !ours {
			// A record of its own: never another roll back's of the same
			// second, whose record this one would write over.
			if _, err := os.Lstat(pbscommon.OSPath(root)); err == nil {
				unmake()
				return nil, "", nil, fmt.Errorf("a roll back of %s was started in this same second; start it again. Nothing was changed", p.job.Name)
			}
		}
		noteMade(safetyTop)
		if err := os.MkdirAll(safetyTop, 0o700); err != nil {
			unmake()
			return nil, "", nil, fmt.Errorf("cannot create the safety folder %s: %w. Nothing was changed", safetyTop, err)
		}
		if err := linked(); err != nil {
			unmake()
			return nil, "", nil, err
		}
		if err := secureSafetyFolder(safetyTop); err != nil {
			unmake()
			return nil, "", nil, fmt.Errorf("%w. Nothing was changed", err)
		}
		noteMade(setSafety, root)
		if err := os.MkdirAll(root, 0o700); err != nil {
			unmake()
			return nil, "", nil, fmt.Errorf("cannot create the safety folder %s: %w. Nothing was changed", root, err)
		}
		if err := linked(); err != nil {
			unmake()
			return nil, "", nil, err
		}
		if manifestPath == "" {
			manifestPath = filepath.Join(root, "rollback.json")
		}
		found := false
		for _, r := range m.SafetyRoots {
			if r == root {
				found = true
			}
		}
		if !found {
			m.SafetyRoots = append(m.SafetyRoots, root)
		}
		// A machine set's base is an image key ("drive-sata1.img.fidx@<offset>:
		// Documents"), not a folder name Windows accepts: use the live folder's
		// own name there, numbered if two folders share it.
		sub := f.Base
		if isImageBase(sub) {
			sub = safetyName(filepath.Base(f.Dir))
			for n, name := 2, sub; ; n++ {
				taken := false
				for _, w := range work {
					if w.safety == filepath.Join(root, name) {
						taken = true
					}
				}
				if !taken {
					sub = name
					break
				}
				name = fmt.Sprintf("%s (%d)", sub, n)
			}
		}
		work = append(work, folderWork{f: f, archive: archive, safety: filepath.Join(root, sub)})
	}
	if manifestPath == "" {
		return nil, "", nil, fmt.Errorf("none of the set's folders is in this snapshot")
	}
	// Stopped before anything is moved: the record and the folders made for
	// it go again, so nothing is left behind.
	undo := func() {
		_ = os.Remove(pbscommon.OSPath(manifestPath))
		unmake()
	}
	if err := writeRollbackManifest(manifestPath, m); err != nil {
		undo()
		return nil, "", nil, fmt.Errorf("cannot write %s: %w. Nothing was changed", manifestPath, err)
	}
	// The record is written first: the store takes the folders of a roll
	// back only once its record is there (checkRunFolderEntry).
	if p.recorded != nil {
		if err := p.recorded(manifestPath, m); err != nil {
			undo()
			return nil, "", nil, fmt.Errorf("cannot record the folders of this roll back: %w. Nothing was changed", err)
		}
	}
	if p.recheck != nil {
		if err := p.recheck(); err != nil {
			if p.forget != nil {
				p.forget(manifestPath)
			}
			undo()
			return nil, "", nil, fmt.Errorf("%w. Nothing was changed", err)
		}
	}

	total := 0
	for _, w := range work {
		c := p.compares[w.f.Base]
		if policy != rollbackMissing {
			total += len(c.Changed)
		}
		if policy == rollbackExact {
			total += len(c.New)
		}
	}
	done := 0
	includes := map[string][]string{}
	roots := map[string]string{}
	guarded := map[string]string{}
	refused := func(dir string) string {
		if guard == nil {
			return ""
		}
		why, ok := guarded[dir]
		if !ok {
			why = guard(dir)
			guarded[dir] = why
		}
		return why
	}
	// A machine set's folders: nothing is moved, removed or restored through
	// a symbolic link or junction between the set's folder and the file, as
	// it is on disk now, nor below a set's folder that is no longer the one
	// the run started with (setLinkGuard.check); such a file is left as it
	// is. link: the reason is a link (LinkLeft, NotRestored), not a folder
	// that cannot be looked at (MoveFailed, or the restore's own failure).
	links := p.links
	if links == nil {
		var lerr error
		if links, lerr = newSetLinkGuard(p.job, nil); lerr != nil {
			if p.forget != nil {
				p.forget(manifestPath)
			}
			undo()
			return nil, "", nil, fmt.Errorf("%w. Nothing was changed", lerr)
		}
	}
	throughLink := func(full string) (why string, link bool) {
		if p.job.BackupType != "machine" {
			return "", false
		}
		return links.check(full)
	}
	move := func(w folderWork, rel, kind string) bool {
		from := filepath.Join(w.f.Dir, filepath.FromSlash(rel))
		to := filepath.Join(w.safety, filepath.FromSlash(rel))
		done++
		if done%200 == 0 || done == total {
			emit(0.03+0.07*float64(done)/float64(max(total, 1)), fmt.Sprintf("Moving files aside: %d of %d", done, total))
		}
		if why, link := throughLink(from); why != "" && !link {
			m.MoveFailed = append(m.MoveFailed, fmt.Sprintf("%s: %s", from, why))
			return false
		} else if why != "" {
			// Its own count and message (linkLeftWarning): left as it is
			// for the link, not as a move that failed.
			m.LinkLeft = append(m.LinkLeft, fmt.Sprintf("%s: %s", from, why))
			writeDebugLog(fmt.Sprintf("Roll back: %s was left as it is: %s", from, why))
			if len(m.LinkLeft) <= linkSkipsLogged {
				LogMessage("Restore", "warning", fmt.Sprintf("Roll back: %s was left as it is: %s", from, why), "", "", nil)
			}
			return false
		}
		if why := refused(filepath.Dir(from)); why != "" {
			m.MoveFailed = append(m.MoveFailed, fmt.Sprintf("%s: %s", from, why))
			return false
		}
		if place != nil {
			if why := place(from); why != "" {
				m.MoveFailed = append(m.MoveFailed, fmt.Sprintf("%s: %s", from, why))
				return false
			}
		}
		// OSPath: a name Windows takes for a device (com1, nul.txt) is only
		// reached in its \\?\ form.
		if err := os.MkdirAll(pbscommon.OSPath(filepath.Dir(to)), 0o700); err == nil {
			if err = os.Rename(pbscommon.OSPath(from), pbscommon.OSPath(to)); err == nil {
				m.Moved = append(m.Moved, rollbackMove{From: from, To: to, Kind: kind})
				return true
			} else {
				m.MoveFailed = append(m.MoveFailed, fmt.Sprintf("%s: %v", from, err))
			}
		} else {
			m.MoveFailed = append(m.MoveFailed, fmt.Sprintf("%s: %v", from, err))
		}
		return false
	}
	for _, w := range work {
		c := p.compares[w.f.Base]
		var restore []string
		for _, ms := range c.Missing {
			full := filepath.Join(w.f.Dir, filepath.FromSlash(ms.Path))
			// Not a link (a folder that cannot be looked at): left to the
			// restore, which meets the same answer and fails the file.
			if why, link := throughLink(full); link {
				m.NotRestored = append(m.NotRestored, fmt.Sprintf("%s: %s", full, why))
				noteLinkSkip("Roll back", full, why, len(m.NotRestored))
				continue
			}
			restore = append(restore, ms.Path)
			m.CreatedDirs = append(m.CreatedDirs, missingParents(w.f.Dir, ms.Path, guard == nil)...)
		}
		if policy != rollbackMissing {
			for _, ch := range c.Changed {
				if ctx.Err() != nil {
					break
				}
				if move(w, ch.Snap.Path, "replaced") {
					restore = append(restore, ch.Snap.Path)
				}
			}
		}
		if policy == rollbackExact {
			for _, n := range c.New {
				if ctx.Err() != nil {
					break
				}
				move(w, n.Path, "removed")
			}
			// Folders the snapshot does not have, deepest first, if now empty.
			dirs := append([]IndexEntry(nil), c.NewDirs...)
			sort.Slice(dirs, func(i, j int) bool { return len(dirs[i].Path) > len(dirs[j].Path) })
			for _, d := range dirs {
				full := filepath.Join(w.f.Dir, filepath.FromSlash(d.Path))
				if why, _ := throughLink(full); why != "" || refused(filepath.Dir(full)) != "" || place != nil && place(full) != "" {
					continue
				}
				if os.Remove(pbscommon.OSPath(full)) == nil {
					m.RemovedDirs = append(m.RemovedDirs, full)
				}
			}
		}
		if len(restore) > 0 {
			includes[w.archive] = restore
			roots[w.archive] = w.f.Dir
		}
		if ctx.Err() != nil {
			break
		}
	}
	m.CreatedDirs = dedupeStrings(m.CreatedDirs)
	m.Status = "restoring"
	if err := writeRollbackManifest(manifestPath, m); err != nil {
		writeDebugLog(fmt.Sprintf("Roll back: could not update %s: %v", manifestPath, err))
	}
	if ctx.Err() != nil {
		return m, manifestPath, nil, fmt.Errorf("roll back cancelled while moving files aside; use Undo to put back the %d files already moved", len(m.Moved))
	}
	if len(includes) == 0 {
		return m, manifestPath, nil, nil
	}
	o := restoreOptsFor(p.cfg, setBackupID(p.job), p.snap.Unix)
	o.Mode = RestoreModeOriginal
	o.ArchiveRoots = roots
	o.ArchiveIncludes = includes
	o.KeepExisting = true // everything being replaced has been moved aside
	o.RestoreACLs = true
	o.VerifyAfterRestore = verify
	o.ParallelExtraction = a.config != nil && a.config.ParallelRestore
	o.PlaceGuard = place
	return m, manifestPath, []RestoreOptions{o}, nil
}

// missingParents returns the folders above rel (inside dir) that do not
// exist yet, so an undo can remove the ones the restore created, deepest
// first. They are looked at from the top down. With throughLinks (the app)
// a link or junction on the way is followed, as the restore follows it, so
// an undo also removes the folders made below a junction to another local
// folder. Without (the web page, whose restore has a link guard), a link
// is not looked through, and nothing below it is listed: a link to another
// computer is never reached (the restore itself asks its guard about it).
func missingParents(dir, rel string, throughLinks bool) []string {
	stop := filepath.Clean(dir)
	parent := filepath.Dir(filepath.Join(stop, filepath.FromSlash(rel)))
	if len(parent) <= len(stop) || !strings.HasPrefix(parent, stop) {
		return nil
	}
	var out []string
	cur, missing := stop, false
	for _, name := range strings.Split(strings.Trim(parent[len(stop):], `\/`), string(filepath.Separator)) {
		if name == "" {
			continue
		}
		cur = filepath.Join(cur, name)
		if !missing {
			fi, err := os.Lstat(pbscommon.OSPath(cur))
			if err == nil && pbscommon.IsLinkEntry(cur, fi) {
				if !throughLinks {
					return nil
				}
				_, err = os.Stat(pbscommon.OSPath(cur))
			}
			if err == nil {
				continue
			}
			missing = true
		}
		out = append(out, cur)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func dedupeStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func writeRollbackManifest(path string, m *rollbackManifest) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(path, data, 0o600)
}

// RollbackRecord is a roll back that left a safety folder.
type RollbackRecord struct {
	Path       string `json:"path"` // its rollback.json
	SnapshotID string `json:"snapshotId"`
	Policy     string `json:"policy"`
	Created    string `json:"created"`
	Status     string `json:"status"`
	Moved      int    `json:"moved"`
	Removed    int    `json:"removed"`
	Restored   int    `json:"restored"`
	Bytes      int64  `json:"bytes"` // size of what the safety folder holds
}

// ListRollbacks lists the set's earlier roll backs that can still be undone
// or cleaned up, newest first.
func (a *App) ListRollbacks(jobID string) ([]RollbackRecord, error) {
	return a.listRollbacksFor(appActor, jobID)
}

// listRollbacksFor is ListRollbacks for who: from the web page, a set with a
// folder the page may not reach (actor.mayReadSet) is refused before any of
// its folders is looked at.
func (a *App) listRollbacksFor(who actor, jobID string) ([]RollbackRecord, error) {
	// As saved, also with none of its own folders mapping now: its roll backs
	// of folders chosen for them are still listed.
	job, err := a.findSetJob(jobID)
	if err != nil {
		return nil, err
	}
	if err := who.mayReadSet(job); err != nil {
		return nil, err
	}
	// A share that does not connect just has no records listed, as before.
	release, _ := a.holdShares(setWriteDirs(job, "")...)
	defer release()
	seen := map[string]bool{}
	var out []RollbackRecord
	var bases []string
	// The set's folders, and those of its roll backs done with folders chosen
	// for them (in the service's own store, not taken from any record).
	// Only these folders is an administrator's: a web page user who is not
	// one sees the set's own roll backs only.
	var stored []runFolderRecord
	if !who.Web || who.Admin {
		stored = a.runFolderRecords(job.ID)
	}
	dirs := setWriteDirs(job, "")
	for _, r := range stored {
		dirs = append(dirs, r.Folders...)
	}
	for _, d := range dirs {
		// Also where earlier versions kept them (rollbackSafetyRoots).
		for _, r := range rollbackSafetyRoots(d) {
			bases = append(bases, filepath.Join(r, safetyName(job.Name)))
		}
	}
	for _, base := range bases {
		if seen[base] {
			continue
		}
		seen[base] = true
		// Nothing is read through a link at the safety folder or in it
		// (safetyFolderLink); from the web page the way to it is also held to
		// the share rule (checkWebReach), so a link above it cannot lead the
		// service to another computer.
		if who.Web {
			if err := checkWebReach(base); err != nil {
				writeDebugLog(fmt.Sprintf("Roll back records in %s not listed: %v", base, err))
				continue
			}
		}
		if why := safetyFolderLink(filepath.Dir(base)); why != "" {
			writeDebugLog("Roll back records not listed: " + why)
			continue
		}
		if why := safetyFolderLink(base); why != "" {
			writeDebugLog("Roll back records not listed: " + why)
			continue
		}
		items, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, it := range items {
			mp := filepath.Join(base, it.Name(), "rollback.json")
			if why := safetyChainLink(mp); why != "" {
				writeDebugLog("Roll back record not listed: " + why)
				continue
			}
			m, err := readRollbackManifest(mp)
			if err != nil || m.JobID != job.ID {
				continue
			}
			if err := checkRollbackRecordWith(job, mp, m, stored); err != nil {
				writeDebugLog(fmt.Sprintf("Roll back record not listed: %v", err))
				continue
			}
			r := RollbackRecord{Path: mp, SnapshotID: m.SnapshotID, Policy: m.Policy, Created: m.Created.Format(time.RFC3339), Status: m.Status}
			for _, mv := range m.Moved {
				if mv.Kind == "removed" {
					r.Removed++
				} else {
					r.Moved++
				}
				if fi, err := os.Lstat(pbscommon.OSPath(mv.To)); err == nil {
					r.Bytes += fi.Size()
				}
			}
			r.Restored = len(m.Restored)
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created > out[j].Created })
	return out, nil
}

func readRollbackManifest(path string) (*rollbackManifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m rollbackManifest
	if err := json.Unmarshal(stripUTF8BOM(data), &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// checkManifestPath makes sure path is a rollback.json inside a safety folder.
func checkManifestPath(path string) error {
	clean := filepath.Clean(path)
	if filepath.Base(clean) != "rollback.json" || !strings.Contains(filepath.ToSlash(clean), "/"+pbscommon.RollbackSafetyFolder+"/") {
		return fmt.Errorf("not a roll back record: %s", path)
	}
	return nil
}

// UndoRollback puts the folders back as they were before a roll back: the
// files it restored are deleted, the files it moved aside go back, folders it
// removed are made again and folders it created are removed if empty.
func (a *App) UndoRollback(manifestPath string) (string, error) {
	return a.undoRollbackFor(appActor, manifestPath)
}

// openRollbackRecord reads the roll back record at manifestPath with its
// Backup Set, after checking that it is one (checkManifestPath,
// checkRollbackRecord). what is the word for what was not done ("changed",
// "deleted").
func (a *App) openRollbackRecord(manifestPath, what string) (*rollbackManifest, ScheduledJob, error) {
	if err := checkManifestPath(manifestPath); err != nil {
		return nil, ScheduledJob{}, err
	}
	// Nothing is read or done through a link in its place (safetyFolderLink).
	if why := safetyChainLink(manifestPath); why != "" {
		return nil, ScheduledJob{}, fmt.Errorf("%s; nothing was %s", why, what)
	}
	m, err := readRollbackManifest(manifestPath)
	if err != nil {
		return nil, ScheduledJob{}, err
	}
	// The set as saved, also when none of its own folders maps now: a roll
	// back of folders chosen for it is checked against those (stored).
	job, err := a.findSetJob(m.JobID)
	if err != nil {
		return nil, ScheduledJob{}, fmt.Errorf("the Backup Set of this roll back cannot be read (%v); nothing was %s", err, what)
	}
	stored := a.runFolderRecords(job.ID)
	if err := checkRollbackRecordWith(job, manifestPath, m, stored); err != nil {
		return nil, ScheduledJob{}, fmt.Errorf("%w; nothing was %s", err, what)
	}
	// A roll back of folders chosen for it: those folders are checked and
	// held as the set's are (a copy of the set, never saved).
	// The set's own folders stay: none saved means its default ones
	// (imageSetFolders), which are given by name before the others join.
	if run := runFoldersOfRecord(stored, job.ID, manifestPath, m); len(run) > 0 && job.BackupType == "machine" {
		// Nothing is done through a link or junction put in place of one
		// of them, or of a folder above it, since the roll back.
		for _, d := range run {
			if err := runFolderLinkProblem(filepath.Clean(d)); err != nil {
				return nil, ScheduledJob{}, fmt.Errorf("a folder of this roll back has changed: %w; nothing was %s", err, what)
			}
		}
		base := job.ImageFolders
		if len(base) == 0 {
			base = defaultImageFolders()
		}
		job.ImageFolders = append(append([]string(nil), base...), run...)
		job.runFolders = true
		job.runDirs = append([]string(nil), run...)
	}
	return m, job, nil
}

// undoRollbackFor is UndoRollback for who (actor.go).
func (a *App) undoRollbackFor(who actor, manifestPath string) (string, error) {
	if err := who.mayChange(); err != nil {
		return "", err
	}
	releaseRecord, err := a.holdShares(manifestPath)
	if err != nil {
		return "", err
	}
	defer releaseRecord()
	m, job, err := a.openRollbackRecord(manifestPath, "changed")
	if err != nil {
		return "", err
	}
	// A machine set's own folders: nothing is put back or removed through a
	// link or junction put in place of one of them, or of a folder above it.
	// (Delete kept versions works only in the safety folders, and is not
	// stopped by one.)
	if err := checkSetFolderLinks(job); err != nil {
		return "", fmt.Errorf("%w; nothing was changed", err)
	}
	if err := who.mayWriteSet(job, ""); err != nil {
		return "", err
	}
	releaseSet, err := a.holdShares(setWriteDirs(job, "")...)
	if err != nil {
		return "", err
	}
	defer releaseSet()
	if m.Status == "undone" {
		return "", fmt.Errorf("this roll back has already been undone")
	}
	if rollbackHeld(m.JobID) {
		return "", fmt.Errorf("a roll back of this set is running")
	}
	release := acquireOperationSlot(opRequest{name: "Undo roll back: " + m.SetName, kind: opExclusive}, nil)
	defer release()
	movedFrom := map[string]bool{}
	for _, mv := range m.Moved {
		movedFrom[mv.From] = true
	}
	var problems []string
	// From the web page, nothing is removed or put back through a link that
	// leads where a path typed there may not (actor.linkGuard).
	// Nor in the service's own folders (actor.placeGuard).
	guard, guarded, place := who.linkGuard(), map[string]string{}, who.placeGuard()
	// In the folders of a roll back of folders chosen for it, and in every
	// folder of a machine set: no link or junction between the folder and
	// the file, and each folder still the one it was when Undo started
	// (setLinkGuard.check), checked just before each removal and each file
	// put back.
	links, err := newSetLinkGuard(job, nil)
	if err != nil {
		return "", fmt.Errorf("%w; nothing was changed", err)
	}
	// The link guard first: the place guard looks at where the folder leads.
	refused := func(p string) string {
		if why, _ := links.check(p); why != "" {
			return why
		}
		if guard != nil {
			dir := filepath.Dir(p)
			why, ok := guarded[dir]
			if !ok {
				why = guard(dir)
				guarded[dir] = why
			}
			if why != "" {
				return why
			}
		}
		if place != nil {
			return place(p)
		}
		return ""
	}
	deleted := 0
	for _, p := range m.Restored {
		if movedFrom[p] {
			continue // removed below, just before its old version goes back
		}
		if why := refused(p); why != "" {
			problems = append(problems, fmt.Sprintf("%s: %s", p, why))
			continue
		}
		if err := removeFileForce(p); err != nil && !os.IsNotExist(err) {
			problems = append(problems, fmt.Sprintf("%s: %v", p, err))
		} else {
			deleted++
		}
	}
	back := 0
	for _, mv := range m.Moved {
		// Lstat: a kept symbolic link is the copy itself, and a relative one
		// no longer resolves from the safety folder.
		if _, err := os.Lstat(pbscommon.OSPath(mv.To)); err != nil {
			problems = append(problems, fmt.Sprintf("%s: the kept copy is gone", mv.From))
			continue
		}
		if why := refused(mv.From); why != "" {
			problems = append(problems, fmt.Sprintf("%s: %s", mv.From, why))
			continue
		}
		if err := os.MkdirAll(pbscommon.OSPath(filepath.Dir(mv.From)), 0o755); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", mv.From, err))
			continue
		}
		// Asked again now that the folders are there: a set's folder made
		// just now is taken as the one of this Undo only if nothing above it
		// is a link (setLinkGuard.rootChanged).
		if why := refused(mv.From); why != "" {
			problems = append(problems, fmt.Sprintf("%s: %s", mv.From, why))
			continue
		}
		if err := removeFileForce(mv.From); err != nil && !os.IsNotExist(err) {
			problems = append(problems, fmt.Sprintf("%s: %v", mv.From, err))
			continue
		}
		if err := os.Rename(pbscommon.OSPath(mv.To), pbscommon.OSPath(mv.From)); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", mv.From, err))
			continue
		}
		back++
	}
	for _, d := range m.RemovedDirs {
		if refused(d) == "" {
			_ = os.MkdirAll(pbscommon.OSPath(d), 0o755)
		}
	}
	dirs := append([]string(nil), m.CreatedDirs...)
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
	for _, d := range dirs {
		if refused(d) == "" {
			_ = os.Remove(pbscommon.OSPath(d)) // only succeeds when empty
		}
	}
	if len(problems) == 0 {
		m.Status = "undone"
	} else {
		m.Message = fmt.Sprintf("Undo left %d problem(s): %s", len(problems), strings.Join(problems[:min(len(problems), 20)], "; "))
	}
	if err := writeRollbackManifest(manifestPath, m); err != nil {
		writeDebugLog(fmt.Sprintf("Undo roll back: could not update %s: %v", manifestPath, err))
	}
	msg := fmt.Sprintf("Undo roll back of %s: %d files put back, %d restored files removed", m.SetName, back, deleted)
	level := "info"
	if len(problems) > 0 {
		// Done, but not all of it: "completed with warnings" (amber on the
		// page, which looks for those words), never a plain success.
		msg = completedWithWarnings("Undo roll back", []string{fmt.Sprintf("%d files put back, %d restored files removed, %d %s left (see the debug log)",
			back, deleted, len(problems), map[bool]string{true: "problem", false: "problems"}[len(problems) == 1])})
		level = "warning"
		for _, p := range problems {
			writeDebugLog("Undo roll back: " + p)
		}
	}
	LogMessage("Restore", level, msg, "", "", nil)
	if len(problems) == 0 {
		// Nothing left in it but the record: tidy it away.
		for _, r := range m.SafetyRoots {
			removeEmptyTree(r, manifestPath)
		}
		// The record went with it: what the store kept for it goes too.
		if _, err := os.Lstat(pbscommon.OSPath(manifestPath)); os.IsNotExist(err) {
			a.forgetRunFolders(job.ID, manifestPath)
		}
	}
	return msg, nil
}

// removeFileForce deletes a file, clearing a read-only attribute that would
// stop Windows from deleting it.
func removeFileForce(p string) error {
	p = pbscommon.OSPath(p) // a name Windows takes for a device (com1, nul.txt)
	err := os.Remove(p)
	if err == nil || os.IsNotExist(err) {
		return err
	}
	if fi, serr := os.Lstat(p); serr == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o200 == 0 {
		if os.Chmod(p, fi.Mode().Perm()|0o200) == nil {
			return os.Remove(p)
		}
	}
	return err
}

// removeEmptyTree removes root if it holds nothing but empty folders and keep.
func removeEmptyTree(root, keep string) {
	hasFiles := false
	// The \\?\ form reaches kept copies named with a trailing dot or space.
	lroot, lkeep := pbscommon.LongPath(root), pbscommon.LongPath(keep)
	_ = filepath.WalkDir(lroot, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && p != lkeep {
			hasFiles = true
			return filepath.SkipAll
		}
		return nil
	})
	if !hasFiles {
		_ = os.RemoveAll(lroot)
	}
}

// DeleteRollbackCopies deletes a roll back's safety folder (the old versions
// it kept). The roll back can no longer be undone afterwards.
func (a *App) DeleteRollbackCopies(manifestPath string) error {
	return a.deleteRollbackCopiesFor(appActor, manifestPath)
}

// keptCopiesWarning is what Delete kept versions answers when it deleted
// some of the copies but kept others, as a link or junction was in the way:
// it says "completed with warnings", so the app shows it in amber, and the
// record stays.
type keptCopiesWarning struct{ msg string }

func (w *keptCopiesWarning) Error() string { return w.msg }

// deleteRollbackCopiesFor is DeleteRollbackCopies for who (actor.go).
func (a *App) deleteRollbackCopiesFor(who actor, manifestPath string) error {
	if err := who.mayChange(); err != nil {
		return err
	}
	releaseRecord, err := a.holdShares(manifestPath)
	if err != nil {
		return err
	}
	defer releaseRecord()
	m, job, err := a.openRollbackRecord(manifestPath, "deleted")
	if err != nil {
		return err
	}
	if err := who.mayWriteSet(job, ""); err != nil {
		return err
	}
	releaseSet, err := a.holdShares(setWriteDirs(job, "")...)
	if err != nil {
		return err
	}
	defer releaseSet()
	for _, r := range m.SafetyRoots {
		if err := checkManifestPath(filepath.Join(r, "rollback.json")); err != nil {
			return err
		}
	}
	// The record's own safety folder last: it goes only once every other one
	// has, so a record whose copies were not all deleted stays, and Delete
	// kept versions can be asked again.
	own := filepath.Dir(manifestPath)
	roots := make([]string, 0, len(m.SafetyRoots))
	for _, r := range m.SafetyRoots {
		if !samePath(r, own) {
			roots = append(roots, r)
		}
	}
	if len(roots) < len(m.SafetyRoots) {
		roots = append(roots, own)
	}
	var kept []string
	for _, r := range roots {
		if samePath(r, own) && len(kept) > 0 {
			break
		}
		// Nothing removed through a link or junction in the place of the
		// safety folder or a folder of it (safetyChainLink): that one is
		// kept, with a warning, and the others go. (RemoveAll works by path:
		// a link swapped in at the very moment it runs can still be followed.)
		if why := safetyChainLink(filepath.Join(r, "rollback.json")); why != "" {
			LogMessage("Restore", "warning", fmt.Sprintf("The copies kept in %s were not deleted: %s", r, why), "", "", nil)
			kept = append(kept, fmt.Sprintf("the copies kept in %s were not deleted: %s", r, why))
			continue
		}
		// Kept copies can be read-only, which stops Windows deleting them.
		lr := pbscommon.LongPath(r) // reaches names ending in a dot or space
		_ = filepath.WalkDir(lr, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				if fi, ierr := d.Info(); ierr == nil && fi.Mode().Perm()&0o200 == 0 {
					_ = os.Chmod(p, fi.Mode().Perm()|0o200)
				}
			}
			return nil
		})
		if err := os.RemoveAll(lr); err != nil {
			return err
		}
	}
	if len(kept) > 0 {
		// Not all done: the record and what the store keeps for it stay.
		return &keptCopiesWarning{msg: completedWithWarnings("Delete kept versions", append(kept, "the roll back's record is kept, so Delete kept versions can be asked again"))}
	}
	// The record is gone: so is what the store kept for it.
	a.forgetRunFolders(job.ID, manifestPath)
	LogMessage("Restore", "info", fmt.Sprintf("Deleted the copies kept by the roll back of %s to %s", m.SetName, m.SnapshotID), "", "", nil)
	return nil
}

// ---- one operation, several restores ------------------------------------------

type setRestoreOp struct {
	Label string
	// NameKey/NameParams: Label for Reports in the user's language.
	NameKey    string
	NameParams msgParams
	Kind       string // "undelete" or "rollback"
	BackupID   string
	Snapshot   string
	Dest       string
	Verify     bool
	Runs       []RestoreOptions
	// Shares are the folders written to; those on a network share are
	// connected with their server's saved login while the operation runs.
	Shares []string
	// LinkGuard is given to each restore (RestoreOptions.LinkGuard).
	LinkGuard func(dir string) string
	// PlaceGuard is given to each restore (RestoreOptions.PlaceGuard).
	PlaceGuard func(fullPath string) string
	// LinkTargetGuard, NoLinksInPlace and ExpectedSkip are given to each
	// restore too (RestoreOptions): those of a run in a machine set's folders
	// (setLinkGuard).
	LinkTargetGuard func(fullPath string) string
	NoLinksInPlace  bool
	ExpectedSkip    func(why string) bool
	// Recheck, if set, is asked just before each restore starts: an error
	// stops the operation there (the folders chosen for the run, checked
	// again: recheckRunFolders).
	Recheck func() error
	// Narrow, if set, is given each restore just after Recheck, and may
	// leave files out of it (those of a machine set's folders with a link on
	// the way: narrowThroughLinks), which it reports itself; false: none is
	// left, and that restore is not run.
	Narrow func(o *RestoreOptions) bool
	// BeforeSlot runs before the operation slot is taken (Roll back waits
	// there for the backup it started, which needs the slot itself). Stop
	// cancels its ctx.
	BeforeSlot func(ctx context.Context, emit func(float64, string), stage func(string, string)) error
	// Prepare runs inside the operation slot before the restores and may
	// return the restores to run (Roll back computes them there).
	Prepare func(ctx context.Context, emit func(float64, string), stage func(string, string)) ([]RestoreOptions, error)
	// Finish runs after the restores; its text is added to the result.
	Finish func(success bool, extracted []pbscommon.PXARExtractedFile, err error) string
	// Warnings, if set, is asked after Finish of a run that succeeded: what
	// it left undone ("" for nothing), so the run completes with warnings.
	Warnings func() string
}

// runSetRestore runs an Undelete or Roll back as one restore on the restore
// card: same events, Stop, Reports entry and notification as RestoreSnapshot.
// It returns the run's id (restore_runs.go).
func (a *App) runSetRestore(op setRestoreOp) string {
	// Registered before it waits for anything, so Stop on its card reaches it
	// while it waits for its backup or its turn, and never another run.
	run, ctx := newRestoreRun()
	emit := func(percent float64, message string) {
		markRestoreProgress()
		if a.cliProgress != nil {
			a.cliProgress(percent, message)
		}
		if a.ctx == nil {
			return
		}
		a.emitEvent("restore:progress", map[string]interface{}{
			"percent": percent, "message": message, "name": op.Label, "run": run.id,
		})
	}
	stage := func(name, detail string) {
		markRestoreProgress()
		if a.ctx != nil {
			a.emitEvent("restore:stage", map[string]interface{}{"stage": name, "detail": detail})
		}
	}
	a.UpdateTrayTooltip(op.Label)
	go func() {
		defer run.done()
		start := time.Now()
		var extracted []pbscommon.PXARExtractedFile
		var files int
		var bytes int64
		var verified int
		var verifyFails []string
		// The entries restored under another name, as Windows refuses theirs
		// (a backup made on Linux or macOS): listed at the end.
		var renamed pbscommon.NameChanges
		var err error
		detailsRefused := 0    // entries whose details the place guard refused
		stoppedBefore := false // Stop while the backup before a roll back ran
		if op.BeforeSlot != nil {
			// CancelRestore without a run id reaches it here too, as before.
			pctx, pcancel := context.WithCancel(ctx)
			setPendingSetOpCancel(pcancel)
			err = op.BeforeSlot(pctx, emit, stage)
			setPendingSetOpCancel(nil)
			stoppedBefore = stoppedByUser(pctx, err)
			pcancel()
		}
		var h *opHandle
		if err == nil {
			// Undelete and Roll back put files back into folders other sets
			// may be reading: they run alone (operation_queue.go). Stop while
			// it waits ends the wait.
			h, err = acquireOperation(ctx, opRequest{name: op.Label, kind: opExclusive}, func(waitingFor string) {
				emit(0.01, queuedMessage(op.Label, waitingFor))
			})
		}
		defer func() {
			h.Release()
			a.refreshRunningTooltip()
		}()
		// Only a run that has its turn counts as running: one that ended
		// before (its backup failed, or Stop while it waited) touches neither
		// the stall watch nor another run.
		if h != nil {
			run.start()
			markRestoreStarted()
			defer markRestoreDone()
		}
		func() {
			if err != nil {
				return
			}
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("%s panic: %v", op.Kind, r)
					writeDebugLog(fmt.Sprintf("CRITICAL: %s panic: %v\n%s", op.Kind, r, debug.Stack()))
				}
			}()
			// Folders on a network share: connected with their server's saved
			// login for the whole operation (share_logins.go).
			release, serr := a.holdShares(op.Shares...)
			if serr != nil {
				err = serr
				return
			}
			defer release()
			runs := op.Runs
			if op.Prepare != nil {
				runs, err = op.Prepare(ctx, emit, stage)
				if err != nil {
					return
				}
			}
			var fileMu sync.Mutex
			var lastFile time.Time
			for i, o := range runs {
				if ctx.Err() != nil {
					err = fmt.Errorf("%s cancelled", op.Kind)
					return
				}
				if op.Recheck != nil {
					if err = op.Recheck(); err != nil {
						return
					}
				}
				if op.Narrow != nil && !op.Narrow(&o) {
					continue
				}
				lo, hi := 0.10, 1.0
				if op.Prepare == nil {
					lo = 0
				}
				span := (hi - lo) / float64(len(runs))
				base := lo + span*float64(i)
				detail := ""
				if len(runs) > 1 {
					detail = fmt.Sprintf("snapshot %d/%d", i+1, len(runs))
				}
				o.Ctx = ctx
				o.LinkGuard = op.LinkGuard
				o.PlaceGuard = op.PlaceGuard
				o.LinkTargetGuard = op.LinkTargetGuard
				o.NoLinksInPlace = op.NoLinksInPlace
				o.ExpectedSkip = op.ExpectedSkip
				o.OnProgress = func(p float64, msg string) {
					if detail != "" {
						msg = detail + ": " + msg
					}
					emit(base+span*p, msg)
				}
				o.OnStage = func(s, d string) {
					if d == "" {
						d = detail
					}
					stage(s, d)
				}
				o.OnFile = func(path string) {
					fileMu.Lock()
					if time.Since(lastFile) < 200*time.Millisecond {
						fileMu.Unlock()
						return
					}
					lastFile = time.Now()
					fileMu.Unlock()
					if a.ctx != nil {
						a.emitEvent("restore:file", map[string]interface{}{"path": path})
					}
				}
				o.OnStats = func(s *RestoreProgressStats) {
					markRestoreProgress()
					if a.ctx != nil {
						a.emitEvent("restore:stats", restoreStatsEvent(s))
					}
				}
				o.OnSummary = func(f, d int, b int64) { files += f; bytes += b }
				o.OnNameChange = renamed.Add
				o.OnVerifySummary = func(v int, fails []string) { verified += v; verifyFails = append(verifyFails, fails...) }
				o.OnExtracted = func(ex []pbscommon.PXARExtractedFile) { extracted = append(extracted, ex...) }
				if rerr := RestoreSnapshotInline(o); rerr != nil {
					// Completed, with details left out: the next snapshot
					// goes on, and the run ends with warnings.
					if w := restoreWarningsOf(rerr); w != nil {
						detailsRefused += w.DetailsRefused
						continue
					}
					err = shareIOError(o.DestPath, rerr)
					return
				}
			}
		}()
		success := err == nil
		extra := ""
		if op.Finish != nil {
			extra = op.Finish(success, extracted, err)
		}
		what := map[string]string{"undelete": "Undelete", "rollback": "Roll back"}[op.Kind]
		msg := fmt.Sprintf("%s completed: %d files (%s)", what, files, formatByteSize(uint64(bytes)))
		if op.Kind == "rollback" && extra != "" {
			msg = what + " completed. " + extra
		}
		// Completed, but not all of it: amber, with the count.
		var warns []string
		if success {
			if detailsRefused > 0 {
				warns = append(warns, (&RestoreWarnings{DetailsRefused: detailsRefused}).Detail())
			}
			if op.Warnings != nil {
				if w := op.Warnings(); w != "" {
					warns = append(warns, w)
				}
			}
		}
		if len(warns) > 0 {
			msg = completedWithWarnings(what, warns)
			if op.Kind == "rollback" && extra != "" {
				msg += " " + extra
			}
		}
		stopped := stoppedBefore || stoppedByUser(ctx, err)
		switch {
		case stopped:
			writeDebugLog(fmt.Sprintf("%s stopped by the user: %v", what, err))
			msg = setOpStoppedMsg(what, extra)
		case err != nil:
			msg = fmt.Sprintf("%s failed: %s", what, err.Error())
			if extra != "" {
				msg += ". " + extra
			}
		}
		level, status := stoppedRunOutcome(success, stopped)
		if success && len(warns) > 0 {
			level, status = "warning", "warning"
		}
		LogMessage("Restore", level, msg, "", "", nil)
		renamedCount, renamedFirst := renamed.Result()
		if renamedCount > 0 {
			LogMessage("Restore", "info", renamedMessage(renamedCount), "", "", nil)
			for _, l := range renamed.Lines("and %d more, see the log") {
				LogMessage("Restore", "info", l, "", "", nil)
			}
		}
		if herr := a.appendJobHistory(JobHistory{
			ID:                  fmt.Sprintf("%s-%d", op.Kind, start.UnixNano()),
			Name:                op.Label,
			NameKey:             op.NameKey,
			NameParams:          op.NameParams,
			Timestamp:           time.Now().Format(time.RFC3339),
			Status:              status,
			Message:             msg,
			BackupID:            op.BackupID,
			Kind:                "restore",
			RestoreKind:         op.Kind,
			RestoreSnapshot:     op.Snapshot,
			RestoreDest:         op.Dest,
			RestoreFiles:        files,
			RestoreBytes:        bytes,
			RestoreVerified:     verified,
			RestoreVerifyFailed: len(verifyFails),
			RestoreVerifyRan:    op.Verify && (success || len(verifyFails) > 0),
			DurationSec:         int(time.Since(start).Seconds()),
		}); herr != nil {
			writeDebugLog(fmt.Sprintf("%s: failed to record Reports history: %v", what, herr))
		}
		if a.ctx != nil {
			a.emitEvent("restore:complete", map[string]interface{}{
				"success":       success,
				"warnings":      success && len(warns) > 0,
				"stopped":       stopped,
				"message":       msg,
				"verify_ran":    op.Verify,
				"verified":      verified,
				"verify_failed": len(verifyFails),
				"renamed":       renamedCount,
				"renamed_list":  renamedFirst,
				"kind":          op.Kind,
				"run":           run.id,
			})
		}
		if a.cliDone != nil {
			a.cliDone <- setOpResult{success: success, message: msg}
			return
		}
		if success && len(warns) > 0 {
			a.ShowToastNotification(what+" completed with warnings", msg, false)
		} else if success {
			a.ShowToastNotification(what+" complete", op.Label, false)
		} else if stopped {
			a.ShowToastNotification(what+" stopped", msg, false)
		} else {
			a.ShowToastNotification(what+" failed", msg, true)
		}
		a.RefreshIdleTooltip()
	}()
	return run.id
}
