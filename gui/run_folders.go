package main

// Folders chosen for one Undelete or Roll back run of a machine Backup Set
// (issue #188), instead of the set's "Folders for Undelete and Roll back".
// They are checked here (checkRunFolders), put in a copy of the set that is
// never saved (withRunFolders), and every step of the run (scan, preview,
// undelete, roll back) works on that copy, so only those folders and their
// subfolders are looked at and written to. Only an administrator may choose
// them (mayChooseRunFolders). A system folder or the root of a drive is never
// refused: it needs a warning, the password again and, for a roll back of a
// drive's root, the folder typed again (runFolderGuardOf), which the start
// calls check themselves (checkRunFolderGuards), whatever the window did.
// The folders are checked again just before they are walked, moved and
// written (recheckRunFolders), so one swapped for a link in between stops
// the run.

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/salvanza/salvanza_client/gui/api"
	"github.com/salvanza/salvanza_client/gui/webui"
	"pbscommon"
)

// RunFolders is the folder choice of one run, as step 1 of the wizards sends
// it. Folders empty: the set's own folders.
type RunFolders struct {
	Folders []string `json:"folders"`
	// Confirm are folders typed again, each exactly as it is: a drive's root
	// for a roll back (on the command line every guarded folder).
	Confirm []string `json:"confirm,omitempty"`
	// Password: in the app, the password of the account signed in to this
	// computer typed again, checked as the web interface's sign-in checks it
	// (appPasswordCheck): the account must be an administrator. The web page
	// asks for its own password again (webui.Caller.ConfirmFor), and what a
	// call sends here is not used there.
	Password string `json:"password,omitempty"`
}

// What a folder chosen for a run is (classifyFolder).
const (
	folderOrdinary  = "ordinary"
	folderSystem    = "system"
	folderDriveRoot = "driveRoot"
)

// RunFolderInfo is one checked folder: its path as the system has it and
// what it is.
type RunFolderInfo struct {
	Path  string `json:"path"`
	Class string `json:"class"`
}

// RunFoldersCheck is the answer of CheckRunFolders.
type RunFoldersCheck struct {
	Folders []RunFolderInfo `json:"folders"`
	// Password says how a run that needs the password again asks for it:
	// "page" (the web page's own password box) or "app" (the signed-in
	// account's password typed in the warning).
	Password string `json:"password"`
	// Unlock: the app works through the service, which lets it look at or
	// work on these folders only with a ticket given for the password, asked
	// in step 1 (UnlockRunFolders); Unlocked: the app holds one for exactly
	// these folders now.
	Unlock   bool `json:"unlock,omitempty"`
	Unlocked bool `json:"unlocked,omitempty"`
	// Account is the account signed in to this computer, whose password the
	// warning asks for.
	Account string `json:"account,omitempty"`
}

var errRunFoldersNeedAdmin = errors.New("Choosing folders other than the Backup Set's needs an administrator.") //nolint:staticcheck // ST1005: a sentence shown to the user as it is

var errRunFoldersMachineOnly = errors.New("Only these folders is for machine Backup Sets: a folder Backup Set works on its own folders.") //nolint:staticcheck // ST1005: a sentence shown to the user as it is

var errRunFoldersNone = errors.New("Give at least one folder, one per line.") //nolint:staticcheck // ST1005: a sentence shown to the user as it is

var errRunFoldersPasswordNeeded = errors.New("Type your password again: this run works on a system folder or the root of a drive, or on folders chosen for it through the background service.") //nolint:staticcheck // ST1005: a sentence shown to the user as it is

var errRunFoldersPasswordRefused = errors.New("The password is incorrect, or the account is not an administrator of this computer.") //nolint:staticcheck // ST1005: a sentence shown to the user as it is

// passwordRefusal is a refused password check as the check itself words
// it (the pauses after incorrect passwords included), still
// errRunFoldersPasswordRefused for errors.Is.
type passwordRefusal struct{ msg string }

func (e *passwordRefusal) Error() string { return e.msg }

func (e *passwordRefusal) Is(target error) bool { return target == errRunFoldersPasswordRefused }

