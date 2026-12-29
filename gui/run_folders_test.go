package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/salvanza/salvanza_client/gui/api"
	"github.com/salvanza/salvanza_client/gui/webui"
	"pbscommon"
)

// realTempDir is t.TempDir with its links followed (on macOS /var is a link
// to /private/var, and a folder reached through a link is refused).
func realTempDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// writeTestJobs makes jobs the saved Backup Sets, as they are on disk.
func writeTestJobs(t *testing.T, jobs ...ScheduledJob) {
	t.Helper()
	path, err := getScheduledJobsPath()
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.MarshalIndent(jobs, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// stubRunFolders maps every folder under base to the set's first disk except
// those under base/otherdisk, says what is a system folder and whose profile
// is whose by places, and lets the app choose the folders (admin).
func stubRunFolders(t *testing.T, base string, places systemPlaces, admin bool) {
	t.Helper()
	oldMap, oldPlaces, oldAdmin := mapImageFolder, runFolderPlacesFor, appRunFoldersAdmin
	other := filepath.Join(base, "otherdisk")
	mapImageFolder = func(_ ScheduledJob, dir string) (string, error) {
		if pathWithin(dir, other) {
			return "", fmt.Errorf("it is on disk 2, which the set does not back up")
		}
		rel, _ := filepath.Rel(filepath.VolumeName(dir)+string(filepath.Separator), dir)
		return "drive-sata0.img.fidx@1048576:" + filepath.ToSlash(rel), nil
	}
	runFolderPlacesFor = func(actor) systemPlaces { return places }
	appRunFoldersAdmin = func(*App) bool { return admin }
	t.Cleanup(func() { mapImageFolder, runFolderPlacesFor, appRunFoldersAdmin = oldMap, oldPlaces, oldAdmin })
}

// testPlaces are the system's places of this system in a test.
func testPlaces() systemPlaces {
	if runtime.GOOS == "windows" {
		return systemPlaces{
			system: []string{`C:\Windows`, `C:\Program Files`, `C:\Program Files (x86)`, `C:\ProgramData`},
			homes:  []string{`C:\Users`},
			own:    `C:\Users\mick`,
		}
	}
	return systemPlaces{
		system:     []string{"/etc", "/usr", "/bin", "/sbin", "/boot", "/var", "/opt"},
		libTop:     true,
		homes:      []string{"/home"},
		single:     []string{"/root"},
		own:        "/home/mick",
		volumeRoot: func(d string) string { return "/" },
	}
}

// A run's folder is the root of a drive or mounted volume, a folder of the
// system or its programs or another user's, or an ordinary one.
func TestClassifyFolder(t *testing.T) {
	p := testPlaces()
	var cases map[string]string
	if runtime.GOOS == "windows" {
		// A volume mounted in a folder is never a run's folder
		// (checkRunFolder): only a drive's own root is one.
		cases = map[string]string{
			`C:\`:                         folderDriveRoot,
			`D:\`:                         folderDriveRoot,
			`C:\Windows`:                  folderSystem,
			`c:\windows\System32\drivers`: folderSystem,
			`C:\Program Files\App`:        folderSystem,
			`C:\Program Files (x86)\App`:  folderSystem,
			`C:\ProgramData\Vendor`:       folderSystem,
			`C:\Users`:                    folderSystem,
			`C:\Users\alice\Documents`:    folderSystem,
			`C:\Users\Public`:             folderSystem,
			`C:\Users\mick`:               folderOrdinary,
			`C:\users\MICK\Documents`:     folderOrdinary,
			`C:\Data\Projects`:            folderOrdinary,
			`C:\Windows2`:                 folderOrdinary,
			`D:\Users\alice`:              folderOrdinary,
		}
	} else {
		p.volumeRoot = func(d string) string {
			if pathWithin(d, "/mnt/disk2") {
				return "/mnt/disk2"
			}
			return "/"
		}
		cases = map[string]string{
			"/":                    folderDriveRoot,
			"/mnt/disk2":           folderDriveRoot,
			"/mnt/disk2/photos":    folderOrdinary,
			"/etc":                 folderSystem,
			"/etc/ssh":             folderSystem,
			"/usr/local/bin":       folderSystem,
			"/bin":                 folderSystem,
			"/sbin":                folderSystem,
			"/lib":                 folderSystem,
			"/lib64/x":             folderSystem,
			"/libx32":              folderSystem,
			"/boot/grub":           folderSystem,
			"/var/www":             folderSystem,
			"/opt/app":             folderSystem,
			"/home":                folderSystem,
			"/home/alice":          folderSystem,
			"/home/alice/Pictures": folderSystem,
			"/root":                folderSystem,
			"/home/mick":           folderOrdinary,
			"/home/mick/Documents": folderOrdinary,
			"/srv/data":            folderOrdinary,
			"/etcetera":            folderOrdinary,
			"/data/lib":            folderOrdinary,
		}
	}
	for dir, want := range cases {
		if got := classifyFolder(dir, p); got != want {
			t.Errorf("classifyFolder(%q) = %s, want %s", dir, got, want)
		}
	}
	// Own profile not known: every profile is someone else's.
	p.own = ""
	mine := `C:\Users\mick\Documents`
	if runtime.GOOS != "windows" {
		mine = "/home/mick/Documents"
		// root's own home is root's.
		q := testPlaces()
		q.own = "/root"
		if got := classifyFolder("/root/scripts", q); got != folderOrdinary {
			t.Errorf("root's own home: %s", got)
		}
	}
	if got := classifyFolder(mine, p); got != folderSystem {
		t.Errorf("a profile with no own profile known: %s", got)
	}
}

// What each kind of run needs for each kind of folder, as the window, the
// web page and the command line ask it.
func TestRunFolderGuardOf(t *testing.T) {
	none := runFolderGuard{}
	for _, c := range []struct {
		kind, class, mode string
		want              runFolderGuard
	}{
		{"undelete", folderOrdinary, "app", none},
		{"undelete", folderSystem, "app", none},
		{"undelete", folderDriveRoot, "app", runFolderGuard{warn: true, password: true}},
		{"rollback", folderOrdinary, "app", none},
		{"rollback", folderSystem, "app", runFolderGuard{warn: true, password: true}},
		{"rollback", folderDriveRoot, "app", runFolderGuard{warn: true, typed: true, password: true}},
		{"rollback", folderDriveRoot, "page", runFolderGuard{warn: true, typed: true, password: true}},
		{"undelete", folderSystem, "cli", none},
		{"undelete", folderDriveRoot, "cli", runFolderGuard{warn: true, typed: true}},
		{"rollback", folderSystem, "cli", runFolderGuard{warn: true, typed: true}},
		{"rollback", folderDriveRoot, "cli", runFolderGuard{warn: true, typed: true}},
		{"rollback", folderOrdinary, "cli", none},
	} {
		if got := runFolderGuardOf(c.kind, c.class, c.mode); got != c.want {
			t.Errorf("%s %s %s: %+v, want %+v", c.kind, c.class, c.mode, got, c.want)
		}
	}
}

// The folders typed for a run: full paths, cleaned, on a disk the set backs
// up (why not is said), not links, not in a safety folder, each once.
func TestCheckRunFolders(t *testing.T) {
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	job := ScheduledJob{ID: "m", Name: "PC", BackupType: "machine"}
	docs := filepath.Join(base, "Docs")
	if err := os.Mkdir(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(base, "Gone", "Altogether")
	infos, err := checkRunFolders(job, []string{"  " + docs + string(filepath.Separator) + "  ", "", filepath.Join(gone, "x", "..")}, testPlaces())
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 2 || infos[0].Path != docs || infos[1].Path != gone {
		t.Fatalf("checked folders %+v", infos)
	}
	file := filepath.Join(base, "note.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	twice := []string{docs, docs + string(filepath.Separator)}
	if runtime.GOOS == "windows" {
		twice = []string{docs, strings.ToUpper(docs)}
	}
	sub := filepath.Join(docs, "Sub")
	for _, c := range []struct {
		name    string
		folders []string
		want    string
	}{
		{"relative", []string{"Docs"}, "is not a full path"},
		{"control", []string{docs + "\x07"}, "control character"},
		{"safety folder", []string{filepath.Join(base, pbscommon.RollbackSafetyFolder, "PC")}, "safety folder"},
		{"a file", []string{file}, "is a file"},
		{"twice", twice, "is given twice"},
		{"other disk", []string{filepath.Join(base, "otherdisk", "Photos")}, "cannot be used: it is on disk 2, which the set does not back up"},
		{"only blank", []string{"", "  "}, errRunFoldersNone.Error()},
		{"none", nil, errRunFoldersNone.Error()},
		{"two, one is bad", []string{docs, "rel"}, "is not a full path"},
		{"inside another", []string{docs, sub}, quotePath(sub) + " is inside " + quotePath(docs)},
		{"another inside", []string{sub, docs}, quotePath(sub) + " is inside " + quotePath(docs)},
	} {
		_, err := checkRunFolders(job, c.folders, testPlaces())
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
	// Side by side, and one whose name only starts like another's: both.
	if _, err := checkRunFolders(job, []string{docs, docs + "2", filepath.Join(base, "Other")}, testPlaces()); err != nil {
		t.Errorf("folders side by side: %v", err)
	}
	if _, err := checkRunFolders(ScheduledJob{BackupType: "directory"}, []string{docs}, testPlaces()); !errors.Is(err, errRunFoldersMachineOnly) {
		t.Errorf("folder set: %v", err)
	}

	// A symbolic link, and a folder reached through one.
	link := filepath.Join(base, "Link")
	if err := os.Symlink(docs, link); err != nil {
		t.Logf("no symbolic links here (%v): link checks skipped", err)
		return
	}
	for _, p := range []string{link, filepath.Join(link, "Sub")} {
		if _, err := checkRunFolders(job, []string{p}, testPlaces()); err == nil || !strings.Contains(err.Error(), "symbolic link or junction") {
			t.Errorf("%s: %v", p, err)
		}
	}

	// Checked, then swapped for a link before the run walks or writes it:
	// the run stops (recheckRunFolders).
	swap := filepath.Join(base, "Swapped")
	if err := os.Mkdir(swap, 0o755); err != nil {
		t.Fatal(err)
	}
	infos, err = checkRunFolders(job, []string{swap}, testPlaces())
	if err != nil {
		t.Fatal(err)
	}
	run := withRunFolders(job, infos)
	if err := recheckRunFolders(run); err != nil {
		t.Fatalf("nothing changed: %v", err)
	}
	if err := os.Remove(swap); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(docs, swap); err != nil {
		t.Fatal(err)
	}
	if err := recheckRunFolders(run); err == nil || !strings.Contains(err.Error(), "has changed since it was checked") || !strings.Contains(err.Error(), "symbolic link or junction") {
		t.Errorf("swapped for a link: %v", err)
	}
	// The set's own folders are not run folders: nothing to check again.
	if err := recheckRunFolders(job); err != nil {
		t.Errorf("own folders: %v", err)
	}
}

// What keeps a Windows path from being a plain folder on a drive with a
// letter: checked on its own, so on every system.
func TestWindowsFolderProblem(t *testing.T) {
	for p, want := range map[string]string{
		`C:\Data\Projects`:              "",
		`C:\`:                           "",
		`d:\x`:                          "",
		`C:\Windows::$INDEX_ALLOCATION`: "colon after the drive letter",
		`C:\Data:stream`:                "colon after the drive letter",
		`C:\Data\file.txt:$DATA`:        "colon after the drive letter",
		`C:\Data.`:                      "ending in a dot or a space",
		`C:\Data \Sub`:                  "ending in a dot or a space",
		`\\server\share\x`:              "not a folder on a drive with a letter",
		`\\?\C:\x`:                      "not a folder on a drive with a letter",
		`1:\x`:                          "not a folder on a drive with a letter",
		`C:x`:                           "not a folder on a drive with a letter",
	} {
		got := windowsFolderProblem(p)
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("windowsFolderProblem(%q) = %q, want %q", p, got, want)
		}
	}
}

// A folder typed again must be the folder exactly: capitals aside on
// Windows, and one separator after it; nothing is cleaned.
func TestTypedAgain(t *testing.T) {
	sep := string(filepath.Separator)
	dir := filepath.Join(filepath.VolumeName(os.TempDir())+sep, "etc")
	root := filepath.VolumeName(os.TempDir()) + sep
	for _, c := range []struct {
		path, typed string
		want        bool
	}{
		{dir, dir, true},
		{dir, " " + dir + " ", true},
		{dir, dir + sep, true},
		{dir, dir + sep + sep, false},
		{dir, dir + sep + ".", false},
		{dir, dir + sep + "." + sep, false},
		{dir, filepath.Join(dir, "x") + sep + "..", false},
		{dir, "", false},
		{root, root, true},
		{root, root + ".", false},
		{root, root + sep, false},
	} {
		if got := typedAgain(c.path, []string{c.typed}); got != c.want {
			t.Errorf("typedAgain(%q, %q) = %v", c.path, c.typed, got)
		}
	}
	if runtime.GOOS == "windows" {
		if !typedAgain(`C:\Windows`, []string{`c:\WINDOWS`}) || !typedAgain(`C:\Windows`, []string{`C:\Windows/`}) {
			t.Errorf("capitals or the other separator refused on Windows")
		}
	} else if typedAgain("/etc", []string{"/ETC"}) {
		t.Errorf("capitals accepted where names are case sensitive")
	}
}

// The folders of a run replace the set's in a copy that is never saved; only
// an administrator may choose them.
func TestSetJobForRun(t *testing.T) {
	deployTestDir(t)
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	own := filepath.Join(base, "Own")
	run := filepath.Join(base, "ChosenForTheRun")
	for _, d := range []string{own, run} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeTestJobs(t,
		ScheduledJob{ID: "m", Name: "PC", BackupType: "machine", ImageFolders: []string{own}},
		ScheduledJob{ID: "d", Name: "Docs", BackupType: "directory", BackupDirs: []string{own}})
	a := &App{config: &Config{}}

	job, infos, err := a.setJobForRun(appActor, "m", []string{run})
	if err != nil {
		t.Fatal(err)
	}
	if !job.runFolders || len(job.ImageFolders) != 1 || job.ImageFolders[0] != run || len(infos) != 1 || infos[0].Class != folderOrdinary {
		t.Fatalf("run copy %+v, folders %+v", job, infos)
	}
	if f := setFoldersOf(job); len(f) != 1 || f[0].Dir != run {
		t.Fatalf("the run works on %+v", f)
	}
	if runKey(job) == "m" || !strings.Contains(runKey(job), run) {
		t.Errorf("run key %q", runKey(job))
	}
	// Never saved.
	jobs, err := a.GetScheduledJobs()
	if err != nil {
		t.Fatal(err)
	}
	if jobs[0].ImageFolders[0] != own || len(jobs[0].ImageFolders) != 1 {
		t.Fatalf("the set was changed: %+v", jobs[0].ImageFolders)
	}
	path, _ := getScheduledJobsPath()
	if data, _ := os.ReadFile(path); strings.Contains(string(data), "ChosenForTheRun") || strings.Contains(string(data), "runFolders") {
		t.Fatalf("the run's folders were saved: %s", data)
	}

	// No folders, or blank lines only: the set's own.
	for _, none := range [][]string{nil, {"", " "}} {
		job, infos, err := a.setJobForRun(appActor, "m", none)
		if err != nil || job.runFolders || infos != nil || job.ImageFolders[0] != own {
			t.Errorf("%q: %+v %v", none, job.ImageFolders, err)
		}
	}
	// A folder set keeps its own.
	if _, _, err := a.setJobForRun(appActor, "d", []string{run}); !errors.Is(err, errRunFoldersMachineOnly) {
		t.Errorf("folder set: %v", err)
	}
	// From the web page, an administrator only.
	if _, _, err := a.setJobForRun(webActor("mick"), "m", []string{run}); err != nil {
		t.Errorf("web administrator: %v", err)
	}
	for name, who := range map[string]actor{"web user": {Account: "alice", Web: true}, "web nobody": {Web: true}} {
		if _, _, err := a.setJobForRun(who, "m", []string{run}); !errors.Is(err, errRunFoldersNeedAdmin) || !strings.Contains(err.Error(), "needs an administrator") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// In the app, not without an administrator's rights.
	stubRunFolders(t, base, testPlaces(), false)
	if _, _, err := a.setJobForRun(appActor, "m", []string{run}); !errors.Is(err, errRunFoldersNeedAdmin) {
		t.Errorf("not an administrator: %v", err)
	}
	if _, err := a.checkRunFoldersFor(appActor, "m", []string{run}); !errors.Is(err, errRunFoldersNeedAdmin) {
		t.Errorf("check, not an administrator: %v", err)
	}
	if _, err := a.undeleteRunFor(appActor, "m", []UndeleteItem{{Path: "a"}}, "", true, RunFolders{Folders: []string{run}}); !errors.Is(err, errRunFoldersNeedAdmin) {
		t.Errorf("undelete, not an administrator: %v", err)
	}
	if _, err := a.rollbackRunFor(appActor, "m", 1, rollbackReplace, false, 0, true, RunFolders{Folders: []string{run}}); !errors.Is(err, errRunFoldersNeedAdmin) {
		t.Errorf("roll back, not an administrator: %v", err)
	}
	// The set's own folders need no administrator.
	if _, _, err := a.setJobForRun(appActor, "m", nil); err != nil {
		t.Errorf("own folders: %v", err)
	}
}

// The start calls check the guards themselves: the folder typed again, and
// the password again (the page's, the app's checked by the system), whatever
// the window did.
func TestCheckRunFolderGuards(t *testing.T) {
	root := RunFolderInfo{Path: filepath.VolumeName(os.TempDir()) + string(filepath.Separator), Class: folderDriveRoot}
	sys := RunFolderInfo{Path: filepath.Join(root.Path, "etc"), Class: folderSystem}
	plain := RunFolderInfo{Path: filepath.Join(root.Path, "data"), Class: folderOrdinary}
	oldCheck, oldAdmin := appPasswordCheck, appRunFoldersAdmin
	t.Cleanup(func() { appPasswordCheck, appRunFoldersAdmin = oldCheck, oldAdmin })
	// The app run as an administrator first; without, at the end.
	appRunFoldersAdmin = func(*App) bool { return true }
	var checked []string
	a := &App{config: &Config{}}
	appPasswordCheck = func(got *App, account, password string) error {
		if got != a {
			t.Errorf("checked for another app")
		}
		checked = append(checked, account)
		switch password {
		case "right":
			return nil
		case "nocheck":
			return &webui.UnavailableError{Reason: "no PAM here"}
		}
		return errors.New("refused")
	}
	guard := func(who actor, kind string, f []RunFolderInfo, run RunFolders) error {
		return checkRunFolderGuards(a, who, kind, f, run)
	}

	// Ordinary folders: nothing more, anywhere.
	for _, who := range []actor{appActor, webActor("mick"), cliActor} {
		for _, kind := range []string{"undelete", "rollback"} {
			if err := guard(who, kind, []RunFolderInfo{plain}, RunFolders{}); err != nil {
				t.Errorf("%+v %s ordinary: %v", who, kind, err)
			}
		}
	}
	// Undelete in a system folder: as ever.
	if err := guard(appActor, "undelete", []RunFolderInfo{sys}, RunFolders{}); err != nil {
		t.Errorf("undelete system: %v", err)
	}

	// The app: the signed-in account's own password, checked as the web
	// interface's sign-in checks it.
	if err := guard(appActor, "rollback", []RunFolderInfo{sys}, RunFolders{}); !errors.Is(err, errRunFoldersPasswordNeeded) {
		t.Errorf("app, no password: %v", err)
	}
	if err := guard(appActor, "rollback", []RunFolderInfo{sys}, RunFolders{Password: "incorrect"}); !errors.Is(err, errRunFoldersPasswordRefused) {
		t.Errorf("app, incorrect password: %v", err)
	}
	if err := guard(appActor, "rollback", []RunFolderInfo{sys}, RunFolders{Password: "nocheck"}); err == nil || !strings.Contains(err.Error(), "-confirm-folder") || !strings.Contains(err.Error(), "no PAM here") {
		t.Errorf("app, no check here: %v", err)
	}
	if err := guard(appActor, "rollback", []RunFolderInfo{sys}, RunFolders{Password: "right"}); err != nil {
		t.Errorf("app, right password: %v", err)
	}
	if len(checked) != 3 || checked[2] != signedInAccount() {
		t.Errorf("checked %q, want the signed-in account %q", checked, signedInAccount())
	}
	if err := guard(appActor, "undelete", []RunFolderInfo{root}, RunFolders{}); !errors.Is(err, errRunFoldersPasswordNeeded) {
		t.Errorf("app, undelete in a root without the password: %v", err)
	}
	// A root to roll back: typed again first, exactly (capitals aside on
	// Windows), then the password.
	run := RunFolders{Password: "right"}
	if err := guard(appActor, "rollback", []RunFolderInfo{root}, run); err == nil || !strings.Contains(err.Error(), "type the folder again") {
		t.Errorf("root not typed: %v", err)
	}
	run.Confirm = []string{filepath.Join(root.Path, "data")}
	if err := guard(appActor, "rollback", []RunFolderInfo{root}, run); err == nil || !strings.Contains(err.Error(), "type the folder again") {
		t.Errorf("root typed incorrectly: %v", err)
	}
	typed := root.Path
	if runtime.GOOS == "windows" {
		typed = strings.ToLower(typed)
	}
	run.Confirm = []string{" " + typed + " "}
	if err := guard(appActor, "rollback", []RunFolderInfo{root}, run); err != nil {
		t.Errorf("root typed: %v", err)
	}
	run.Password = ""
	if err := guard(appActor, "rollback", []RunFolderInfo{root}, run); !errors.Is(err, errRunFoldersPasswordNeeded) {
		t.Errorf("root typed, no password: %v", err)
	}

	// The web page: its own password box, never a password in the call.
	page := webActor("mick")
	if err := guard(page, "rollback", []RunFolderInfo{sys}, RunFolders{Password: "right"}); !errors.Is(err, errRunFoldersPasswordNeeded) {
		t.Errorf("page, not asked again: %v", err)
	}
	page.Reconfirmed = true
	if err := guard(page, "rollback", []RunFolderInfo{sys}, RunFolders{}); err != nil {
		t.Errorf("page, asked again: %v", err)
	}
	if err := guard(page, "rollback", []RunFolderInfo{root}, RunFolders{}); err == nil || !strings.Contains(err.Error(), "type the folder again") {
		t.Errorf("page, root not typed: %v", err)
	}

	// The command line: -confirm-folder for what needs more than a warning;
	// an undelete in a system folder runs as ever, there as in the app.
	if err := guard(cliActor, "undelete", []RunFolderInfo{sys}, RunFolders{}); err != nil {
		t.Errorf("cli, undelete in a system folder: %v", err)
	}
	if err := guard(cliActor, "undelete", []RunFolderInfo{root}, RunFolders{}); err == nil || !strings.Contains(err.Error(), "-confirm-folder") {
		t.Errorf("cli, undelete in a root not confirmed: %v", err)
	}
	if err := guard(cliActor, "rollback", []RunFolderInfo{sys}, RunFolders{}); err == nil || !strings.Contains(err.Error(), "-confirm-folder") {
		t.Errorf("cli, system not confirmed: %v", err)
	}
	if err := guard(cliActor, "rollback", []RunFolderInfo{plain, root}, RunFolders{Confirm: []string{root.Path}}); err != nil {
		t.Errorf("cli, root confirmed: %v", err)
	}

	// The app without an administrator's rights (connected to the service):
	// the password for every run on folders chosen for it, ordinary ones
	// too; the web page and the command line are not changed by it.
	appRunFoldersAdmin = func(*App) bool { return false }
	checked = nil
	for _, kind := range []string{"undelete", "rollback"} {
		if err := guard(appActor, kind, []RunFolderInfo{plain}, RunFolders{}); !errors.Is(err, errRunFoldersPasswordNeeded) {
			t.Errorf("not elevated, %s ordinary without the password: %v", kind, err)
		}
		if err := guard(appActor, kind, []RunFolderInfo{plain}, RunFolders{Password: "incorrect"}); !errors.Is(err, errRunFoldersPasswordRefused) {
			t.Errorf("not elevated, %s ordinary, incorrect password: %v", kind, err)
		}
		if err := guard(appActor, kind, []RunFolderInfo{plain}, RunFolders{Password: "right"}); err != nil {
			t.Errorf("not elevated, %s ordinary, right password: %v", kind, err)
		}
	}
	if len(checked) != 4 {
		t.Errorf("checked %d passwords, want 4", len(checked))
	}
	if err := guard(appActor, "undelete", nil, RunFolders{}); err != nil {
		t.Errorf("not elevated, the set's own folders: %v", err)
	}
	if err := guard(page, "rollback", []RunFolderInfo{plain}, RunFolders{}); err != nil {
		t.Errorf("not elevated app, web page ordinary: %v", err)
	}
	if err := guard(cliActor, "rollback", []RunFolderInfo{plain}, RunFolders{}); err != nil {
		t.Errorf("not elevated app, cli ordinary: %v", err)
	}
}

// Who may choose a run's folders, by the real rule (appRunFoldersAdmin as
// it is): this process's own rights; an app connected to the service, with
// the password always; never an app that is not connected, nor the command
// line without the rights.
func TestAppRunFoldersAdminRule(t *testing.T) {
	plain := &App{config: &Config{}}
	if appRunFoldersAdmin(plain) != jobsAdmin() {
		t.Fatalf("appRunFoldersAdmin %v, this process's rights %v", appRunFoldersAdmin(plain), jobsAdmin())
	}
	if !appRunFoldersAdmin(&App{config: &Config{}, isServiceProcess: true}) {
		t.Errorf("the service is not taken as an administrator")
	}

	// An app on the service's settings, holding its token or not.
	notConnected := &App{config: &Config{}, apiClient: &api.Client{}}
	notConnected.serviceSettings.Store(true)
	connected := &App{config: &Config{}, apiClient: &api.Client{}}
	connected.serviceSettings.Store(true)
	connected.svcConnected.Store(true)
	if appRunFoldersAdmin(connected) != jobsAdmin() {
		t.Errorf("working through the service counts as an administrator's rights")
	}

	if jobsAdmin() {
		// Run as an administrator or root: every way may choose them, and
		// the app asks the password only for what needs it.
		for name, a := range map[string]*App{"plain": plain, "not connected": notConnected, "connected": connected} {
			if err := a.mayChooseRunFolders(appActor); err != nil {
				t.Errorf("%s, elevated: %v", name, err)
			}
			if appPasswordAlways(a, appActor) {
				t.Errorf("%s, elevated: the password for every run", name)
			}
		}
		if err := plain.mayChooseRunFolders(cliActor); err != nil {
			t.Errorf("cli, elevated: %v", err)
		}
		t.Log("run with an administrator's rights: the refusals without them are not seen here")
		return
	}
	if err := plain.mayChooseRunFolders(appActor); !errors.Is(err, errRunFoldersNeedAdmin) {
		t.Errorf("app on its own, not elevated: %v", err)
	}
	if err := notConnected.mayChooseRunFolders(appActor); !errors.Is(err, errRunFoldersNeedAdmin) {
		t.Errorf("app not connected to the service: %v", err)
	}
	if err := connected.mayChooseRunFolders(appActor); err != nil {
		t.Errorf("app connected to the service: %v", err)
	}
	if !appPasswordAlways(connected, appActor) {
		t.Errorf("app connected to the service, not elevated: the password is not asked for every run")
	}
	for name, a := range map[string]*App{"plain": plain, "connected": connected} {
		if err := a.mayChooseRunFolders(cliActor); !errors.Is(err, errRunFoldersNeedAdmin) {
			t.Errorf("cli (%s), not elevated: %v", name, err)
		}
	}
	if appPasswordAlways(connected, webActor("mick")) || appPasswordAlways(connected, cliActor) {
		t.Errorf("the web page or the command line asked for the app's password")
	}
}
