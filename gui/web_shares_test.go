//go:build service

package main

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
)

// Saving a network share login from the page needs the password typed
// again and a folder to try it on, on that server; it is logged with the
// server and the login's user name, never the share's password.
func TestWebShareLoginCall(t *testing.T) {
	r := newWebRig(t)
	var saved []string
	oldSet, oldDel := webSetShareLogin, webDeleteShareLogin
	t.Cleanup(func() { webSetShareLogin, webDeleteShareLogin = oldSet, oldDel })
	webSetShareLogin = func(_ *App, server, user, pass, testPath string) error {
		saved = append(saved, server+" "+user+" "+testPath)
		if pass == "refused" {
			return errors.New("the user name or password is incorrect")
		}
		return nil
	}
	webDeleteShareLogin = func(_ *App, server string) error { saved = append(saved, "delete "+server); return nil }

	a := args(t, `\\nas`, "backup", "s3cret-share", `\\nas\share`)
	if err := webShareLoginCall(r.a, r.none, a); !isConfirm(err, webWhyShareLogin) {
		t.Errorf("without the password: %v", err)
	}
	if err := webShareLoginCall(r.a, r.wrong, a); err == nil {
		t.Error("a wrong password saved a login")
	}
	if len(saved) != 0 {
		t.Fatalf("saved without the password: %q", saved)
	}
	for _, bad := range [][]any{
		{"nas", "backup", "x", ""},                  // nowhere to try it
		{"nas", "backup", "x", `\\other\share`},     // another server
		{"nas", "backup", "x", `C:\x`},              // not a share
		{"nas", "backup", "x", "\\\\nas\\s\\a\x00"}, // a control character
	} {
		if err := webShareLoginCall(r.a, r.right, args(t, bad...)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if len(saved) != 0 || r.checks != 1 {
		t.Fatalf("a bad request was saved or asked the password: %q, checks %d", saved, r.checks)
	}
	if err := webShareLoginCall(r.a, r.right, a); err != nil {
		t.Fatal(err)
	}
	if len(saved) != 1 || saved[0] != `nas backup \\nas\share` {
		t.Errorf("saved %q", saved)
	}
	l := r.logged("share-login-saved")
	if len(l) != 1 || !strings.Contains(l[0], `server="nas"`) || !strings.Contains(l[0], `share_login="backup"`) {
		t.Errorf("log %q", l)
	}
	for _, line := range r.lines {
		if strings.Contains(line, "s3cret-share") {
			t.Errorf("the share's password is in the access log: %q", line)
		}
	}
	// A login the server refuses is not logged as saved.
	if err := webShareLoginCall(r.a, r.right, args(t, "nas", "backup", "refused", `\\nas\share`)); err == nil {
		t.Error("a refused login reported as saved")
	}
	if len(r.logged("share-login-saved")) != 1 {
		t.Error("a refused login was logged as saved")
	}
}

// A Backup Set from the page may take a new folder on a network share only
// on a server with a saved login; a set that has one already keeps it.
func TestWebJobShareFolders(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("network share paths (\\\\server\\share) are Windows paths; elsewhere shares are mounted folders")
	}
	r := newWebRig(t)
	useFakeSharesService(t)
	r.a.config.ShareLogins = map[string]*ShareLogin{"nas": {Server: "nas", Username: "backup", Password: "p"}}
	oldLogin := webShareLogin
	t.Cleanup(func() { webShareLogin = oldLogin })
	webShareLogin = r.a.shareLoginUser
	job := r.job
	job.BackupDirs = append([]string{}, r.job.BackupDirs...)
	job.BackupDirs = append(job.BackupDirs, `\\evil\share\x`)
	err := webJobCall(r.a, r.none, args(t, job), true)
	if !errors.Is(err, errWebShare) {
		t.Errorf("unsaved server: %v", err)
	}
	// NT and device forms a backup would run as the computer (second review).
	for _, d := range []string{`\??\UNC\evil\share\x`, `\\.\UNC\evil\share\x`, `\\?\UNC\evil\share\x`, `//?/UNC/evil/s`} {
		job.BackupDirs[len(job.BackupDirs)-1] = d
		if err := webJobCall(r.a, r.none, args(t, job), true); err == nil {
			t.Errorf("%s saved", d)
		}
	}
	job.BackupDirs[len(job.BackupDirs)-1] = `\\NAS\share\x`
	if err := webJobCall(r.a, r.none, args(t, job), true); err != nil {
		t.Errorf("saved server: %v", err)
	}
}

// useFakeSharesService turns the service's share logins on, connecting to
// nothing.
func useFakeSharesService(t *testing.T) {
	t.Helper()
	savedUse, savedC, savedD := useShareLogins, shareConnect, shareDisconnect
	useShareLogins = true
	shareConnect = func(root, user, pass string) error { return nil }
	shareDisconnect = func(string) {}
	t.Cleanup(func() { useShareLogins, shareConnect, shareDisconnect = savedUse, savedC, savedD })
}

// A dry run and a split plan from the page walk only folders that pass the
// web page's path rule; nothing else is walked.
func TestWebWalkFolders(t *testing.T) {
	r := newWebRig(t)
	oldDry, oldSplit := webDryRun, webSplitPlan
	t.Cleanup(func() { webDryRun, webSplitPlan = oldDry, oldSplit })
	var walked []string
	webDryRun = func(_ *App, job ScheduledJob) ([]DryRunFolder, error) {
		walked = append(walked, job.BackupDirs...)
		return nil, nil
	}
	webSplitPlan = func(_ *App, dirs []string, _ string, _ []string) ([]map[string]interface{}, error) {
		walked = append(walked, dirs...)
		return nil, nil
	}
	bad := []string{"relative", "/srv/../etc"}
	if runtime.GOOS == "windows" {
		bad = append(bad, `\\evil\share`, `\??\UNC\evil\share`, `\\.\UNC\evil\s`)
	}
	for _, d := range bad {
		job := r.job
		job.BackupDirs = []string{r.job.BackupDirs[0], d}
		if _, err := webDryRunCall(r.a, args(t, job)); err == nil {
			t.Errorf("dry run of %q", d)
		}
		if _, err := webSplitPlanCall(r.a, args(t, []string{d}, "id", []string{})); err == nil {
			t.Errorf("split plan of %q", d)
		}
	}
	if len(walked) != 0 {
		t.Fatalf("walked %q", walked)
	}
	if _, err := webDryRunCall(r.a, args(t, r.job)); err != nil {
		t.Fatal(err)
	}
	if _, err := webSplitPlanCall(r.a, args(t, r.job.BackupDirs, "id", []string{})); err != nil {
		t.Fatal(err)
	}
	if len(walked) != 2 {
		t.Errorf("walked %q", walked)
	}
}

// An in-place restore from the page whose snapshot names an original
// folder the page could not type is refused before the password is asked
// and before anything starts.
func TestWebInPlaceOriginalChecked(t *testing.T) {
	r := newWebRig(t)
	orig := "relative/x"
	if runtime.GOOS == "windows" {
		orig = `\\attacker\s`
	}
	webOriginalPath = func(*App, string, string, int64) string { return orig }
	req := RestoreRequest{BackupID: "b", SnapshotID: "2026-12-19T23:25:10Z", Mode: string(RestoreModeOriginal), AllowCrossHost: true}
	_, err := webRestoreCall(r.a, r.right, args(t, req))
	if err == nil || !strings.Contains(err.Error(), "original folder") {
		t.Errorf("refused with %v", err)
	}
	if r.checks != 0 || len(r.started) != 0 {
		t.Errorf("password asked %d times, started %v", r.checks, r.started)
	}
}

// The restore itself checks every original folder (TargetRoot) for the web
// page, and holds a share among them with its saved login.
func TestRestoreTargetsWeb(t *testing.T) {
	strictHome(t)
	useFakeSharesService(t)
	a := &App{config: &Config{ShareLogins: map[string]*ShareLogin{"nas": {Server: "nas", Username: "u", Password: "p"}}}}
	oldLogin := webShareLogin
	t.Cleanup(func() { webShareLogin = oldLogin })
	webShareLogin = a.shareLoginUser
	var tg restoreTargets
	if err := tg.add(a, webActor("admin"), context.Background(), "relative"); err == nil {
		t.Error("a relative original folder from the web")
	}
	if err := tg.add(a, appActor, context.Background(), "relative"); err != nil {
		t.Errorf("the app: %v", err)
	}
	if runtime.GOOS == "windows" {
		if err := tg.add(a, webActor("admin"), context.Background(), `\\evil\s`); !errors.Is(err, errWebShare) {
			t.Errorf("unsaved share: %v", err)
		}
		if err := tg.add(a, webActor("admin"), context.Background(), `\\nas\s\x`); err != nil {
			t.Fatal(err)
		}
		if shareUsers(`\\nas\s`) != 1 {
			t.Errorf("not held: %d", shareUsers(`\\nas\s`))
		}
		tg.release()
		if shareUsers(`\\nas\s`) != 0 {
			t.Errorf("not let go")
		}
	}
}
