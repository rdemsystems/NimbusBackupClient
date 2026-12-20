//go:build !service

package main

import (
	"errors"
	"reflect"
	"strings"
	"testing"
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

// An account's mapped drives: found through its own SID, only drive letters
// pointing at a share, sorted; nothing when the account or its hive is not
// found, or the SID is anything but a SID.
func TestMappedDrivesFor(t *testing.T) {
	lookup := func(account string) (string, error) {
		switch account {
		case `CORP\alice`:
			return "S-1-5-21-1-2-3-1001", nil
		case "mallory":
			return `S-1-5-21-1\..\S-1-5-18`, nil
		}
		return "", errors.New("no such account")
	}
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
	got := mappedDrivesFor(`CORP\alice`, lookup, read)
	want := []mappedDrive{{"Y", `\\other\data`}, {"Z", `\\nas\share`}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if got := mappedDrivesFor("bob", lookup, read); got != nil {
		t.Errorf("unknown account: %+v", got)
	}
	if got := mappedDrivesFor("mallory", lookup, read); got != nil || len(readFor) != 1 {
		t.Errorf("a SID with a path in it was read: %+v, %q", got, readFor)
	}
	if got := mappedDrivesFor("", lookup, read); got != nil {
		t.Errorf("no account: %+v", got)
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
	oldL, oldR := lookupAccountSID, readNetworkDrives
	t.Cleanup(func() { lookupAccountSID, readNetworkDrives = oldL, oldR })
	lookupAccountSID = func(string) (string, error) { return "S-1-5-21-9", nil }
	readNetworkDrives = func(string) (map[string]string, error) {
		return map[string]string{"Z": `\\nas\share`, "Y": `\\other\data`}, nil
	}
	a := shareTestApp()
	got := a.sharePlaces("alice")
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
