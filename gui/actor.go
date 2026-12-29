package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// actor is who an operation that writes files (a restore, an undelete, a
// roll back and its undo, a new folder) is done for: the app's own user, or
// the account signed in to the service's web page. Every such operation
// takes one, so a later stage that lets ordinary computer users sign in to
// the web page can check each path against that account's own rights here
// without changing the calls again.
type actor struct {
	// Account is the account signed in to the web page ("" for the app).
	Account string
	// Web: the operation was asked for from the web page.
	Web bool
	// SID is the Windows SID of the account signed in to the web page, from
	// its sign-in's logon token ("" when not known: other systems, other
	// sign-ins).
	SID string
	// Admin: the account signed in to the web page is an administrator
	// (webui.Session.Admin). From the web page only an administrator changes
	// files on this computer (mayChange); others may look.
	Admin bool
	// System: the web page's account was signed in by this computer's own
	// accounts (webui.Caller.System), so its name is one of them: the folder
	// browser's places are that account's own folders (accountUserFolders).
	System bool
	// CLI: the operation was asked for on the command line (set_cli.go),
	// where a folder chosen for a run that needs more is typed again with
	// -confirm-folder (runFolderGuardOf).
	CLI bool
	// Reconfirmed: the web page's account typed its password again for this
	// very call (webui.Caller.ConfirmFor), as a run on a system folder or a
	// drive's root needs (checkRunFolderGuards).
	Reconfirmed bool
}

// cliActor is the command line's user, who runs it with an administrator's
// rights (it reads the service's own settings).
var cliActor = actor{CLI: true}

// appActor is the app's own user: the app runs with that user's own rights,
// so nothing more is checked.
var appActor = actor{}

// webActor is an administrator signed in to the web page.
func webActor(account string) actor { return actor{Account: account, Web: true, Admin: true} }

// webNeedsAdmin is the answer to a change of files on this computer asked for
// from the web page by an account that is not an administrator. The service
// writes with its own rights, not the account's, so for now only an
// administrator may (restores with the account's own rights come later).
// general is the answer to any other change from the page (settings, Backup
// Sets, servers, keys, stopping a run): the same refusal, in general words.
type webNeedsAdmin struct{ general bool }

func (e webNeedsAdmin) Error() string {
	if e.general {
		return "This needs an administrator sign-in."
	}
	return "Restoring from the web page needs an administrator sign-in."
}

// Is makes both wordings errWebNeedsAdmin for errors.Is.
func (webNeedsAdmin) Is(target error) bool {
	_, ok := target.(webNeedsAdmin)
	return ok
}

// errWebNeedsAdmin is webNeedsAdmin, for errors.Is (errWebAdminSignIn, in
// web_restore.go, is its general wording).
var errWebNeedsAdmin error = webNeedsAdmin{}

// mayChange checks that who may change files on this computer at all: from
// the web page only an administrator (a restore of any kind, an undelete, a
// roll back, its undo, deleting the versions it kept, New folder, a network
// share login). The app's own user may.
func (w actor) mayChange() error {
	if w.Web && !w.Admin {
		return errWebNeedsAdmin
	}
	return nil
}

// mayWrite checks that who may write at path. Only administrators sign in to
// the web page for now, and the service may write anywhere an administrator
// could, so a web request is only held to a full path of the plain form
// (checkWebPath): nothing is taken relative to the service's own folder,
// and no ".." climbs out of the folder that was chosen. On Windows the path
// is also followed through the links and junctions on its way
// (checkWebReach), so a link on this computer cannot lead the service to a
// server without a saved network share login. Nothing is written in the
// service's own folders (checkServiceFolder), however the path leads there.
func (w actor) mayWrite(path string) error {
	if err := w.mayChange(); err != nil {
		return err
	}
	if err := w.mayRead(path); err != nil {
		return err
	}
	if !w.Web {
		return nil
	}
	return checkServiceFolder(path)
}