// appPasswordCheck checks the password of the account signed in to this
// computer, typed again in the app, as the web interface's sign-in checks
// a password (webui.SystemAuth, with its administrator groups, and its
// limits: checkAdminPassword): the account must be an administrator by the
// same rule. An app that works on the service's settings asks the service,
// which can always check it, and keeps the ticket it then gives for the
// folders of set jobID (askRunFolderTicket); the service and an app on its
// own check it here. A variable so tests can stand in for it.
var appPasswordCheck = func(a *App, account, password, jobID string, folders []string) error {
	if a != nil && a.delegated() {
		return a.askRunFolderTicket(account, password, jobID, folders)
	}
	return checkAdminPassword(a, account, password)
}

// adminRecheck holds the limits of the passwords typed again in this
// process (webui.NewRecheck): pam_faillock's count, and pauses after
// incorrect ones, as the web interface's own.
var adminRecheck = sync.OnceValue(func() *webui.Server {
	return webui.NewRecheck(webui.Options{
		Faillock:     webui.SystemFaillock(writeDebugLog),
		RefusalFloor: webui.RefusalFloor,
		Debug:        writeDebugLog,
	})
})

// checkAdminPassword is the web interface's own check of an account's
// password, with the administrator groups of its settings and the limits
// of a password typed again on its page (adminRecheck).
func checkAdminPassword(a *App, account, password string) error {
	var stored api.WebSettings
	if a != nil && a.config != nil && a.config.WebInterface != nil {
		stored = *a.config.WebInterface
	}
	eff, _, _ := effectiveWebSettings(&stored, os.Getenv)
	auth := webui.SystemAuth(webui.SystemOptions{
		Policy: webui.AdminPolicy{Groups: eff.AdminGroups, Sudo: eff.SudoAdmins},
		Debug:  writeDebugLog,
	})
	return adminRecheck().RecheckPassword(auth, account, password, "Undelete or Roll back on folders chosen for the run")
}

// adminPasswordRefusal is what the user is told of a refused password check:
// the check could not be made here (and what to do instead), or what the
// check said (the password incorrect or the account no administrator, which
// of them is not said, and any pause).
func adminPasswordRefusal(err error) error {
	var pr *passwordRefusal
	if errors.As(err, &pr) {
		return pr // the service's answer, as it said it
	}
	var ce *webui.ConfirmError
	if errors.As(err, &ce) {
		if ce.Unavailable {
			return fmt.Errorf("the password cannot be checked on this computer (%s): use the command line with -folder and -confirm-folder instead", ce.Message)
		}
		return &passwordRefusal{msg: ce.Message}
	}
	var un *webui.UnavailableError
	if errors.As(err, &un) {
		return fmt.Errorf("the password cannot be checked on this computer (%s): use the command line with -folder and -confirm-folder instead", un.Reason)
	}
	return errRunFoldersPasswordRefused
}

// signedInAccount is the account this process runs as, as the system's
// sign-in takes it (DOMAIN\name on Windows).
func signedInAccount() string {
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return ""
}

// appRunFoldersAdmin reports whether this process itself has an
// administrator's rights: the service, or the app or the command line run
// as administrator (Windows) or root (Linux). An app that only works
// through the service is not one by that alone: its token may have been
// fetched by someone else's elevation. A variable so tests can say either.
var appRunFoldersAdmin = func(a *App) bool {
	return a.isServiceProcess || jobsAdmin()
}

// mayChooseRunFolders checks that who may choose folders other than the
// set's: from the web page an administrator's sign-in; on the command line
// an administrator's rights; in the app those rights, or an app connected
// to the service (it holds the service's token). An app that works through
// the service then looks at and works on them only with a ticket the
// service gives for an administrator's password (requireRunFolderTicket).
// An app not connected is neither.
func (a *App) mayChooseRunFolders(who actor) error {
	switch {
	case who.Web:
		if !who.Admin {
			return errRunFoldersNeedAdmin
		}
	case appRunFoldersAdmin(a):
	case !who.CLI && a.delegated() && a.svcConnected.Load():
	default:
		return errRunFoldersNeedAdmin
	}
	return nil
}

// mapImageFolder is imageFolderBase; tests replace it, as they have no disks
// to map folders to.
var mapImageFolder = imageFolderBase

