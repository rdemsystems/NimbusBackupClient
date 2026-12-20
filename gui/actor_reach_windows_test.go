//go:build windows

package main

import (
	"errors"
	"io/fs"
	"os"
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
// without following), and a volume mounted in a folder or a part not there
// yet ends the walk.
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
	}
	dirs := map[string]bool{`C:\wr`: true, `D:\data`: true, `C:\wr\plain`: true}
	oldL, oldR, oldD, oldW := reachLstat, reachReadlink, reachDriveType, webShareLogin
	t.Cleanup(func() { reachLstat, reachReadlink, reachDriveType, webShareLogin = oldL, oldR, oldD, oldW })
	var looked []string
	reachLstat = func(p string) (os.FileInfo, error) {
		looked = append(looked, p)
		if strings.HasPrefix(p, `\\`) {
			t.Errorf("looked at %s on another computer", p)
		}
		if _, ok := links[p]; ok {
			return reachInfo{p, fs.ModeSymlink}, nil
		}
		if dirs[p] {
			return reachInfo{p, fs.ModeDir}, nil
		}
		return nil, os.ErrNotExist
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

	for _, p := range []string{`C:\wr\plain\x`, `C:\wr\new\folder`, `C:\wr\local\x`, `C:\wr\vol\x`, `\\nas\share\x`} {
		if err := checkWebReach(p); err != nil {
			t.Errorf("%s refused: %v", p, err)
		}
	}
	for p, why := range map[string]string{
		`C:\wr\toevil\x`:       "no network share login is saved for \\\\evil",
		`C:\wr\toevil`:         "no network share login is saved for \\\\evil",
		`C:\wr\local\deeper\x`: "no network share login is saved for \\\\evil2",
		`C:\wr\rel\x`:          "no network share login is saved for \\\\evil",
		`C:\wr\uncl\x`:         "no network share login is saved for \\\\evil",
		`C:\wr\loop\x`:         "more than",
		`C:\wr\toz\x`:          "a network drive",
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
