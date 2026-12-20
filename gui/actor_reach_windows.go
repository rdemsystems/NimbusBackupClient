//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// maxReachHops bounds the links and junctions followed for one path.
const maxReachHops = 32

// errWebLink is a link to a share whose server has a saved login: the login
// serves the share's own path only. It is an errWebPath.
var errWebLink error = webLinkError{}

type webLinkError struct{}

func (webLinkError) Error() string {
	return `use the share's own path (\\server\share\folder), which the service opens with its saved login`
}

func (webLinkError) Is(target error) bool { return target == errWebPath }

// Stand-ins for tests: how a path's parts are looked at (without following
// a link: no network is reached) and where a link points.
var (
	reachLstat     = os.Lstat
	reachReadlink  = os.Readlink
	reachDriveType = driveTypeOf
)

// checkWebReach follows path through the symbolic links and junctions on
// its way (each part looked at without following it, so nothing is opened
// on another computer) and refuses one that leads to a network share or to
// a drive letter that is a network drive, as the service would reach that
// server as the computer itself: a share's saved login is used for the
// share's own path only. A folder on a share with a saved login, given by
// its own path, is not followed further (it is read with that login). Parts
// that do not exist yet end the walk: nothing is there to lead elsewhere.
func checkWebReach(path string) error {
	cur := filepath.Clean(path)
	for hop := 0; hop <= maxReachHops; hop++ {
		if err := checkReachStart(path, cur); err != nil || isShareOrVolume(cur) {
			return err
		}
		vol := filepath.VolumeName(cur)
		parts := strings.FieldsFunc(cur[len(vol):], func(r rune) bool { return r == '\\' || r == '/' })
		at := vol + `\`
		next := ""
		for i, part := range parts {
			at = filepath.Join(at, part)
			fi, err := reachLstat(at)
			if err != nil {
				return nil // not there (yet)
			}
			if fi.Mode()&os.ModeSymlink == 0 {
				continue // a folder or file (a reparse point of another kind is not followed)
			}
			target, err := reachReadlink(at)
			if err != nil {
				return fmt.Errorf("%s passes through %s, a link whose target cannot be read: %w", quotePath(path), at, errWebPath)
			}
			if !filepath.IsAbs(target) && !strings.HasPrefix(target, `\\`) {
				target = filepath.Join(filepath.Dir(at), target)
			}
			next = filepath.Join(append([]string{target}, parts[i+1:]...)...)
			break
		}
		if next == "" {
			return nil
		}
		cur = next
	}
	return fmt.Errorf("%s passes through more than %d links: %w", quotePath(path), maxReachHops, errWebPath)
}

// checkReachStart checks where a walk is: a network share (only with a
// saved login), a network drive (refused), or a folder on this computer.
func checkReachStart(path, cur string) error {
	back := strings.ReplaceAll(cur, "/", `\`)
	if strings.HasPrefix(strings.ToUpper(back), `\\?\UNC\`) {
		back = `\\` + back[len(`\\?\UNC\`):]
	}
	if strings.HasPrefix(back, `\\`) && !isVolumePath(back) {
		if server, _, ok := splitShare(back); ok {
			saved := false
			if webShareLogin != nil {
				_, saved = webShareLogin(server)
				saved = saved && validShareServer(server)
			}
			direct := cur == filepath.Clean(path)
			switch {
			case saved && direct:
				return nil
			case direct:
				return fmt.Errorf("%s is on a network share, and no network share login is saved for \\\\%s: %w", quotePath(path), server, errWebShare)
			case saved:
				// The share's login is used for a share's own path only:
				// through a link, Windows would reach it as the computer.
				return fmt.Errorf("%s leads through a link to %s: %w", quotePath(path), cur, errWebLink)
			}
			return fmt.Errorf("%s leads through a link to %s, and no network share login is saved for \\\\%s: %w", quotePath(path), cur, server, errWebShare)
		}
		return fmt.Errorf("%s leads through a link to %s, which is not a folder on this computer: %w", quotePath(path), cur, errWebPath)
	}
	if len(back) >= 2 && back[1] == ':' && reachDriveType(back[:2]) == windows.DRIVE_REMOTE {
		return fmt.Errorf("%s leads to %s, a network drive: use the share's own path (\\\\server\\share) with a saved network share login: %w", quotePath(path), back[:2], errWebShare)
	}
	return nil
}

// isShareOrVolume: a walk stops on a share (checked above) and on a volume
// path (\\?\Volume{...}\, a disk of this computer mounted in a folder).
func isShareOrVolume(cur string) bool {
	back := strings.ReplaceAll(cur, "/", `\`)
	return strings.HasPrefix(back, `\\`)
}

func isVolumePath(back string) bool {
	return strings.HasPrefix(strings.ToUpper(back), `\\?\VOLUME{`)
}

func driveTypeOf(drive string) uint32 {
	p, err := windows.UTF16PtrFromString(drive + `\`)
	if err != nil {
		return 0
	}
	return windows.GetDriveType(p)
}