// runFolderPlacesFor is runFolderPlaces; tests replace it, as the system's
// folders and the profiles differ from one computer to the next.
var runFolderPlacesFor = runFolderPlaces

// findSetJob is the Backup Set jobID as saved, without loadSetJob's checks
// of its folders.
func (a *App) findSetJob(jobID string) (ScheduledJob, error) {
	if loadSetJobHook != nil {
		loadSetJobHook(jobID)
	}
	jobs, err := a.GetScheduledJobs()
	if err != nil {
		return ScheduledJob{}, fmt.Errorf("failed to load Backup Sets: %w", err)
	}
	for _, j := range jobs {
		if j.ID == jobID {
			return j, nil
		}
	}
	return ScheduledJob{}, fmt.Errorf("Backup Set %s not found", jobID) //nolint:staticcheck // ST1005: starts with the feature name
}

// setJobForRun is the Backup Set jobID for one run of who: with no folders
// the set as saved (loadSetJob); with folders, once who may choose them, a
// copy of the set with them in place of its own (withRunFolders), and the
// folders as checked. The copy is never saved. In an app that works through
// the service it needs the ticket for those folders (requireRunFolderTicket).
func (a *App) setJobForRun(who actor, jobID string, folders []string) (ScheduledJob, []RunFolderInfo, error) {
	return a.setJobForRunAs(who, jobID, folders, true)
}

// setJobForRunAs is setJobForRun, asking for the ticket only when
// needTicket (the check of step 1 needs none, and a start asks for it once
// its own password, if it needs one, has been checked).
func (a *App) setJobForRunAs(who actor, jobID string, folders []string, needTicket bool) (ScheduledJob, []RunFolderInfo, error) {
	if !hasRunFolders(folders) {
		job, err := a.loadSetJob(jobID)
		return job, nil, err
	}
	if err := a.mayChooseRunFolders(who); err != nil {
		return ScheduledJob{}, nil, err
	}
	job, err := a.findSetJob(jobID)
	if err != nil {
		return ScheduledJob{}, nil, err
	}
	infos, err := checkRunFolders(job, folders, runFolderPlacesFor(who))
	if err != nil {
		return ScheduledJob{}, nil, err
	}
	run := withRunFolders(job, infos)
	if needTicket {
		if err := a.requireRunFolderTicket(who, run); err != nil {
			return ScheduledJob{}, nil, err
		}
	}
	return run, infos, nil
}

// hasRunFolders reports whether folders names any folder (blank lines aside).
func hasRunFolders(folders []string) bool {
	for _, f := range folders {
		if strings.TrimSpace(f) != "" {
			return true
		}
	}
	return false
}

// withRunFolders is a copy of job that works on the checked folders only.
func withRunFolders(job ScheduledJob, infos []RunFolderInfo) ScheduledJob {
	run := job
	run.ImageFolders = make([]string, len(infos))
	for i, f := range infos {
		run.ImageFolders[i] = f.Path
	}
	run.runFolders = true
	return run
}

// runFolderPaths are the checked folders of a run, as paths.
func runFolderPaths(folders []RunFolderInfo) []string {
	out := make([]string, len(folders))
	for i, f := range folders {
		out[i] = f.Path
	}
	return out
}

// runKey names a set and the folders of its run, for what is kept between
// a preview and its roll back (previewNotOpened).
func runKey(job ScheduledJob) string {
	if !job.runFolders {
		return job.ID
	}
	return job.ID + "|" + strings.Join(job.ImageFolders, "|")
}

