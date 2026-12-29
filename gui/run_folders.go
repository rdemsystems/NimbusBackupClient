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

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/salvanza/salvanza_client/gui/api"
	"github.com/salvanza/salvanza_client/gui/webui"
	"pbscommon"
)

// RunFolders is the folder choice of one run, as step 1 of the wizards sends
// it. Folders empty: the set's own folders.
type RunFolders struct {
	Folders []string `json:"folders"`
	// Confirm are folders typed again, each exactly as it is: a drive's root
	// for a roll back (and, where no password can be checked, any folder
	// that would need it; on the command line every system folder and root).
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

// RunFolderInfo is one checked folder: its cleaned path and what it is.
type RunFolderInfo struct {
	Path  string `json:"path"`
	Class string `json:"class"`
}

// RunFoldersCheck is the answer of CheckRunFolders.
type RunFoldersCheck struct {
	Folders []RunFolderInfo `json:"folders"`
	// Password says how a run that needs the password again asks for it:
	// "page" (the web page's own password box), "app" (the signed-in
	// account's password typed in the warning) or "typed" (no password can
	// be checked here: the folder is typed again instead).
	Password string `json:"password"`
	// Account is the account signed in to this computer, whose password the
	// warning asks for.
	Account string `json:"account,omitempty"`
}

var errRunFoldersNeedAdmin = errors.New("Choosing folders other than the Backup Set's needs an administrator.") //nolint:staticcheck // ST1005: a sentence shown to the user as it is

var errRunFoldersMachineOnly = errors.New("Only these folders is for machine Backup Sets: a folder Backup Set works on its own folders.") //nolint:staticcheck // ST1005: a sentence shown to the user as it is

var errRunFoldersNone = errors.New("Give at least one folder, one per line.") //nolint:staticcheck // ST1005: a sentence shown to the user as it is

var errRunFoldersPasswordNeeded = errors.New("Type your password again: this run works on a system folder or the root of a drive.") //nolint:staticcheck // ST1005: a sentence shown to the user as it is

var errRunFoldersPasswordRefused = errors.New("The password is incorrect, or the account is not an administrator of this computer.") //nolint:staticcheck // ST1005: a sentence shown to the user as it is

// appPasswordCheck checks the password of the account signed in to this
// computer, typed again in the app, as the web interface's sign-in checks
// a password (webui.SystemAuth, with its administrator groups): the
// account must be an administrator by the same rule. An app that works on
// the service's settings asks the service, which can always check it; the
// service and an app on its own check it here. A variable so tests can
// stand in for it (nil: no check, the folder is typed again instead).
var appPasswordCheck = func(a *App, account, password string) error {
	if a != nil && a.delegated() {
		return a.apiClient.Call("CheckAdminPassword", nil, account, password)
	}
	return checkAdminPassword(a, account, password)
}

// checkAdminPassword is the web interface's own check of an account's
// password, with the administrator groups of its settings.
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
	_, err := auth.Check(account, password)
	return err
}