// mayWriteSet checks that who may write where an undelete or a roll back of
// job writes: dest, or with dest "" the set's own folders. The set's folders
// come from the settings, not from the page; from the web page a folder of
// the set on a network share is still held to the share rule (checkWebPath:
// a saved login for its server), as the service would otherwise reach that
// server as the computer itself. Its other folders are taken as they are,
// but for one in the service's own folders (checkServiceFolder): a set of
// the service's own settings is undeleted or rolled back in the app.
func (w actor) mayWriteSet(job ScheduledJob, dest string) error {
	if dest != "" {
		return w.mayWrite(dest)
	}
	if err := w.mayChange(); err != nil {
		return err
	}
	if err := w.mayReadSet(job); err != nil {
		return err
	}
	if !w.Web {
		return nil
	}
	for _, d := range setWriteDirs(job, "") {
		if err := checkServiceFolder(d); err != nil {
			if driveNotReady(err) {
				// A drive with nothing in it (a card reader, a DVD drive):
				// nothing can be written there now, and the restore's place
				// guard asks again before each write if it comes back.
				continue
			}
			return fmt.Errorf("folder %s of Backup Set %q: %w", d, job.Name, err)
		}
	}
	return nil
}

// mayReadSet checks that who may look at the folders of job (an undelete
// scan, a roll back preview, the list of its roll backs): the share rule of
// writing to them, as walking a folder on a share without a saved login
// would reach that server as the computer itself.
func (w actor) mayReadSet(job ScheduledJob) error {
	if !w.Web {
		return nil
	}
	for _, d := range setWriteDirs(job, "") {
		if looksRemote(d) {
			if err := checkWebPath(d); err != nil {
				return fmt.Errorf("folder %s of Backup Set %q: %w", d, job.Name, err)
			}
		}
		if err := checkWebReach(d); err != nil {
			return fmt.Errorf("folder %s of Backup Set %q: %w", d, job.Name, err)
		}
	}
	return nil
}

