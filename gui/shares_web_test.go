//go:build !service

package main

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func shareTestApp() *App {
	return &App{config: &Config{PBSServers: map[string]*PBSServer{}, ShareLogins: map[string]*ShareLogin{
		"nas": {Server: "NAS", Username: "backup", Password: "right"},
		"old": {Server: "old", Username: "u", Password: "stale"},
	}}}
}

// A restore's or a listing's shares are connected with the saved login only,
// let go after, and a login that fails ends it with the reason, letting go of
// what was already held.
func TestHoldShares(t *testing.T) {
	f := useFakeShares(t, "right")
	a := shareTestApp()

	release, err := a.holdShares(`\\nas\share\a`, `\\NAS\share\b`, `\\other\share\x`, `C:\x`, "/srv/x")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.connects, []string{`\\nas\share as backup`}) {
		t.Errorf("connects %q (a server with no login must not be connected to)", f.connects)
	}
	release()
	if f.connected[`\\nas\share`] || len(f.disconnects) != 1 {
		t.Errorf("not let go: %v %q", f.connected, f.disconnects)
	}

	_, err = a.holdShares(`\\nas\s1\a`, `\\old\s\b`)
	if err == nil || !strings.Contains(err.Error(), `cannot connect to \\old\s as u`) {
		t.Errorf("a failing login: %v", err)
	}
	if f.connected[`\\nas\s1`] {
		t.Error("the share held before the failing one was not let go")
	}

	// Only the service connects with a saved login.
	useShareLogins = false
	n := len(f.connects)
	release, err = a.holdShares(`\\nas\share\a`)
	release()
	if err != nil || len(f.connects) != n {
		t.Errorf("outside the service: %v, connects %q", err, f.connects)
	}
}

// The saved login is found by server as written, capitals aside, never by
// another spelling.
func TestSavedShareLogin(t *testing.T) {
	useFakeShares(t, "right")
	a := shareTestApp()
	for _, s := range []string{"nas", "NAS", "Nas"} {
		if l := a.savedShareLogin(s); l == nil || l.Username != "backup" {
			t.Errorf("%q: %v", s, l)
		}
	}
	for _, s := range []string{"nas.lan", "192.168.0.5", "nas2", "", "nas."} {
		if l := a.savedShareLogin(s); l != nil {
			t.Errorf("%q matched %v", s, l)
		}
	}
	if u, ok := a.shareLoginUser("nas"); !ok || u != "backup" {
		t.Errorf("shareLoginUser %q %v", u, ok)
	}
	if root, user := a.shareOf(`\\nas\share\x`); root != `\\nas\share` || user != "backup" {
		t.Errorf("shareOf %q %q", root, user)
	}
	if root, _ := a.shareOf(`C:\x`); root != "" {
		t.Errorf("shareOf a drive: %q", root)
	}
}

// From the web page a share whose server has no saved login is reported as
// needing one, and is never tried.
func TestCheckShareAccessWeb(t *testing.T) {
	strictHome(t)
	f := useFakeShares(t, "right")
	tried := 0
	open := shareOpenable
	shareOpenable = func(p string) error { tried++; return open(p) }
	a := shareTestApp()
	res, err := a.checkShareAccessFor(webActor("admin"), []string{`\\evil\share\x`, `\\nas\share\a`})
	if err != nil || len(res) != 2 {
		t.Fatalf("%+v %v", res, err)
	}
	if r := res[0]; r.Server != "evil" || !r.NeedLogin || r.OK || !strings.Contains(r.Error, "no network share login is saved") {
		t.Errorf("unsaved server: %+v", r)
	}
	if r := res[1]; !r.OK || !r.HasLogin {
		t.Errorf("saved server: %+v", r)
	}
	for _, c := range f.connects {
		if strings.Contains(c, "evil") {
			t.Errorf("connected to the unsaved server: %q", f.connects)
		}
	}
	if tried != 1 {
		t.Errorf("tried %d paths, want only the saved server's", tried)
	}
}

