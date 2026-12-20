//go:build service

package main

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/salvanza/salvanza_client/gui/webui"
)

// A server form from the page names its key files: checking the form opens
// them as the service, so a key file elsewhere than the service's own
// folder, a network share above all, is refused before anything is opened
// and before the password is asked. One the settings use already is taken.
func TestWebKeyFilesFromThePage(t *testing.T) {
	r := newWebRig(t)
	dir, err := getConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	r.a.config = &Config{BaseURL: "https://pbs.example:8007", AuthID: "backup@pbs!t", Secret: "stored",
		PBSServers: map[string]*PBSServer{
			"pbs1": {ID: "pbs1", BaseURL: "https://pbs.example:8007", AuthID: "backup@pbs!t", Secret: "s",
				EncryptionKeyFile: `\\keys-host\in-use\k.json`},
		}}
	inFolder := filepath.Join(dir, "k.json")
	for _, c := range []struct {
		file string
		ok   bool
	}{
		{"", true},
		{inFolder, true},
		{filepath.Join(dir, "keys", "master-public.pem"), true},
		{`\\keys-host\in-use\k.json`, true}, // used by pbs1 already
		{`\\wr-no-such-host.invalid\share\k.json`, false},
		{`//wr-no-such-host.invalid/share/k.json`, false},
		{`\\?\UNC\wr-no-such-host.invalid\share\k.json`, false},
		{filepath.Join(dir, "..", "elsewhere", "k.json"), false},
		{filepath.Join(filepath.Dir(dir), "k.json"), false},
		{"k.json", false},
	} {
		if err := webCheckKeyFiles(r.a, c.file); (err == nil) != c.ok {
			t.Errorf("%q: %v", c.file, err)
		}
	}
	far := `\\wr-no-such-host.invalid\share\k.json`

	// The connection test (no password asked) and a changed server.
	for _, cfg := range []Config{
		{BaseURL: "https://pbs.example:8007", AuthID: "backup@pbs!t", EncryptionKeyFile: far},
		{BaseURL: "https://pbs.example:8007", AuthID: "backup@pbs!t", EncryptionKeyFile: inFolder, MasterPubkeyFile: far},
	} {
		if _, err := webTestConfigArg(r.a, args(t, cfg)); err == nil || !strings.Contains(err.Error(), "service's own folder") {
			t.Errorf("connection test with %q / %q: %v", cfg.EncryptionKeyFile, cfg.MasterPubkeyFile, err)
		}
	}
	if _, err := webTestConfigArg(r.a, args(t, Config{BaseURL: "https://pbs.example:8007", AuthID: "backup@pbs!t", EncryptionKeyFile: inFolder})); err != nil {
		t.Errorf("connection test with a key in the folder: %v", err)
	}
	if _, err := webServerArg(r.a, args(t, PBSServer{ID: "pbs1", BaseURL: "https://pbs.example:8007", AuthID: "backup@pbs!t", EncryptionKeyFile: far})); err == nil {
		t.Error("changed server with a key on a share taken")
	}

	// Added or changed from the page: refused before the password.
	var done []string
	savedAdd, savedUpdate := webAddServer, webUpdateServer
	t.Cleanup(func() { webAddServer, webUpdateServer = savedAdd, savedUpdate })
	webAddServer = func(_ *App, p *PBSServer) error { done = append(done, "add"); return nil }
	webUpdateServer = func(_ *App, p *PBSServer) error { done = append(done, "update"); return nil }
	d, err := webui.NewDispatcher(r.a, webServerKeyCalls, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := webServerCalls(r.a, d); err != nil {
		t.Fatal(err)
	}
	for name, pbs := range map[string]PBSServer{
		"AddPBSServer":    {ID: "pbs2", BaseURL: "https://pbs2.example:8007", AuthID: "x@pbs!t", Secret: "s2", EncryptionKeyFile: far},
		"UpdatePBSServer": {ID: "pbs1", BaseURL: "https://pbs.example:8007", AuthID: "backup@pbs!t", MasterPubkeyFile: far, EncryptionKeyFile: inFolder},
	} {
		checks := r.checks
		_, err := d.CallAs(r.right, name, args(t, pbs))
		var ce *webui.ConfirmError
		if err == nil || errors.As(err, &ce) || r.checks != checks {
			t.Errorf("%s with a key file on a share: %v (password asked %d times)", name, err, r.checks-checks)
		}
	}
	if len(done) != 0 {
		t.Errorf("done: %q", done)
	}
}

// A machine set from the page may only take disks of this computer: a run
// opens each as a device, as the service.
func TestWebSetDisks(t *testing.T) {
	saved := webPresentDisks
	t.Cleanup(func() { webPresentDisks = saved })
	webPresentDisks = func() ([]PhysicalDiskInfo, error) {
		return []PhysicalDiskInfo{{DevicePath: `\\.\PhysicalDrive0`}, {DevicePath: "/dev/sda"}}, nil
	}
	job := func(disks ...string) webJobChange {
		return webJobChange{job: ScheduledJob{BackupType: "machine", DriveLetters: disks}}
	}
	for _, ok := range [][]string{nil, {`\\.\PhysicalDrive0`}, {"/dev/sda"}} {
		if err := webCheckSetDisks(job(ok...)); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{`\\wr-no-such-host.invalid\share\disk.img`, `\\.\PhysicalDrive7`, "/srv/disk.img"} {
		if err := webCheckSetDisks(job(bad)); err == nil {
			t.Errorf("%q taken", bad)
		}
	}
	// A disk the set has already is kept, present or not.
	ch := job(`\\.\PhysicalDrive7`)
	ch.oldDisks = map[string]bool{canonicalDevicePath(`\\.\PhysicalDrive7`): true}
	if err := webCheckSetDisks(ch); err != nil {
		t.Errorf("kept disk: %v", err)
	}
}

// From the page, an undelete scan, a roll back preview and the list of a
// set's roll backs refuse a set with a folder on a share whose server has no
// saved login, before any folder is looked at (Windows: elsewhere shares are
// folders the system mounted).
func TestWebSetLooksNeedTheShareRule(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("network share paths are a Windows matter")
	}
	r := newWebRig(t)
	job := ScheduledJob{ID: "nas", Name: "NAS", BackupID: "nas", BackupType: "directory",
		BackupDirs: []string{`\\wr-no-such-host.invalid\share\docs`}, ScheduleMode: "manual"}
	if err := r.a.SaveScheduledJob(job); err != nil {
		t.Fatal(err)
	}
	d, err := (&webService{app: r.a}).dispatcher()
	if err != nil {
		t.Fatal(err)
	}
	for name, a := range map[string][]json.RawMessage{
		"ScanUndelete":    args(t, "nas", 0),
		"PreviewRollback": args(t, "nas", int64(1)),
		"ListRollbacks":   args(t, "nas"),
	} {
		_, err := d.CallAs(r.right, name, a)
		if err == nil || !strings.Contains(err.Error(), "no network share login is saved") {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, err := range map[string]error{
		"scan":    func() error { _, err := r.a.scanUndeleteFor(webActor("mick"), "nas", 0); return err }(),
		"preview": func() error { _, err := r.a.previewRollbackFor(webActor("mick"), "nas", 1); return err }(),
		"list":    func() error { _, err := r.a.listRollbacksFor(webActor("mick"), "nas"); return err }(),
	} {
		if err == nil || !strings.Contains(err.Error(), "no network share login is saved") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Settings read again from disk wait for a network share login being saved
// (its save holds shareSaveMu until the file is written), so its save never
// writes a copy read without it.
func TestSwapConfigWaitsForALoginSave(t *testing.T) {
	a := &App{config: &Config{}}
	fresh := &Config{BaseURL: "https://read-again.example"}
	shareSaveMu.Lock()
	done := make(chan struct{})
	go func() {
		a.swapConfig(func() *Config { return fresh })
		close(done)
	}()
	select {
	case <-done:
		shareSaveMu.Unlock()
		t.Fatal("settings put in place while a login was being saved")
	case <-time.After(100 * time.Millisecond):
	}
	shareSaveMu.Unlock()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("settings never put in place")
	}
	if a.shareLogins() != nil || a.config != fresh {
		t.Errorf("config not swapped: %+v", a.config)
	}
}

// textNamesPath: a share is named by a message about it or below it, not by
// one about another share whose name starts the same.
func TestTextNamesPath(t *testing.T) {
	for _, c := range []struct {
		text, p string
		want    bool
	}{
		{`open \\srv\share\x.txt: access is denied`, `\\srv\share`, true},
		{`open \\srv\share: the network name cannot be found`, `\\srv\share`, true},
		{`\\srv\share`, `\\srv\share`, true},
		{`write "\\srv\share" failed`, `\\srv\share`, true},
		{`open \\srv\share2\x.txt: access is denied`, `\\srv\share`, false},
		{`open \\srv\share2\x.txt and \\srv\share\y`, `\\srv\share`, true},
		{`open \\srv\shares: denied`, `\\srv\share\`, false},
		{`anything`, ``, false},
	} {
		if got := textNamesPath(c.text, c.p); got != c.want {
			t.Errorf("textNamesPath(%q, %q) = %v", c.text, c.p, got)
		}
	}
}