// checkRunFolders checks the folders typed or picked for a run of the
// machine set job, one per entry (blank ones aside), and says what each is.
// Each must be a full path; it is cleaned and taken as the system names it
// (checkRunFolder); it may be gone from the disk (a folder deleted
// altogether), but must be on a disk the set backs up (imageFolderBase),
// and neither it nor a folder above it may be a symbolic link or junction
// (the image is read by the path, the disk through the link); it must not
// be in a roll back's safety folder; none may be given twice or be inside
// another one given. The set's exclusions apply to the run as to its own
// folders.
func checkRunFolders(job ScheduledJob, folders []string, places systemPlaces) ([]RunFolderInfo, error) {
	if job.BackupType != "machine" {
		return nil, errRunFoldersMachineOnly
	}
	// Machine sets read their folders from images of Windows and Linux
	// disks only: elsewhere imageFolderBase refuses every folder.
	var out []RunFolderInfo
	for _, raw := range folders {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		d := folderLine(raw)
		clean, err := checkRunFolder(job, d)
		if err != nil {
			return nil, err
		}
		for _, f := range out {
			switch {
			case samePath(f.Path, clean):
				return nil, fmt.Errorf("%s is given twice", quotePath(clean))
			case pathWithin(clean, f.Path):
				return nil, fmt.Errorf("%s is inside %s, which is given too: give only one of them", quotePath(clean), quotePath(f.Path))
			case pathWithin(f.Path, clean):
				return nil, fmt.Errorf("%s is inside %s, which is given too: give only one of them", quotePath(f.Path), quotePath(clean))
			}
		}
		out = append(out, RunFolderInfo{Path: clean, Class: classifyFolder(clean, places)})
	}
	if len(out) == 0 {
		return nil, errRunFoldersNone
	}
	return out, nil
}

// folderLine is a folder as typed on a line of its own: the line's end
// (a carriage return, a new line) and spaces or tabs before the path left
// out, as a full path never starts with them. Spaces at its end stay: on
// Linux they are part of the name (on Windows such a name is refused,
// windowsFolderProblem).
func folderLine(s string) string {
	return strings.TrimLeft(strings.TrimRight(s, "\r\n"), " \t")
}

// windowsFolderProblem says what keeps p, a cleaned Windows path, from being
// a plain folder on a drive with a letter ("" when nothing does): a path
// that does not start with a drive letter (a network share, a device path),
// a colon after the drive letter (a stream of a file or folder, such as
// C:\Windows::$INDEX_ALLOCATION, which Windows opens as the folder itself),
// or a name ending in a dot or a space (which Windows reads without it).
func windowsFolderProblem(p string) string {
	if len(p) < 3 || p[1] != ':' || (p[2] != '\\' && p[2] != '/') || !isDriveLetter(p[0]) {
		return `is not a folder on a drive with a letter, such as C:\Users\Name\Documents`
	}
	if strings.ContainsRune(p[2:], ':') {
		return "has a colon after the drive letter, which names a stream of a file or folder: give the folder's own path"
	}
	for _, part := range strings.FieldsFunc(p[2:], func(r rune) bool { return r == '\\' || r == '/' }) {
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return "has a name ending in a dot or a space, which Windows reads as another name: give the folder's own path"
		}
	}
	return ""
}

// isDriveLetter reports whether b is an ASCII letter.
func isDriveLetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// checkRunFolder checks one folder of checkRunFolders and returns it as the
// system names it: cleaned, and on Windows with every short (8.3) name in
// its long form. A folder typed with a short name, or in another form than
// the one Windows has for it, is refused rather than taken in that form, so
// what it is (classifyFolder) is decided on the folder's own path.
func checkRunFolder(job ScheduledJob, d string) (string, error) {
	for _, r := range d {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("the folder %s holds a control character", quotePath(d))
		}
	}
	if !filepath.IsAbs(d) {
		return "", fmt.Errorf("%s is not a full path, such as %s", quotePath(d), runFolderExample())
	}
	clean := filepath.Clean(d)
	if runtime.GOOS == "windows" {
		if why := windowsFolderProblem(clean); why != "" {
			return "", fmt.Errorf("%s %s", quotePath(clean), why)
		}
	}
	for _, part := range strings.FieldsFunc(clean, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == pbscommon.RollbackSafetyFolder || (foldsCase && strings.EqualFold(part, pbscommon.RollbackSafetyFolder)) {
			return "", fmt.Errorf("%s is in a roll back's safety folder (%s), where Undelete and Roll back never work", quotePath(clean), pbscommon.RollbackSafetyFolder)
		}
	}
	if fi, err := os.Stat(pbscommon.OSPath(clean)); err == nil && !fi.IsDir() {
		return "", fmt.Errorf("%s is a file, not a folder", quotePath(clean))
	}
	if err := runFolderLinkProblem(clean); err != nil {
		return "", err
	}
	long, err := runFolderLongPath(clean)
	if err != nil {
		return "", fmt.Errorf("%s cannot be read: %v", quotePath(clean), err)
	}
	if !sameTyped(clean, long) {
		return "", fmt.Errorf("%s is the folder %s: give its full long path", quotePath(clean), quotePath(long))
	}
	if _, err := mapImageFolder(job, long); err != nil {
		return "", fmt.Errorf("%s cannot be used: %v", quotePath(long), err)
	}
	return long, nil
}

