//go:build windows

package main

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

type reachInfo struct {
	name string
	mode fs.FileMode
}

func (r reachInfo) Name() string       { return r.name }
func (r reachInfo) Size() int64        { return 0 }
func (r reachInfo) Mode() fs.FileMode  { return r.mode }
func (r reachInfo) ModTime() time.Time { return time.Time{} }
func (r reachInfo) IsDir() bool        { return r.mode.IsDir() }
func (r reachInfo) Sys() any           { return nil }

// A path on this computer that leads through a link or a junction to a
// network share is refused (with or without a saved login, which serves
// the share's own path only); nothing is opened on the way (looked at
// without following). A volume mounted in a folder is walked on; a part not
// there yet ends the walk.
func TestCheckWebReach(t *testing.T) {
	links := map[string]string{
		`C:\wr\toevil`:   `\\evil\share`,
		`C:\wr\tonas`:    `\\nas\share\sub`,
		`C:\wr\local`:    `D:\data`,
		`D:\data\deeper`: `\\evil2\s`,
		`C:\wr\loop`:     `C:\wr\loop`,
		`C:\wr\rel`:      `..\wr\toevil`,
		`C:\wr\vol`:      `\\?\Volume{1234}\`,
		`C:\wr\uncl`:     `\\?\UNC\evil\s`,
		`C:\wr\toz`:      `Z:\x`,
		// A junction (Go gives it no ModeSymlink) to a folder holding a link.
		`C:\wr\junc`: `\??\C:\l`,
		`C:\l`:       `\\evil\s`,
		// A rooted target is on the link's own drive.
		`C:\wr\rooted`: `\nasdir`,
		`C:\nasdir`:    `\\evil3\s`,
		`C:\wr\drel`:   `D:foo`,
		// Below a volume mounted in a folder.
		`C:\wr\vol2`:                `\??\Volume{1234}\`,
		`\\?\Volume{1234}\inner`:    `\\evil4\s`,
		`C:\wr\ntunc`:               `\??\UNC\evil5\s`,
		`C:\wr\globalroot`:          `\??\GLOBALROOT\Device\Mup\evil6\s`,
		`\\?\Volume{1234}\toplain`:  `\??\C:\wr\plain`,
		`\\?\Volume{1234}\back2vol`: `\\?\Volume{1234}\inner`,
	}
	junctions := map[string]bool{`C:\wr\junc`: true, `C:\wr\vol2`: true}
	dirs := map[string]bool{`C:\wr`: true, `D:\data`: true, `C:\wr\plain`: true}
	oldL, oldI, oldR, oldD, oldW := reachLstat, reachIsLink, reachReadlink, reachDriveType, webShareLogin
	t.Cleanup(func() {
		reachLstat, reachIsLink, reachReadlink, reachDriveType, webShareLogin = oldL, oldI, oldR, oldD, oldW
	})
	var looked []string
	reachLstat = func(p string) (os.FileInfo, error) {
		looked = append(looked, p)
		if strings.HasPrefix(p, `\\`) && !isVolumePath(p) {
			t.Errorf("looked at %s on another computer", p)
		}
		if _, ok := links[p]; ok {
			if junctions[p] {
				return reachInfo{p, fs.ModeIrregular}, nil
			}
			return reachInfo{p, fs.ModeSymlink}, nil
		}
		if dirs[p] {
			return reachInfo{p, fs.ModeDir}, nil
		}
		return nil, os.ErrNotExist
	}
	reachIsLink = func(p string, fi os.FileInfo) bool {
		_, ok := links[p]
		return ok && fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0
	}
	reachReadlink = func(p string) (string, error) {
		if l, ok := links[p]; ok {
			return l, nil
		}
		return "", errors.New("not a link")
	}
	reachDriveType = func(d string) uint32 {
		if strings.EqualFold(d, "Z:") {
			return windows.DRIVE_REMOTE
		}
		return windows.DRIVE_FIXED
	}
	webShareLogin = func(server string) (string, bool) { return "u", shareKey(server) == "nas" }

	for _, p := range []string{`C:\wr\plain\x`, `C:\wr\new\folder`, `C:\wr\local\x`, `C:\wr\vol\x`, `C:\wr\vol2\toplain\x`, `\\nas\share\x`} {
		if err := checkWebReach(p); err != nil {
			t.Errorf("%s refused: %v", p, err)
		}
	}
	for p, why := range map[string]string{
		`C:\wr\toevil\x`:        "no network share login is saved for \\\\evil",
		`C:\wr\toevil`:          "no network share login is saved for \\\\evil",
		`C:\wr\local\deeper\x`:  "no network share login is saved for \\\\evil2",
		`C:\wr\rel\x`:           "no network share login is saved for \\\\evil",
		`C:\wr\uncl\x`:          "no network share login is saved for \\\\evil",
		`C:\wr\loop\x`:          "more than",
		`C:\wr\toz\x`:           "a network drive",
		`C:\wr\junc\x`:          "no network share login is saved for \\\\evil",
		`C:\wr\rooted\x`:        "no network share login is saved for \\\\evil3",
		`C:\wr\drel\x`:          "relative to the current folder of drive D:",
		`C:\wr\vol2\inner\x`:    "no network share login is saved for \\\\evil4",
		`C:\wr\vol2\back2vol\x`: "no network share login is saved for \\\\evil4",
		`C:\wr\ntunc\x`:         "no network share login is saved for \\\\evil5",
		`C:\wr\globalroot\x`:    "not a folder on this computer",
		// A saved share's login is for its own path only: through a link
		// Windows would reach it as the computer.
		`C:\wr\tonas\a`: "use the share's own path",
		`Z:\x`:          "a network drive",
	} {
		err := checkWebReach(p)
		if err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v (want %q)", p, err, why)
		}
	}
	if err := checkWebReach(`C:\wr\tonas\a`); !errors.Is(err, errWebPath) || errors.Is(err, errWebShare) {
		t.Errorf("a link to a saved share: %v (want a path error, not a missing login)", err)
	}
	if len(looked) == 0 {
		t.Error("nothing looked at")
	}
}

// makeTestLink makes a symbolic link to target without looking at target
// (os.Symlink looks, which for a share would reach the network).
func makeTestLink(t *testing.T, link, target string, dir bool) {
	t.Helper()
	flags := uint32(0x2) // SYMBOLIC_LINK_FLAG_ALLOW_UNPRIVILEGED_CREATE
	if dir {
		flags |= windows.SYMBOLIC_LINK_FLAG_DIRECTORY
	}
	l, _ := windows.UTF16PtrFromString(link)
	tg, _ := windows.UTF16PtrFromString(target)
	if err := windows.CreateSymbolicLink(l, tg, flags); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
}

func makeTestJunction(t *testing.T, link, target string) {
	t.Helper()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Skipf("no junction made: %v %s", err, out)
	}
}

// On the disk: a junction (no ModeSymlink from Go's Lstat) to a folder that
// holds a link to a share, and a link with a rooted target, are followed and
// refused without reaching the network.
func TestCheckWebReachOnDisk(t *testing.T) {
	oldW := webShareLogin
	t.Cleanup(func() { webShareLogin = oldW })
	webShareLogin = func(string) (string, bool) { return "", false }
	base := t.TempDir()
	inner := filepath.Join(base, "inner")
	if err := os.Mkdir(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	makeTestLink(t, filepath.Join(inner, "tonas"), `\\wr-no-such-host.invalid\share`, true)
	makeTestJunction(t, filepath.Join(base, "junc"), inner)
	rooted := filepath.Join(base, "rooted")
	makeTestLink(t, rooted, base[len(filepath.VolumeName(base)):]+`\inner`, true)
	for _, p := range []string{filepath.Join(base, "junc", "tonas", "x"), filepath.Join(base, "rooted", "tonas", "x")} {
		start := time.Now()
		err := checkWebReach(p)
		if !errors.Is(err, errWebShare) || !strings.Contains(err.Error(), "wr-no-such-host.invalid") {
			t.Errorf("%s: %v", p, err)
		}
		if d := time.Since(start); d > time.Second {
			t.Errorf("%s took %v: the network was reached", p, d)
		}
	}
	if err := checkWebReach(filepath.Join(base, "junc", "plain")); err != nil {
		t.Errorf("a junction to a folder here: %v", err)
	}
	// The restore's guard, also given the long form of the path.
	for _, p := range []string{filepath.Join(base, "junc", "tonas"), `\\?\` + filepath.Join(base, "rooted", "tonas")} {
		if why := webLinkGuard(p); !strings.Contains(why, "wr-no-such-host.invalid") {
			t.Errorf("guard %s: %q", p, why)
		}
	}
	if why := webLinkGuard(filepath.Join(base, "junc")); why != "" {
		t.Errorf("guard on a junction to a folder here: %q", why)
	}
}

// A failure of an in-place restore to several folders is put on the share it
// is about, never on another.
func TestRestoreTargetsIOError(t *testing.T) {
	full := func(p string) error { return &os.PathError{Op: "write", Path: p, Err: windows.ERROR_DISK_FULL} }
	two := restoreTargets{roots: []string{`C:\local`, `\\nas\s\x`, `\\nas2\t`}}
	if err := two.ioError(full(`\\nas2\t\f.txt`)); !strings.Contains(err.Error(), `(\\nas2\t)`) {
		t.Errorf("named second share: %v", err)
	}
	if err := two.ioError(full(`\\NAS\s\x\f.txt`)); !strings.Contains(err.Error(), `(\\nas\s)`) {
		t.Errorf("named first share: %v", err)
	}
	if err := two.ioError(full(`C:\local\f.txt`)); strings.Contains(err.Error(), "network share") {
		t.Errorf("a local failure put on a share: %v", err)
	}
	one := restoreTargets{roots: []string{`C:\local`, `\\nas\s\x`}}
	if err := one.ioError(windows.ERROR_DISK_FULL); !strings.Contains(err.Error(), `(\\nas\s)`) {
		t.Errorf("the only share: %v", err)
	}
	if one.ioError(nil) != nil {
		t.Error("nil")
	}
}

// The folder browser lists a link or junction to another computer from the
// web page without looking through it; one to a folder here as that folder.
func TestWebListingOfLinks(t *testing.T) {
	oldW := webShareLogin
	t.Cleanup(func() { webShareLogin = oldW })
	webShareLogin = func(string) (string, bool) { return "", false }
	dir, here := t.TempDir(), t.TempDir()
	makeTestLink(t, filepath.Join(dir, "tonas"), `\\wr-no-such-host.invalid\share`, true)
	makeTestLink(t, filepath.Join(dir, "tonasfile"), `\\wr-no-such-host.invalid\share\f.txt`, false)
	makeTestJunction(t, filepath.Join(dir, "junc"), here)
	start := time.Now()
	list, err := (&App{}).listDirectoryFor(webActor("admin"), dir)
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("listing took %v: the network was reached", d)
	}
	got := map[string]DirEntry{}
	for _, e := range list {
		got[e.Name] = e
	}
	for _, n := range []string{"tonas", "tonasfile"} {
		if e, ok := got[n]; !ok || !e.IsDir || e.Note == "" {
			t.Errorf("%s: %+v", n, e)
		}
	}
	if e, ok := got["junc"]; !ok || !e.IsDir || e.Note != "" {
		t.Errorf("junc: %+v", e)
	}
	if _, err := (&App{}).listDirectoryFor(webActor("admin"), filepath.Join(dir, "tonas")); !errors.Is(err, errWebShare) {
		t.Errorf("opening the link to another computer: %v", err)
	}
}
