package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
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
}

// appActor is the app's own user: the app runs with that user's own rights,
// so nothing more is checked.
var appActor = actor{}

// webActor is the account signed in to the web page.
func webActor(account string) actor { return actor{Account: account, Web: true} }

// mayWrite checks that who may write at path. Only administrators sign in to
// the web page for now, and the service may write anywhere an administrator
// could, so a web request is only held to a full path of the plain form
// (checkWebPath): nothing is taken relative to the service's own folder,
// and no ".." climbs out of the folder that was chosen.
func (w actor) mayWrite(path string) error {
	if !w.Web {
		return nil
	}
	return checkWebPath(path)
}

// mayWriteSet checks that who may write where an undelete or a roll back of
// job writes: dest, or with dest "" the set's own folders. The set's folders
// come from the settings, not from the page, so for now (administrators
// only) only dest is checked.
func (w actor) mayWriteSet(job ScheduledJob, dest string) error {
	if dest != "" {
		return w.mayWrite(dest)
	}
	_ = job // a later stage checks the account's rights on each of setFoldersOf(job)
	return nil
}

// mayRead is mayWrite for reading (a folder listed in the folder browser).
func (w actor) mayRead(path string) error {
	if !w.Web {
		return nil
	}
	return checkWebPath(path)
}

// errWebPath is a path from the web page that is not a plain full path.
var errWebPath = errors.New("give a full path, such as " + webPathExample())

func webPathExample() string {
	if runtime.GOOS == "windows" {
		return `D:\Restore`
	}
	return "/srv/restore"
}

// checkWebPath accepts a full path (on Windows one on a drive) without a ".."
// part, a NUL or other control character, and on Windows without the \\?\
// and \\.\ device forms, a network share (\\server\share: the service would
// sign in to that server as Local System), or a ':' past the drive (an
// alternate data stream).
func checkWebPath(path string) error {
	if path == "" {
		return errors.New("the path is empty")
	}
	for _, r := range path {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("the path %q holds a control character", path)
		}
	}
	if !filepath.IsAbs(path) {
		return fmt.Errorf("%q is not a full path: %w", path, errWebPath)
	}
	if runtime.GOOS == "windows" {
		// Windows takes / and \ alike here, mixed too (/\?\, \/.\).
		back := strings.ReplaceAll(path, "/", `\`)
		if strings.HasPrefix(back, `\\?\`) || strings.HasPrefix(back, `\\.\`) {
			return fmt.Errorf("%q is a device path: %w", path, errWebPath)
		}
		// A share (\\server\share) would have the service, as Local System,
		// sign in to that server over the network: not from the web page.
		if strings.HasPrefix(back, `\\`) {
			return fmt.Errorf("%q is a network share; a network share cannot be used from the web page, give a folder on a drive of this computer, such as %s", path, webPathExample())
		}
		if strings.Contains(path[2:], ":") {
			return fmt.Errorf("%q holds a ':' after the drive: %w", path, errWebPath)
		}
	}
	for _, part := range strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." {
			return fmt.Errorf("%q holds a \"..\": %w", path, errWebPath)
		}
	}
	return nil
}