// runFolderLinkProblem refuses the folder clean when it, or a folder above
// it, is a symbolic link or junction (a volume mounted in a folder said as
// what it is), or cannot be looked at: only a folder that is not there
// counts as missing, any other answer of the system refuses it.
func runFolderLinkProblem(clean string) error {
	p, mounted, err := linkInChain(clean)
	switch {
	case err != nil:
		return fmt.Errorf("%s cannot be checked: %v. Choose a folder this computer can look at", quotePath(p), err)
	case p == "":
		return nil
	case mounted && p == clean:
		return fmt.Errorf("%s is a volume mounted in a folder: choose a folder on a drive with a letter", quotePath(clean))
	case mounted:
		return fmt.Errorf("%s is on %s, a volume mounted in a folder: choose a folder on a drive with a letter", quotePath(clean), quotePath(p))
	case p == clean:
		return fmt.Errorf("%s is a symbolic link or junction: choose the folder it leads to", quotePath(clean))
	}
	return fmt.Errorf("%s is reached through %s, a symbolic link or junction: choose the folder it leads to", quotePath(clean), quotePath(p))
}

// linkInChain is the first folder from clean up to the root of its drive,
// clean included, that is a symbolic link or junction (pbscommon.IsLinkEntry:
// on Windows a reparse point that names another place, never a cloud file
// placeholder or a deduplicated file), with mounted set when a volume is
// mounted in it; "" when there is none. Nothing is followed: each folder is
// looked at with Lstat. A folder that is not there is passed over; any other
// answer of the system stops the look there, with that folder and the error
// (the caller refuses the folder then). A link strictly above clean that the
// system placed, where no user can change it (osPlacedLink: Fedora
// Silverblue's /home, FreeBSD's /home, macOS's /tmp), is passed over too,
// once where it leads has been looked at the same way (it may lead into a
// user's folder, where a link of the user's is on the way): clean itself,
// or a folder below it, never is.
func linkInChain(clean string) (link string, mounted bool, err error) {
	return linkChain(clean, true, 0)
}

// placedLinksFollowed is how many links the system placed linkChain follows
// one after the other before it takes the next as a loop and refuses it.
const placedLinksFollowed = 8

// linkChain is linkInChain from clean up; self: clean itself is refused as a
// link even when the system placed it (the folder asked about, never one a
// placed link leads to). depth counts the placed links followed to get here.
func linkChain(clean string, self bool, depth int) (link string, mounted bool, err error) {
	for p := clean; ; p = filepath.Dir(p) {
		fi, lerr := os.Lstat(pbscommon.OSPath(p))
		if lerr != nil && !os.IsNotExist(lerr) {
			return p, false, lerr
		}
		if lerr == nil && pbscommon.IsLinkEntry(p, fi) {
			mounted := runFolderMountedVolume(p)
			if mounted || (self && p == clean) || depth >= placedLinksFollowed || !osPlacedLink(p, fi) {
				return p, mounted, nil
			}
			// Every program follows it: where it leads, and each folder
			// above that, must hold no link of a user's either.
			target, rerr := os.Readlink(pbscommon.OSPath(p))
			if rerr != nil {
				return p, false, rerr
			}
			target = filepath.FromSlash(target)
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(p), target)
			}
			if l, m, e := linkChain(filepath.Clean(target), false, depth+1); l != "" || e != nil {
				return l, m, e
			}
		}
		if filepath.Dir(p) == p {
			return "", false, nil
		}
	}
}