// Listing a server's shares needs its saved login; without one nothing is
// connected.
func TestListServerSharesNeedsLogin(t *testing.T) {
	f := useFakeShares(t, "right")
	a := shareTestApp()
	if _, err := a.listServerShares("evil"); !errors.Is(err, errWebShare) {
		t.Errorf("unsaved server: %v", err)
	}
	if len(f.connects) != 0 {
		t.Errorf("connected: %q", f.connects)
	}
}

// shareIOError words a failure only on a share, and leaves the rest alone.
func TestShareIOErrorLeavesOthers(t *testing.T) {
	e := errors.New("boom")
	if got := shareIOError(`C:\x`, e); got != e {
		t.Errorf("a local path: %v", got)
	}
	if got := shareIOError(`\\nas\share\x`, nil); got != nil {
		t.Errorf("nil: %v", got)
	}
	if got := shareIOError(`\\nas\share\x`, e); !errors.Is(got, e) {
		t.Errorf("unwrapped: %v", got)
	}
}

// An account's mapped drives: read by the SID of its sign-in, only drive
// letters pointing at a share, sorted; nothing without a SID, when its hive
// is not loaded, or for anything but a SID.
func TestMappedDrivesFor(t *testing.T) {
	var readFor []string
	read := func(sid string) (map[string]string, error) {
		readFor = append(readFor, sid)
		if sid != "S-1-5-21-1-2-3-1001" {
			return nil, errors.New("hive not loaded")
		}
		return map[string]string{
			"Z": `\\nas\share\`, "y": `\\other\data`, "X": `C:\local`, "AB": `\\nas\x`, "W": `\\?\UNC\nas\s`, "V": "",
		}, nil
	}
	got := mappedDrivesFor("S-1-5-21-1-2-3-1001", read)
	want := []mappedDrive{{"Y", `\\other\data`}, {"Z", `\\nas\share`}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if got := mappedDrivesFor("S-1-5-21-1-2-3-1002", read); got != nil {
		t.Errorf("hive not loaded: %+v", got)
	}
	n := len(readFor)
	for _, bad := range []string{`S-1-5-21-1\..\S-1-5-18`, "", "alice", `CORP\alice`} {
		if got := mappedDrivesFor(bad, read); got != nil {
			t.Errorf("%q: %+v", bad, got)
		}
	}
	if len(readFor) != n {
		t.Errorf("read for something not a SID: %q", readFor[n:])
	}
	for sid, ok := range map[string]bool{"S-1-5-21-1-2-3-1001": true, "S-1-5-18": true, "S-1-5-21-1\\x": false, "s-1-5": false, "": false, "S-1-": true} {
		if validUserSID(sid) != ok {
			t.Errorf("validUserSID(%q) != %v", sid, ok)
		}
	}
}

// The service's own registry's mapped drives (listRoots) are not offered to
// the web page's user.
func TestWithoutMappedDriveRoots(t *testing.T) {
	roots := []DirEntry{{Name: "C:", Path: `C:\`}, {Name: `Z: (\\nas\s)`, Path: `\\nas\s`}, {Name: "/", Path: "/"}}
	got := withoutMappedDriveRoots(roots)
	if len(got) != 2 || got[0].Path != `C:\` || got[1].Path != "/" || len(roots) != 3 {
		t.Errorf("got %+v (roots %+v)", got, roots)
	}
}

// The web page's places: the saved servers and the account's own mapped
// drives, a drive whose server has no login marked so the browser offers to
// save one.
func TestSharePlaces(t *testing.T) {
	useFakeShares(t, "right")
	oldR := readNetworkDrives
	t.Cleanup(func() { readNetworkDrives = oldR })
	var readFor []string
	readNetworkDrives = func(sid string) (map[string]string, error) {
		readFor = append(readFor, sid)
		return map[string]string{"Z": `\\nas\share`, "Y": `\\other\data`}, nil
	}
	a := shareTestApp()
	// A sign-in without a SID (a directory sign-in): no mapped drives.
	for _, e := range a.sharePlaces(webActor("alice")) {
		if strings.HasSuffix(e.Name, ")") && strings.Contains(e.Name, ": (") {
			t.Errorf("a mapped drive without a SID: %+v", e)
		}
	}
	if len(readFor) != 0 {
		t.Errorf("read without a SID: %q", readFor)
	}
	who := webActor("alice")
	who.SID = "S-1-5-21-9"
	got := a.sharePlaces(who)
	if !reflect.DeepEqual(readFor, []string{"S-1-5-21-9"}) {
		t.Errorf("read for %q", readFor)
	}
	var names, need []string
	for _, e := range got {
		names = append(names, e.Name+" -> "+e.Path)
		need = append(need, e.NeedLogin)
	}
	wantNames := []string{
		`\\NAS (network share login: backup) -> \\NAS`, `\\old (network share login: u) -> \\old`,
		`Y: (\\other\data) -> \\other\data`, `Z: (\\nas\share) -> \\nas\share`,
	}
	if !reflect.DeepEqual(names[:4], wantNames) {
		t.Errorf("places %q", names)
	}
	if !reflect.DeepEqual(need[:4], []string{"", "", "other", ""}) {
		t.Errorf("need login %q", need)
	}
}

// The saved logins change (copy on write) while others read them: no
// concurrent map access (run with -race).
func TestShareLoginsConcurrent(t *testing.T) {
	strictHome(t)
	useFakeShares(t, "right")
	a := shareTestApp()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 200; i++ {
			_ = a.SetShareLogin("nas", "backup", "right", "")
			_ = a.DeleteShareLogin("old")
			_ = a.SetShareLogin("old", "u", "right", "")
		}
	}()
	for i := 0; i < 2000; i++ {
		_ = a.savedShareLogin("nas")
		_ = a.ListShareLogins()
		_, _ = a.shareLoginUser("old")
	}
	<-done
}

// Server names: ASCII only, compared without Unicode folding.
func TestShareServerASCII(t *testing.T) {
	useFakeShares(t, "right")
	a := shareTestApp()
	for _, s := range []string{"nas", "NAS", "nas-1.lan", "192.168.0.5", "file_srv"} {
		if !validShareServer(s) {
			t.Errorf("%q refused", s)
		}
	}
	for _, s := range []string{"", ".", "..", "n\u212as", "nas server", "nas:445", "[fe80::1]", "na\u00dfs", "n/as"} {
		if validShareServer(s) {
			t.Errorf("%q accepted", s)
		}
	}
	// KELVIN SIGN folds to k with Unicode rules; never here.
	a.config.ShareLogins["kas"] = &ShareLogin{Server: "kas", Username: "u", Password: "p"}
	if a.savedShareLogin("\u212aas") != nil || shareKey("\u212aAS") == "kas" {
		t.Error("a Kelvin sign matched k")
	}
	if err := a.SetShareLogin("n\u00e4s", "u", "p", ""); err == nil {
		t.Error("a non-ASCII server name was saved")
	}
}

// A slow server holds up only those waiting for its share: another share
// connects and lets go meanwhile, and a wait ends with its context (Stop);
// the connection made after is let go.
func TestShareConnectSlowServer(t *testing.T) {
	f := useFakeShares(t, "right")
	slow := make(chan struct{})
	var mu sync.Mutex
	connect := shareConnect
	shareConnect = func(root, user, pass string) error {
		if strings.Contains(root, "slow") {
			<-slow
		}
		mu.Lock()
		defer mu.Unlock()
		return connect(root, user, pass)
	}
	disconnect := shareDisconnect
	shareDisconnect = func(root string) {
		mu.Lock()
		defer mu.Unlock()
		disconnect(root)
	}
	login := &ShareLogin{Server: "x", Username: "u", Password: "right"}
	ctx, cancel := context.WithCancel(context.Background())
	waited := make(chan error, 1)
	go func() { waited <- acquireShare(ctx, `\\slow\s`, login, false) }()
	time.Sleep(20 * time.Millisecond)
	fast := make(chan error, 1)
	go func() {
		err := acquireShare(context.Background(), `\\fast\s`, login, false)
		if err == nil {
			releaseShare(`\\fast\s`)
		}
		fast <- err
	}()
	select {
	case err := <-fast:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a share of another server waited for the slow one")
	}
	cancel()
	select {
	case err := <-waited:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("the wait ended with %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not end the wait")
	}
	close(slow)
	deadline := time.Now().Add(2 * time.Second)
	for shareUsers(`\\slow\s`) != 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if shareUsers(`\\slow\s`) != 0 || f.connected[`\\slow\s`] {
		t.Errorf("the connection made after Stop was kept: users %d", shareUsers(`\\slow\s`))
	}
}

// A connection refused because the session is connected to the server under
// another user name drops the server's connections only when no share of that
// server is in use here (a share listing's IPC$ included).
func TestShareConflictKeepsServerInUse(t *testing.T) {
	useFakeShares(t, "right")
	oldConflict, oldDrop := shareConflict, shareDropServer
	t.Cleanup(func() { shareConflict, shareDropServer = oldConflict, oldDrop })
	conflictErr := errors.New("conflict")
	shareConflict = func(err error) bool { return errors.Is(err, conflictErr) }
	var dropped []string
	shareDropServer = func(root string) { dropped = append(dropped, root) }
	connect := shareConnect
	conflictOnce := true
	shareConnect = func(root, user, pass string) error {
		if strings.HasSuffix(root, `\s2`) && conflictOnce {
			return conflictErr
		}
		return connect(root, user, pass)
	}
	login := &ShareLogin{Server: "nas", Username: "u", Password: "right"}
	if err := acquireShare(context.Background(), `\\nas\IPC$`, login, false); err != nil {
		t.Fatal(err)
	}
	err := acquireShare(context.Background(), `\\nas\s2`, login, false)
	if err == nil || !strings.Contains(err.Error(), "in use under another user name") || len(dropped) != 0 {
		t.Errorf("with IPC$ in use: %v, dropped %q", err, dropped)
	}
	releaseShare(`\\nas\IPC$`)
	conflictOnce = true
	connect2 := shareConnect
	shareConnect = func(root, user, pass string) error {
		err := connect2(root, user, pass)
		conflictOnce = false
		return err
	}
	if err := acquireShare(context.Background(), `\\nas\s2`, login, false); err != nil {
		t.Errorf("nothing in use: %v", err)
	}
	if len(dropped) != 1 {
		t.Errorf("dropped %q", dropped)
	}
	releaseShare(`\\nas\s2`)
}

// While a server's connections are dropped for another user name, a share of
// that server asked for meanwhile waits, and is connected after the drop
// (which would otherwise cut it off).
func TestShareDropMakesOthersWait(t *testing.T) {
	f := useFakeShares(t, "right")
	oldConflict, oldDrop := shareConflict, shareDropServer
	t.Cleanup(func() { shareConflict, shareDropServer = oldConflict, oldDrop })
	conflictErr := errors.New("conflict")
	shareConflict = func(err error) bool { return errors.Is(err, conflictErr) }
	var mu sync.Mutex
	var order []string
	note := func(s string) { mu.Lock(); order = append(order, s); mu.Unlock() }
	inDrop, letDrop := make(chan struct{}), make(chan struct{})
	shareDropServer = func(root string) {
		close(inDrop)
		<-letDrop
		note("drop")
	}
	connect := shareConnect
	first := true
	shareConnect = func(root, user, pass string) error {
		mu.Lock()
		conflict := first && strings.HasSuffix(root, `\s1`)
		first = first && !conflict
		mu.Unlock()
		if conflict {
			return conflictErr
		}
		note("connect " + root)
		mu.Lock()
		defer mu.Unlock()
		return connect(root, user, pass)
	}
	login := &ShareLogin{Server: "nas", Username: "u", Password: "right"}
	done1 := make(chan error, 1)
	go func() { done1 <- acquireShare(context.Background(), `\\nas\s1`, login, false) }()
	<-inDrop
	done2 := make(chan error, 1)
	go func() { done2 <- acquireShare(context.Background(), `\\nas\s3`, login, false) }()
	select {
	case err := <-done2:
		t.Fatalf("a share of the server was connected during the drop: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(letDrop)
	if err := <-done1; err != nil {
		t.Fatal(err)
	}
	if err := <-done2; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := strings.Join(order, ",")
	mu.Unlock()
	if !strings.HasPrefix(got, "drop,") || !strings.Contains(got, `connect \\nas\s3`) {
		t.Errorf("order %s", got)
	}
	_ = f
	releaseShare(`\\nas\s1`)
	releaseShare(`\\nas\s3`)
}
