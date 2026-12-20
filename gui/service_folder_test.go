//go:build service

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"pbscommon"
)

// linkFolderTo makes link a link to the folder target: a junction on Windows
// (no rights needed), a symbolic link elsewhere.
func linkFolderTo(t *testing.T, link, target string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Fatalf("mklink /J %s: %v: %s", link, err, out)
		}
		return
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

// A share of this very computer, or an administrative one, leads back to its
// own drives (\\localhost\C$\ProgramData): refused, without connecting.
func TestOwnShareRefused(t *testing.T) {
	host, _ := os.Hostname()
	for _, p := range []string{
		`\\localhost\data\x`, `\\LOCALHOST.\data`, `\\127.0.0.1\data`, `\\127.1\data`,
		`\\[::1]\data`, `\\0--1.ipv6-literal.net\data`, `\\2130706433\data`,
		`\\` + host + `\data`, `\\nas\C$\x`, `\\nas\ADMIN$`, `\\.\data`,
	} {
		if err := ownShare(p); err == nil {
			t.Errorf("%s taken", p)
		}
	}
	for _, p := range []string{`\\nas\data\x`, `\\192.0.2.7\backup`, `\\nas.example.com\data`} {
		if err := ownShare(p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
}

func isServiceFolderErr(err error) bool {
	return err != nil && strings.Contains(err.Error(), "service's own folder")
}

// From the web page nothing is written in the service's own folders (its
// settings and keys, its logs): not as a destination, not by New folder, not
// as a set's folder, not reached through a link, another case or the \\?\
// form; the place guard refuses each file and folder there. The folder above
// is taken (its other files are not the service's), listing is not writing,
// and the app is not held to it.
func TestWebServiceFolderNotWritten(t *testing.T) {
	r := newWebRig(t)
	dir, err := getConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	web := webActor("mick")
	for _, p := range []string{dir, filepath.Join(dir, "keys"), filepath.Join(dir, "keys", "new", "k.json")} {
		if err := web.mayWrite(p); !isServiceFolderErr(err) {
			t.Errorf("web write %s: %v", p, err)
		}
		if err := appActor.mayWrite(p); err != nil {
			t.Errorf("app write %s: %v", p, err)
		}
	}
	if logDir != "" {
		if err := web.mayWrite(filepath.Join(logDir, "x.log")); !isServiceFolderErr(err) {
			t.Errorf("log folder: %v", err)
		}
	}
	if foldsCase {
		if err := web.mayWrite(strings.ToUpper(filepath.Join(dir, "keys"))); !isServiceFolderErr(err) {
			t.Errorf("other case: %v", err)
		}
	}
	if err := web.mayRead(dir); err != nil {
		t.Errorf("listing the folder: %v", err)
	}
	for _, p := range []string{filepath.Dir(dir), r.dir} {
		if err := web.mayWrite(p); err != nil {
			t.Errorf("web write %s: %v", p, err)
		}
	}

	// Through a link to the folder above the service's own.
	above := filepath.Join(r.dir, "above")
	linkFolderTo(t, above, filepath.Dir(dir))
	if err := web.mayWrite(filepath.Join(above, filepath.Base(dir), "k.json")); !isServiceFolderErr(err) {
		t.Errorf("through a link: %v", err)
	}
	if err := web.mayWrite(above); err != nil {
		t.Errorf("the link itself: %v", err)
	}

	// New folder.
	if _, err := r.a.createFolderFor(web, filepath.Dir(dir), filepath.Base(dir)); !isServiceFolderErr(err) {
		t.Errorf("new folder with the service folder's name: %v", err)
	}
	if _, err := r.a.createFolderFor(web, above, filepath.Base(dir)); !isServiceFolderErr(err) {
		t.Errorf("new folder through a link: %v", err)
	}
	if _, err := r.a.createFolderFor(web, dir, "inside"); !isServiceFolderErr(err) {
		t.Errorf("new folder inside: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "inside")); err == nil {
		t.Error("a folder was made in the service's folder")
	}
	if _, err := r.a.createFolderFor(web, r.dir, "fresh"); err != nil {
		t.Errorf("new folder elsewhere: %v", err)
	}

	// A restore and an undelete to it: refused before anything starts.
	if _, err := r.a.restoreFor(web, RestoreRequest{BackupID: "b", SnapshotID: "2026-12-19T22:00:00Z", DestPath: filepath.Join(dir, "r"), Mode: "alternate_abs"}); !isServiceFolderErr(err) {
		t.Errorf("restore: %v", err)
	}
	items := []UndeleteItem{{Archive: "data.pxar.didx", Path: "a.txt", SnapshotUnix: 1}}
	if _, err := r.a.undeleteFor(web, "docs", items, filepath.Join(above, filepath.Base(dir)), false); !isServiceFolderErr(err) {
		t.Errorf("undelete: %v", err)
	}

	// A set of the service's own folder: looked at from the page, written
	// to only in the app.
	job := ScheduledJob{ID: "svc", Name: "Svc", BackupID: "svc", BackupType: "directory", BackupDirs: []string{filepath.Join(dir, "keys")}, ScheduleMode: "manual"}
	if err := web.mayReadSet(job); err != nil {
		t.Errorf("looking at the set: %v", err)
	}
	if err := web.mayWriteSet(job, ""); !isServiceFolderErr(err) {
		t.Errorf("writing the set: %v", err)
	}
	if err := appActor.mayWriteSet(job, ""); err != nil {
		t.Errorf("the app writing the set: %v", err)
	}

	// The place guard, for each file and folder of a run.
	if appActor.placeGuard() != nil {
		t.Error("the app has a place guard")
	}
	g := web.placeGuard()
	refused := []string{filepath.Join(dir, "k.json"), dir, filepath.Join(above, filepath.Base(dir), "keys", "k.json")}
	if runtime.GOOS == "windows" {
		refused = append(refused, pbscommon.LongPath(filepath.Join(dir, "k.json")))
	}
	for _, p := range refused {
		if why := g(p); !strings.Contains(why, "service's own folder") {
			t.Errorf("guard %s: %q", p, why)
		}
	}
	for _, p := range []string{filepath.Join(r.dir, "x.txt"), filepath.Join(above, "other.txt"), filepath.Join(r.dir, "new", "deeper", "y.txt")} {
		if why := g(p); why != "" {
			t.Errorf("guard %s: %q", p, why)
		}
	}
}

// The service folder check fails closed: a part of the way that is there
// but cannot be followed (a link or junction to nothing) is refused, by the
// check and by the place guard. The place guard keeps nothing between calls:
// a folder swapped for a link to the service's folder during a run is seen
// at the next file. On Windows a name ending in a dot or a space is not
// taken from the page, so C:\ProgramData\Salvanza. is not a way into the
// service's folder.
func TestServiceFolderFailsClosed(t *testing.T) {
	r := newWebRig(t)
	dir, err := getConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	web := webActor("mick")

	// A link to nothing.
	gone := filepath.Join(r.dir, "gone")
	if err := os.Mkdir(gone, 0o700); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(r.dir, "dangling")
	linkFolderTo(t, dangling, gone)
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	if _, err := resolvedPath(filepath.Join(dangling, "x")); err == nil {
		t.Error("a link to nothing was resolved")
	}
	if err := checkServiceFolder(filepath.Join(dangling, "x")); err == nil || !strings.Contains(err.Error(), "cannot be told where it leads") {
		t.Errorf("check through a link to nothing: %v", err)
	}
	g := web.placeGuard()
	if why := g(filepath.Join(dangling, "x", "f.txt")); !strings.Contains(why, "cannot be told where it leads") {
		t.Errorf("guard through a link to nothing: %q", why)
	}

	// A folder swapped for a link between two files of a run.
	swap := filepath.Join(r.dir, "swap")
	if err := os.Mkdir(swap, 0o700); err != nil {
		t.Fatal(err)
	}
	if why := g(filepath.Join(swap, "a.txt")); why != "" {
		t.Fatalf("plain folder: %q", why)
	}
	if err := os.Remove(swap); err != nil {
		t.Fatal(err)
	}
	linkFolderTo(t, swap, dir)
	if why := g(filepath.Join(swap, "b.txt")); !strings.Contains(why, "service's own folder") {
		t.Errorf("the same folder, now a link to the service's folder: %q", why)
	}

	if runtime.GOOS != "windows" {
		return
	}
	for _, p := range []string{dir + ".", dir + " ", filepath.Join(dir+".", "x"), filepath.Join(dir+" ", "keys")} {
		if err := checkWebPath(p); err == nil || !strings.Contains(err.Error(), "ends with a dot or a space") {
			t.Errorf("path %q: %v", p, err)
		}
		if err := web.mayWrite(p); err == nil {
			t.Errorf("write %q taken", p)
		}
	}
	for _, parent := range []string{dir + ".", dir + " "} {
		if _, err := r.a.createFolderFor(web, parent, "r7"); err == nil {
			t.Errorf("new folder in %q made", parent)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "r7")); err == nil {
		t.Error("a folder was made in the service's folder")
		_ = os.Remove(filepath.Join(dir, "r7"))
	}
}

// writeTestKey writes a new key file at path.
func writeTestKey(t *testing.T, path string) {
	t.Helper()
	key, err := pbscommon.GenerateEncryptionKey()
	if err != nil {
		t.Fatal(err)
	}
	c, err := pbscommon.NewCryptConfig(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := pbscommon.SaveKeyFile(path, c); err != nil {
		t.Fatal(err)
	}
}

// The service reads a key file only as a plain file in place: a key file
// that is a link, or one reached through a link in the service's folder, is
// refused when it is read, looked at or named from the page or the app's
// key calls; a plain one in the folder is taken.
func TestServiceKeyFileLinks(t *testing.T) {
	if !pbscommon.KeyFileLinksRefused() {
		t.Fatal("the service build does not refuse key file links")
	}
	r := newWebRig(t)
	dir, err := getConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(r.dir, "outside")
	if err := os.Mkdir(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestKey(t, filepath.Join(outside, "k.json"))

	plain := filepath.Join(dir, "r6-plain.json")
	writeTestKey(t, plain)
	t.Cleanup(func() { _ = os.Remove(plain) })
	if err := serviceKeyFileCheck(plain); err != nil {
		t.Errorf("plain: %v", err)
	}
	if info := inspectKeyFile(plain); !info.Usable {
		t.Errorf("plain: %s", info.Reason)
	}
	if _, err := serviceKeyArg(args(t, plain)); err != nil {
		t.Errorf("plain key call: %v", err)
	}
	if err := webCheckKeyFiles(r.a, plain); err != nil {
		t.Errorf("plain from the page: %v", err)
	}

	// A folder link in the service's folder.
	lnk := filepath.Join(dir, "r6-link")
	linkFolderTo(t, lnk, outside)
	t.Cleanup(func() { _ = os.Remove(lnk) })
	inLink := filepath.Join(lnk, "k.json")
	if err := serviceKeyFileCheck(inLink); !errors.Is(err, pbscommon.ErrKeyFileLink) {
		t.Errorf("through a folder link: %v", err)
	}
	if info := inspectKeyFile(inLink); info.Usable || info.Exists {
		t.Errorf("through a folder link inspected: %+v", info)
	}
	if _, err := readServiceKeyFile(inLink); err == nil {
		t.Error("read through a folder link")
	}
	if _, err := serviceKeyArg(args(t, inLink)); err == nil || !strings.Contains(err.Error(), "is in that folder but leads outside it through a symbolic link or junction") {
		t.Errorf("key call through a folder link: %v", err)
	}
	if err := webCheckKeyFiles(r.a, inLink); err == nil || !strings.Contains(err.Error(), "is in that folder but leads outside it through a symbolic link or junction") {
		t.Errorf("from the page through a folder link: %v", err)
	}
	if _, err := r.a.GenerateEncryptionKeyFile(filepath.Join(lnk, "new.json")); err == nil {
		t.Error("key made through a folder link")
	}
	if _, err := os.Stat(filepath.Join(outside, "new.json")); err == nil {
		t.Error("a key was written through the link")
	}

	// A key file that is a link (where the system lets the test make one).
	fl := filepath.Join(dir, "r6-file-link.json")
	if err := os.Symlink(filepath.Join(outside, "k.json"), fl); err != nil {
		t.Logf("no file link here (%v): the folder link cases stand", err)
		return
	}
	t.Cleanup(func() { _ = os.Remove(fl) })
	if info := inspectKeyFile(fl); info.Usable || !strings.Contains(info.Reason, "symbolic link") {
		t.Errorf("file link inspected: %+v", info)
	}
	if err := webCheckKeyFiles(r.a, fl); err == nil {
		t.Error("file link from the page")
	}
	if _, err := readServiceKeyFile(fl); !errors.Is(err, pbscommon.ErrKeyFileLink) {
		t.Errorf("file link read: %v", err)
	}
	if err := (&Config{EncryptionKeyFile: fl}).validateEncryptionKeyFile(); !errors.Is(err, pbscommon.ErrKeyFileLink) {
		t.Errorf("file link as the encryption key: %v", err)
	}
	if err := (&Config{MasterPubkeyFile: fl}).applyKeyOptions(); !errors.Is(err, pbscommon.ErrKeyFileLink) {
		t.Errorf("file link as the master public key: %v", err)
	}
	if err := (&Config{EncryptionKeyFile: fl}).loadCryptConfig(); !errors.Is(err, pbscommon.ErrKeyFileLink) {
		t.Errorf("file link unlocked: %v", err)
	}
}

// plantRollbackRecord writes a finished roll back record of the rig's set
// into writeRoot (a .pbs-rollback folder) as if it were kept in namedRoot.
func plantRollbackRecord(t *testing.T, writeRoot, namedRoot, stamp string) string {
	t.Helper()
	recDir := filepath.Join(writeRoot, "Docs", stamp)
	if err := os.MkdirAll(recDir, 0o700); err != nil {
		t.Fatal(err)
	}
	m := rollbackManifest{JobID: "docs", SetName: "Docs", SnapshotID: "2026-12-19T22:00:00Z", Policy: rollbackReplace,
		Created: time.Now(), Status: "done", SafetyRoots: []string{filepath.Join(namedRoot, "Docs", stamp)}}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(recDir, "rollback.json")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// A roll back keeps and reads nothing through a link at its safety folder:
// one there, or at a record's own folder, is not listed (so neither undone
// nor deleted from the page), Undo and Delete kept versions refuse it, and
// a roll back stops before it moves anything. The place guard leaves a file
// where it is.
func TestRollbackSafetyLinks(t *testing.T) {
	r := newWebRig(t)
	web := webActor("mick")
	const stamp = "20261220-000000"
	elsewhere := filepath.Join(r.dir, "elsewhere", pbscommon.RollbackSafetyFolder)
	planted := plantRollbackRecord(t, elsewhere, r.safety, stamp)
	if err := os.MkdirAll(filepath.Dir(r.safety), 0o700); err != nil {
		t.Fatal(err)
	}
	linkFolderTo(t, r.safety, elsewhere)
	for _, who := range []actor{appActor, web} {
		if list, err := r.a.listRollbacksFor(who, "docs"); err != nil || len(list) != 0 {
			t.Errorf("safety folder a link, web %v: %+v, %v", who.Web, list, err)
		}
	}
	mp := filepath.Join(r.safety, "Docs", stamp, "rollback.json")
	if _, err := r.a.undoRollbackFor(appActor, mp); err == nil || !strings.Contains(err.Error(), "symbolic link or junction") {
		t.Errorf("undo through a link: %v", err)
	}
	if err := r.a.deleteRollbackCopiesFor(appActor, mp); err == nil || !strings.Contains(err.Error(), "symbolic link or junction") {
		t.Errorf("delete through a link: %v", err)
	}
	if _, err := os.Stat(planted); err != nil {
		t.Errorf("the record behind the link: %v", err)
	}
	folders := setFoldersOf(r.job)
	base := folders[0].Base
	plan := &rollbackPlan{job: r.job, snap: SetSnapshot{ID: "2026-12-19T22:00:00Z", Archives: []string{base + classicArchiveSuffix}},
		folders: folders, compares: map[string]CompareResult{base: {}}}
	noEmit := func(float64, string) {}
	if _, _, _, err := r.a.applyRollbackMoves(context.Background(), plan, rollbackReplace, false, noEmit, nil, nil); err == nil ||
		!strings.Contains(err.Error(), "symbolic link or junction") || !strings.Contains(err.Error(), "Nothing was changed") {
		t.Errorf("roll back through a link: %v", err)
	}
	if entries, _ := os.ReadDir(filepath.Join(elsewhere, "Docs")); len(entries) != 1 {
		t.Errorf("made behind the link: %d entries", len(entries))
	}

	// The same record where it belongs: listed.
	if err := os.Remove(r.safety); err != nil {
		t.Fatal(err)
	}
	plantRollbackRecord(t, r.safety, r.safety, stamp)
	for _, who := range []actor{appActor, web} {
		if list, err := r.a.listRollbacksFor(who, "docs"); err != nil || len(list) != 1 {
			t.Errorf("plain safety folder, web %v: %+v, %v", who.Web, list, err)
		}
	}
	// A record folder that is a link (to a record that names it): not
	// listed, not undone.
	other := "20261221-000000"
	plantRollbackRecord(t, elsewhere, r.safety, other)
	linkFolderTo(t, filepath.Join(r.safety, "Docs", other), filepath.Join(elsewhere, "Docs", other))
	for _, who := range []actor{appActor, web} {
		if list, err := r.a.listRollbacksFor(who, "docs"); err != nil || len(list) != 1 {
			t.Errorf("a record folder a link, web %v: %+v, %v", who.Web, list, err)
		}
	}
	if _, err := r.a.undoRollbackFor(appActor, filepath.Join(r.safety, "Docs", other, "rollback.json")); err == nil {
		t.Error("undo of a record folder that is a link")
	}

	// The place guard of a roll back leaves a file it refuses in place.
	data := r.job.BackupDirs[0]
	if err := os.WriteFile(filepath.Join(data, "a.txt"), []byte("now"), 0o600); err != nil {
		t.Fatal(err)
	}
	plan.compares = map[string]CompareResult{base: {Changed: []ChangedFile{{Snap: IndexEntry{Path: "a.txt"}}}}}
	place := func(p string) string {
		if filepath.Base(p) == "a.txt" {
			return "refused here"
		}
		return ""
	}
	m, _, runs, err := r.a.applyRollbackMoves(context.Background(), plan, rollbackReplace, false, noEmit, nil, place)
	if err != nil || len(m.Moved) != 0 || len(m.MoveFailed) != 1 || !strings.Contains(m.MoveFailed[0], "refused here") || len(runs) != 0 {
		t.Errorf("place guard: %+v, %d runs, %v", m, len(runs), err)
	}
	if _, err := os.Stat(filepath.Join(data, "a.txt")); err != nil {
		t.Errorf("the refused file: %v", err)
	}
}

// A roll back preview reads the set from the settings once (loadSetJobHook
// counts it), whether it goes on to compare or stops on the way; an unknown
// set is refused, from the page and the app alike.
func TestPreviewRollbackLoadsOnce(t *testing.T) {
	r := newWebRig(t)
	loads := 0
	loadSetJobHook = func(string) { loads++ }
	t.Cleanup(func() { loadSetJobHook = nil })
	for _, who := range []actor{appActor, webActor("mick")} {
		loads = 0
		if _, err := r.a.previewRollbackFor(who, "no-such-set", 1); err == nil {
			t.Errorf("web %v: unknown set previewed", who.Web)
		}
		if loads != 1 {
			t.Errorf("web %v: unknown set read %d times", who.Web, loads)
		}
		loads = 0
		_, _ = r.a.previewRollbackFor(who, r.job.ID, 1) // goes on to the server, which the rig has not
		if loads != 1 {
			t.Errorf("web %v: the set read %d times by a preview", who.Web, loads)
		}
	}
}

// The servers are walked from a web request (webKeyFileInUse, the settings
// for the page, the public list) while another adds and removes one: a copy
// read under pbsServersMu, so Go never sees the map read and written at once.
func TestServersWalkWhileChanged(t *testing.T) {
	deployTestDir(t)
	c := &Config{PBSServers: map[string]*PBSServer{}}
	a := &App{config: c}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 60; i++ {
			s := &PBSServer{ID: fmt.Sprintf("s%d", i%3), Name: "S", BaseURL: "https://pbs.example:8007",
				AuthID: "backup@pbs!t", Secret: "x", Datastore: "ds"}
			if err := c.AddPBSServer(s); err != nil {
				t.Errorf("add: %v", err)
				return
			}
			if err := c.DeletePBSServer(s.ID); err != nil {
				t.Errorf("delete: %v", err)
				return
			}
		}
	}()
	for walking := true; walking; {
		select {
		case <-done:
			walking = false
		default:
		}
		webKeyFileInUse(a, "x")
		_ = c.sanitized()
		_ = c.ListPBSServers()
		_, _ = c.GetPBSServer("s1")
		_ = publicServers(c)
	}
}