// adminPasswordRefusal is what the user is told of a refused password check:
// the check could not be made here (and what to do instead), or the password
// is incorrect or the account no administrator (which of them is not said).
func adminPasswordRefusal(err error) error {
	var un *webui.UnavailableError
	if errors.As(err, &un) {
		return fmt.Errorf("the password cannot be checked on this computer (%s): use the command line with -folder and -confirm-folder instead", un.Reason)
	}
	if strings.Contains(err.Error(), "the password cannot be checked") {
		return err // the service's answer, as it said it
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

// appRunFoldersAdmin reports whether the app (or the command line) may choose
// the folders of a run: the service itself, an app that reaches the
// service's Backup Sets (it holds the service's token, fetched as an
// administrator), or a process with an administrator's rights. A variable so
// tests can say either.
var appRunFoldersAdmin = func(a *App) bool {
	return a.isServiceProcess || a.delegated() || jobsAdmin()
}

// mayChooseRunFolders checks that who may choose folders other than the
// set's: from the web page an administrator's sign-in, elsewhere
// appRunFoldersAdmin.
func (a *App) mayChooseRunFolders(who actor) error {
	if who.Web {
		if !who.Admin {
			return errRunFoldersNeedAdmin
		}
		return nil
	}
	if !appRunFoldersAdmin(a) {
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
// folders as checked. The copy is never saved.
func (a *App) setJobForRun(who actor, jobID string, folders []string) (ScheduledJob, []RunFolderInfo, error) {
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
	return withRunFolders(job, infos), infos, nil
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
// Each must be a full path; it is cleaned; it may be gone from the disk (a
// folder deleted altogether), but must be on a disk the set backs up
// (imageFolderBase), and neither it nor a folder above it may be a symbolic
// link or junction (the image is read by the path, the disk through the
// link); it must not be in a roll back's safety folder; none may be given
// twice. The set's exclusions apply to the run as to its own folders.
func checkRunFolders(job ScheduledJob, folders []string, places systemPlaces) ([]RunFolderInfo, error) {
	if job.BackupType != "machine" {
		return nil, errRunFoldersMachineOnly
	}
	var out []RunFolderInfo
	for _, raw := range folders {
		d := strings.TrimSpace(raw)
		if d == "" {
			continue
		}
		clean, err := checkRunFolder(job, d)
		if err != nil {
			return nil, err
		}
		for _, f := range out {
			if samePath(f.Path, clean) {
				return nil, fmt.Errorf("%s is given twice", quotePath(clean))
			}
		}
		out = append(out, RunFolderInfo{Path: clean, Class: classifyFolder(clean, places)})
	}
	if len(out) == 0 {
		return nil, errRunFoldersNone
	}
	return out, nil
}

// checkRunFolder checks one folder of checkRunFolders and returns it cleaned.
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
	for _, part := range strings.FieldsFunc(clean, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == pbscommon.RollbackSafetyFolder || (foldsCase && strings.EqualFold(part, pbscommon.RollbackSafetyFolder)) {
			return "", fmt.Errorf("%s is in a roll back's safety folder (%s), where Undelete and Roll back never work", quotePath(clean), pbscommon.RollbackSafetyFolder)
		}
	}
	if fi, err := os.Stat(pbscommon.OSPath(clean)); err == nil && !fi.IsDir() {
		return "", fmt.Errorf("%s is a file, not a folder", quotePath(clean))
	}
	for p := clean; ; p = filepath.Dir(p) {
		if fi, err := os.Lstat(pbscommon.OSPath(p)); err == nil && pbscommon.IsLinkEntry(p, fi) {
			if p == clean {
				return "", fmt.Errorf("%s is a symbolic link or junction: choose the folder it leads to", quotePath(clean))
			}
			return "", fmt.Errorf("%s is reached through %s, a symbolic link or junction: choose the folder it leads to", quotePath(clean), quotePath(p))
		}
		if filepath.Dir(p) == p {
			break
		}
	}
	if _, err := mapImageFolder(job, clean); err != nil {
		return "", fmt.Errorf("%s cannot be used: %v", quotePath(clean), err)
	}
	return clean, nil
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
	// volumeRoot is the top folder of the volume holding a folder.
	volumeRoot func(string) string
}

// classifyFolder says what the folder dir is: the root of a drive (or of a
// mounted volume), a system folder (a folder of the system or of its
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

// accountUserPart is the user name of an account written DOMAIN\name or
// name@domain.
func accountUserPart(account string) string {
	a := strings.TrimSpace(account)
	if i := strings.LastIndexAny(a, `\/`); i >= 0 {
		a = a[i+1:]
	}
	if i := strings.IndexByte(a, '@'); i >= 0 {
		a = a[:i]
	}
	return a
}

// ownHomeOf is who's own profile or home folder: for the web page's account
// the one the system has for it (accountHome), for the app and the command
// line the home of the account they run as.
func ownHomeOf(who actor) string {
	if who.Web {
		return accountHome(who.Account, who.SID)
	}
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	return ""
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
// line ("cli") a system folder or a root needs the folder typed again
// (-confirm-folder) instead; where no password can be checked ("typed") the
// folder is typed again in its place.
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
	switch mode {
	case "cli":
		if class != folderOrdinary {
			g = runFolderGuard{warn: true, typed: true}
		}
	case "typed":
		if g.password {
			g.password, g.typed = false, true
		}
	}
	return g
}

// runFolderMode is how a run of who asks again: "page" from the web page,
// "cli" on the command line, "app" in the app (the signed-in account's
// password, appPasswordCheck), "typed" only where there is no check.
func runFolderMode(who actor) string {
	switch {
	case who.Web:
		return "page"
	case who.CLI:
		return "cli"
	case appPasswordCheck != nil:
		return "app"
	}
	return "typed"
}

// typedAgain reports whether one of typed is path, cleaned, capitals aside
// on Windows.
func typedAgain(path string, typed []string) bool {
	for _, t := range typed {
		t = strings.TrimSpace(t)
		if t != "" && samePath(t, path) {
			return true
		}
	}
	return false
}

// classWords names what a guarded folder is, for a message.
func classWords(class string) string {
	if class == folderDriveRoot {
		return "the root of a drive"
	}
	return "a system folder"
}

// checkRunFolderGuards refuses to start a run of kind for who on folders
// without what their guards need (runFolderGuardOf): each folder to be typed
// again among run.Confirm, and the password again: from the web page asked
// by the call itself (who.Reconfirmed), in the app a's signed-in account's
// password in run, checked as the web interface's sign-in checks it.
func checkRunFolderGuards(a *App, who actor, kind string, folders []RunFolderInfo, run RunFolders) error {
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
		if err := appPasswordCheck(a, account, run.Password); err != nil {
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
	_, infos, err := a.setJobForRun(who, jobID, folders)
	if err != nil {
		return nil, err
	}
	out := &RunFoldersCheck{Folders: infos, Password: runFolderMode(who)}
	if out.Password == "cli" {
		out.Password = "typed"
	}
	if out.Password == "app" {
		out.Account = signedInAccount()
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