// looksRemote reports a Windows path that is not on a drive letter: a
// network share, or a device or NT path that could lead to one (\\?\UNC\,
// \??\UNC\, \\.\UNC\). Elsewhere nothing is (shares are mounted folders).
func looksRemote(path string) bool {
	if runtime.GOOS != "windows" {
		return false
	}
	back := strings.ReplaceAll(path, "/", `\`)
	return strings.HasPrefix(back, `\\`) || strings.HasPrefix(back, `\?`)
}

// linkGuard is what a restore, an undelete or a roll back for who asks about
// each symbolic link or junction it meets below the folders checked above,
// before anything is looked at or written through it
// (RestoreOptions.LinkGuard): for the web page on Windows, one that leads to
// another computer, or to a network drive, is refused as a path typed there
// would be (checkWebReach). nil for the app, and on other systems.
func (w actor) linkGuard() func(dir string) string {
	if !w.Web {
		return nil
	}
	return webLinkGuard
}

// placeGuard is what a restore, an undelete or a roll back for who asks about
// the place of each file, folder and link before it is made, moved or
// removed (RestoreOptions.PlaceGuard): for the web page, nothing in the
// service's own folders (newServiceFolderGuard). nil for the app. A new one
// for each operation: it keeps what it has looked up.
func (w actor) placeGuard() func(fullPath string) string {
	if !w.Web {
		return nil
	}
	return newServiceFolderGuard()
}

// mayRead checks that who may look at path (a folder listed in the folder
// browser): from the web page a plain full path (checkWebPath) that leads
// to no server without a saved login (checkWebReach). mayWrite holds a
// write to that and more.
func (w actor) mayRead(path string) error {
	if !w.Web {
		return nil
	}
	if err := checkWebPath(path); err != nil {
		return err
	}
	return checkWebReach(path)
}

// errWebPath is a path from the web page that is not a plain full path.
var errWebPath = errors.New("give a full path, such as " + webPathExample())

func webPathExample() string {
	if runtime.GOOS == "windows" {
		return `D:\Restore`
	}
	return "/srv/restore"
}

// webShareLogin is the user name of the saved network share login
// (share_logins.go) for a server, and whether there is one. The service's web
// calls set it (webFileCalls); while it is nil no network share is accepted
// from the web page. Set with setWebShareLogin and read with
// webShareLoginNow, under webShareLoginMu: the web interface may be started
// again while a restore checks a path (tests set it directly).
var webShareLogin func(server string) (username string, ok bool)

var webShareLoginMu sync.RWMutex

func webShareLoginNow() func(server string) (string, bool) {
	webShareLoginMu.RLock()
	defer webShareLoginMu.RUnlock()
	return webShareLogin
}

// checkWebPath accepts a full path (on Windows one on a drive, or on a
// network share whose server has a saved login) without a ".." part, a NUL
// or other control character, and on Windows without the \\?\ and \\.\
// device forms (\\?\UNC\ included) or a ':' past the drive (an alternate
// data stream). It looks at the text only: nothing is opened, and no server
// is reached, so a refused share is never connected to.
func checkWebPath(path string) error { return checkWebPathAlso(path, nil) }

// checkWebPathAlso is checkWebPath where a share's server may also have its
// login in also (a settings file being imported, which saves its logins
// before its Backup Sets): the path's form is checked as ever.
func checkWebPathAlso(path string, also func(server string) bool) error {
	if path == "" {
		return errors.New("the path is empty")
	}
	for _, r := range path {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("the path %q holds a control character", path)
		}
	}
	if runtime.GOOS == "windows" {
		// Only two forms are taken: a drive path (X:\...) and a network
		// share (\\server\share\...). Windows takes / and \ alike here,
		// mixed too (/\?\, \/.\), and hands other forms (\??\, \\?\, \\.\,
		// \Device\...) to the system as they are, so they are refused.
		back := strings.ReplaceAll(path, "/", `\`)
		switch {
		case len(back) >= 3 && isASCIILetter(back[0]) && back[1] == ':' && back[2] == '\\':
			if strings.Contains(back[2:], ":") {
				return fmt.Errorf("%s holds a ':' after the drive: %w", quotePath(path), errWebPath)
			}
		case strings.HasPrefix(back, `\\?`) || strings.HasPrefix(back, `\\.\`) || back == `\\.` || strings.HasPrefix(back, `\?`):
			return fmt.Errorf("%s is a device path: %w", quotePath(path), errWebPath)
		case strings.HasPrefix(back, `\\`):
			if err := checkWebShare(path, back, also); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s is not a full path: %w", quotePath(path), errWebPath)
		}
	} else if !filepath.IsAbs(path) {
		return fmt.Errorf("%s is not a full path: %w", quotePath(path), errWebPath)
	}
	for _, part := range strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." {
			return fmt.Errorf("%s holds a \"..\": %w", quotePath(path), errWebPath)
		}
		// Windows drops a dot or space at the end of a name in a plain path
		// (C:\ProgramData\Salvanza. is C:\ProgramData\Salvanza), and keeps
		// it in other forms: such a path is not taken, so every check and
		// every write see one name.
		if runtime.GOOS == "windows" && (strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ")) {
			return fmt.Errorf("%s holds a name that ends with a dot or a space (%q), which Windows does not keep: %w", quotePath(path), part, errWebPath)
		}
	}
	return nil
}

// checkWebShare checks a path on a network share (back: path with every / as
// \): \\server\share\..., with a server that has a saved login. The server is
// compared as it is written with the saved one, capitals aside: another name
// or an address for the same computer is another server. The service would
// otherwise sign in to that server as Local System, so any other share is
// refused here, before anything reaches the network.
func checkWebShare(path, back string, also func(server string) bool) error {
	server, root, ok := splitShare(back)
	if !ok {
		return fmt.Errorf("%s is not a full network share path such as \\\\server\\share\\folder: %w", quotePath(path), errWebPath)
	}
	share := root[len(server)+3:]
	if !validShareServer(server) || strings.ContainsAny(back[2:], `:*?"<>|`) {
		return fmt.Errorf("%s is not a valid network share path: %w", quotePath(path), errWebPath)
	}
	if strings.EqualFold(share, "IPC$") {
		return fmt.Errorf("%s is not a folder: %w", quotePath(path), errWebPath)
	}
	if also != nil && also(server) {
		return nil
	}
	login := webShareLoginNow()
	if login == nil {
		return fmt.Errorf("%s is on a network share, and no network share login is saved for \\\\%s: %w", quotePath(path), server, errWebShare)
	}
	if _, ok := login(server); !ok {
		return fmt.Errorf("%s is on a network share, and no network share login is saved for \\\\%s: %w", quotePath(path), server, errWebShare)
	}
	return nil
}

func isASCIILetter(b byte) bool { return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') }

// quotePath is path in double quotes for a message, as it was typed (%q
// would double every backslash of a Windows path); a path with a control
// character or that is not valid UTF-8 is quoted as Go quotes it.
func quotePath(path string) string {
	if !utf8.ValidString(path) || strings.IndexFunc(path, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		return strconv.Quote(path)
	}
	return `"` + path + `"`
}

// errWebShare is a share whose server has no saved login.
var errWebShare = errors.New("a network share can be used from the web page only on a server with a login saved under Preferences, Network Shares, in the app or the text window on this computer")