// linkOnTheWay says which folder between the folder root (a folder of a run,
// or of a machine Backup Set) and the file or folder p, root included, is a
// symbolic link or junction, or cannot be looked at ("" when none, or when p
// is not in root). p itself is not looked at: a link there is removed,
// moved or made as a link, never followed. Undelete, Roll back, Undo and
// Delete kept versions write, move and remove nothing through one.
func linkOnTheWay(root, p string) string {
	why, _ := linkOnTheWayOf(root, p)
	return why
}

// linkOnTheWayOf is linkOnTheWay, with link set when the reason is a
// symbolic link or junction, not a folder that cannot be looked at.
func linkOnTheWayOf(root, p string) (why string, link bool) {
	_, why, link = linkOnTheWayAt(root, p)
	return why, link
}

// linkOnTheWayAt is linkOnTheWayOf, with at the folder it answers for (the
// link, or the folder that cannot be looked at).
func linkOnTheWayAt(root, p string) (at, why string, link bool) {
	if !pathWithin(p, root) || samePath(p, root) {
		return "", "", false
	}
	for d := filepath.Dir(p); ; d = filepath.Dir(d) {
		fi, err := os.Lstat(pbscommon.OSPath(d))
		switch {
		case err != nil && !os.IsNotExist(err):
			return d, fmt.Sprintf("%s cannot be checked (%v), so nothing is changed through it", d, err), false
		case err == nil && pbscommon.IsLinkEntry(d, fi):
			return d, fmt.Sprintf("%s is a symbolic link or junction, and nothing is written, moved or removed through one in the folders of a Backup Set or of a run", d), true
		}
		if samePath(d, root) || filepath.Dir(d) == d {
			return "", "", false
		}
	}
}

// recheckRunFolders checks the folders of the run copy job again
// (checkRunFolder) just before they are walked, moved or written: a folder
// swapped since for a link or junction, or one that now leads to another
// place, stops the run. Nothing for a run on the set's own folders.
func recheckRunFolders(job ScheduledJob) error {
	if !job.runFolders {
		return nil
	}
	for _, d := range job.ImageFolders {
		got, err := checkRunFolder(job, d)
		if err != nil {
			return fmt.Errorf("a folder of this run has changed since it was checked: %w", err)
		}
		if got != d {
			return fmt.Errorf("a folder of this run has changed since it was checked: %s is now %s", quotePath(d), quotePath(got))
		}
	}
	return nil
}

// runFolderExample is a full path for a message.
func runFolderExample() string {
	if runtime.GOOS == "windows" {
		return `C:\Users\Name\Documents`
	}
	return "/home/name/Documents"
}

// systemPlaces are the places classifyFolder knows for one caller.
type systemPlaces struct {
	// system are the system's own folders (C:\Windows, Program Files...;
	// /etc, /usr...).
	system []string
	// libTop: every top folder whose name starts with "lib" is the
	// system's too (/lib, /lib32, /lib64, /libx32).
	libTop bool
	// homes hold the users' own folders (C:\Users, /home): only the caller's
	// own (own) is not a system folder there.
	homes []string
	// single are other users' homes on their own (/root).
	single []string
	// own is the caller's own profile or home ("" when not known).
	own string
	// volumeRoot, when set, is the top folder of the file system holding a
	// folder (Linux: a mount point). nil: only a drive's own root is one
	// (Windows, where a volume mounted in a folder is not taken at all).
	volumeRoot func(string) string
}

// classifyFolder says what the folder dir is: the root of a drive (or of a
// mounted file system), a system folder (a folder of the system or of its
// programs, or another user's profile), or an ordinary folder.
func classifyFolder(dir string, p systemPlaces) string {
	d := filepath.Clean(dir)
	if filepath.Dir(d) == d || (p.volumeRoot != nil && samePath(d, p.volumeRoot(d))) {
		return folderDriveRoot
	}
	for _, s := range p.system {
		if s != "" && pathWithin(d, s) {
			return folderSystem
		}
	}
	if p.libTop {
		top := strings.SplitN(strings.TrimPrefix(filepath.ToSlash(d), "/"), "/", 2)[0]
		if strings.HasPrefix(top, "lib") {
			return folderSystem
		}
	}
	for _, h := range p.homes {
		if h == "" || !pathWithin(d, h) {
			continue
		}
		if p.own != "" && !samePath(p.own, h) && pathWithin(d, p.own) {
			return folderOrdinary
		}
		return folderSystem
	}
	for _, h := range p.single {
		if h != "" && pathWithin(d, h) && (p.own == "" || !samePath(p.own, h)) {
			return folderSystem
		}
	}
	return folderOrdinary
}

