//go:build service

package main

import (
	"errors"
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
	r := newWebRig(t)
	useFakeSharesService(t)
	r.a.config.ShareLogins = map[string]*ShareLogin{"nas": {Server: "nas", Username: "backup", Password: "p"}}
	job := r.job
	job.BackupDirs = append([]string{}, r.job.BackupDirs...)
	job.BackupDirs = append(job.BackupDirs, `\\evil\share\x`)
	err := webJobCall(r.a, r.none, args(t, job), true)
	if !errors.Is(err, errWebShare) {
		t.Errorf("unsaved server: %v", err)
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