// ownHomeOf is who's own profile or home folder, as the system has it for
// the account: for the web page's account by its SID (Windows) or name, for
// the app and the command line the account they run as (ownAccountHome),
// never a folder an environment variable names. "" when not known: then
// every profile is someone else's.
func ownHomeOf(who actor) string {
	if who.Web {
		return accountHome(who.Account, who.SID)
	}
	return ownAccountHome()
}

// ---- guards -----------------------------------------------------------------

// runFolderGuard is what a run needs for one of its folders before it starts.
type runFolderGuard struct {
	warn     bool // a warning saying what the run will do there
	typed    bool // the folder typed again, exactly
	password bool // the password again
}

// runFolderGuardOf is the guard of a folder of class for a run of kind
// ("undelete" or "rollback"), when the run asks again in mode (runFolderMode):
// an undelete in an ordinary or system folder runs as ever, in a drive's root
// it needs the password; a roll back of an ordinary folder runs as ever
// (with its own confirmation), of a system folder it needs the password, of
// a drive's root the folder typed again and the password. On the command
// line ("cli") each folder that needs more needs the folder typed again
// (-confirm-folder) instead.
func runFolderGuardOf(kind, class, mode string) runFolderGuard {
	var g runFolderGuard
	switch {
	case kind == "rollback" && class == folderDriveRoot:
		g = runFolderGuard{warn: true, typed: true, password: true}
	case kind == "rollback" && class == folderSystem:
		g = runFolderGuard{warn: true, password: true}
	case kind == "undelete" && class == folderDriveRoot:
		g = runFolderGuard{warn: true, password: true}
	}
	if mode == "cli" && g.warn {
		g = runFolderGuard{warn: true, typed: true}
	}
	return g
}

// runFolderMode is how a run of who asks again: "page" from the web page,
// "cli" on the command line, "app" in the app (the signed-in account's
// password, appPasswordCheck).
func runFolderMode(who actor) string {
	switch {
	case who.Web:
		return "page"
	case who.CLI:
		return "cli"
	}
	return "app"
}

// typedAgain reports whether one of typed is path exactly, as a line typed
// (folderLine): only capitals may differ (Windows), and one separator may
// follow. Nothing is cleaned, so C:\. or /etc/./ is not the folder typed
// again, nor is /data with a space after it /data.
func typedAgain(path string, typed []string) bool {
	for _, t := range typed {
		if sameTyped(path, folderLine(t)) {
			return true
		}
	}
	return false
}

// sameTyped reports whether t is path as typedAgain takes it.
func sameTyped(path, t string) bool {
	if t == "" {
		return false
	}
	isSep := func(b byte) bool { return b == '/' || (runtime.GOOS == "windows" && b == '\\') }
	// One separator after the folder; a root has its own already.
	if len(t) == len(path)+1 && isSep(t[len(t)-1]) && (path == "" || !isSep(path[len(path)-1])) {
		t = t[:len(t)-1]
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(t, path)
	}
	return t == path
}

// classWords names what a guarded folder is, for a message.
func classWords(class string) string {
	switch class {
	case folderDriveRoot:
		return "the root of a drive"
	case folderSystem:
		return "a system folder"
	}
	return "a folder"
}

// checkRunFolderGuards refuses to start a run of kind for who on folders
// without what their guards need (runFolderGuardOf): each folder to be typed
// again among run.Confirm, and the password again: from the web page asked
// by the call itself (who.Reconfirmed), in the app a's signed-in account's
// password in run, checked as the web interface's sign-in checks it (by
// the service, for an app that works through it, which then gives a fresh
// ticket for the folders of set jobID).
func checkRunFolderGuards(a *App, who actor, kind, jobID string, folders []RunFolderInfo, run RunFolders) error {
	mode := runFolderMode(who)
	needPassword := false
	for _, f := range folders {
		g := runFolderGuardOf(kind, f.Class, mode)
		if g.typed && !typedAgain(f.Path, run.Confirm) {
			verb := "roll it back"
			if kind == "undelete" {
				verb = "undelete files there"
			}
			if mode == "cli" {
				return fmt.Errorf("%s is %s: to %s, give -confirm-folder %s as well, exactly as it is", quotePath(f.Path), classWords(f.Class), verb, quotePath(f.Path))
			}
			return fmt.Errorf("%s is %s: to %s, type the folder again, exactly as it is", quotePath(f.Path), classWords(f.Class), verb)
		}
		needPassword = needPassword || g.password
	}
	if !needPassword {
		return nil
	}
	switch mode {
	case "page":
		if !who.Reconfirmed {
			return errRunFoldersPasswordNeeded
		}
	case "app":
		if run.Password == "" {
			return errRunFoldersPasswordNeeded
		}
		account := signedInAccount()
		if err := appPasswordCheck(a, account, run.Password, jobID, runFolderPaths(folders)); err != nil {
			writeDebugLog(fmt.Sprintf("Run folders: the password of %s typed again was refused: %v", account, err))
			return adminPasswordRefusal(err)
		}
	}
	return nil
}

// ---- the window's calls -------------------------------------------------------

// CheckRunFolders checks the folders typed for a run of the set jobID and
// says what each is, and how a run that needs the password again asks for
// it, so the window can show its warnings before the run starts. The start
// calls check everything again.
func (a *App) CheckRunFolders(jobID string, folders []string) (*RunFoldersCheck, error) {
	return a.checkRunFoldersFor(appActor, jobID, folders)
}

// checkRunFoldersFor is CheckRunFolders for who.
func (a *App) checkRunFoldersFor(who actor, jobID string, folders []string) (*RunFoldersCheck, error) {
	if !hasRunFolders(folders) {
		return nil, errRunFoldersNone
	}
	job, infos, err := a.setJobForRunAs(who, jobID, folders, false)
	if err != nil {
		return nil, err
	}
	out := &RunFoldersCheck{Folders: infos, Password: runFolderMode(who)}
	if out.Password == "app" {
		out.Account = signedInAccount()
		if a.runTicketNeeded(who, job) {
			out.Unlock = true
			t, ok := a.runTicketFor(job.ID)
			out.Unlocked = ok && sameFolderList(t.folders, job.ImageFolders)
		}
	}
	return out, nil
}

// ScanUndeleteIn is ScanUndelete in the folders of run only (none: the
// set's own).
func (a *App) ScanUndeleteIn(jobID string, days int, folders []string) (*UndeleteScan, error) {
	return a.scanUndeleteRunFor(appActor, jobID, days, folders)
}

// ListSetSnapshotsIn is ListSetSnapshots for a run in the folders of run
// only (none: the set's own).
func (a *App) ListSetSnapshotsIn(jobID string, folders []string) ([]SetSnapshot, error) {
	return a.listSetSnapshotsRunFor(appActor, jobID, folders)
}

// PreviewRollbackIn is PreviewRollback of the folders of run only (none:
// the set's own).
func (a *App) PreviewRollbackIn(jobID string, snapshotUnix int64, folders []string) (*RollbackPreview, error) {
	return a.previewRollbackRunFor(appActor, jobID, snapshotUnix, folders)
}

// StartUndeleteIn is StartUndelete in the folders of run only, with what
// their guards need.
func (a *App) StartUndeleteIn(jobID string, items []UndeleteItem, dest string, verify bool, run RunFolders) (string, error) {
	return a.undeleteRunFor(appActor, jobID, items, dest, verify, run)
}

// StartRollbackIn is StartRollback of the folders of run only, with what
// their guards need.
func (a *App) StartRollbackIn(jobID string, snapshotUnix int64, policy string, backupFirst bool, confirmRemove int, verify bool, run RunFolders) (string, error) {
	return a.rollbackRunFor(appActor, jobID, snapshotUnix, policy, backupFirst, confirmRemove, verify, run)
}
