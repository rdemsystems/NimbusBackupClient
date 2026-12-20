//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"pbscommon"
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
// a link: no network is reached), whether one is a link (a symbolic link or
// a junction), and where a link points.
var (
	reachLstat     = os.Lstat
	reachIsLink    = pbscommon.IsLinkEntry
	reachReadlink  = os.Readlink
	reachDriveType = driveTypeOf
)

// checkWebReach follows path through the symbolic links and junctions on
// its way (each part looked at without following it, so nothing is opened
// on another computer) and refuses one that leads to a network share or to
// a drive letter that is a network drive, as the service would reach that
// server as the computer itself: a share's saved login is used for the
// share's own path only. A folder on a share with a saved login, given by
// its own path, is not followed further (it is read with that login). A
// disk mounted in a folder (\\?\Volume{...}\) is walked as any other. Parts
// that do not exist yet end the walk: nothing is there to lead elsewhere.
func checkWebReach(path string) error {
	cur := filepath.Clean(path)
	for hop := 0; hop <= maxReachHops; hop++ {
		if err := checkReachStart(path, cur); err != nil {
			return err
		}
		if strings.HasPrefix(cur, `\\`) && !isVolumePath(cur) {
			return nil // a saved share's own path (checkReachStart)
		}
		vol := filepath.VolumeName(cur)
		parts := strings.FieldsFunc(cur[len(vol):], func(r rune) bool { return r == '\\' || r == '/' })
		at := vol
		next := ""
		for i, part := range parts {
			at += `\` + part
			fi, err := reachLstat(at)
			if err != nil {
				return nil // not there (yet)
			}
			if !reachIsLink(at, fi) {
				continue // a folder or file
			}
			target, err := reachReadlink(at)
			if err != nil {
				return fmt.Errorf("%s passes through %s, a link whose target cannot be read: %w", quotePath(path), at, errWebPath)
			}
			target, err = reachTarget(at, target)
			if err != nil {
				return fmt.Errorf("%s passes through %s, %w", quotePath(path), at, err)
			}
			next = target
			if rest := parts[i+1:]; len(rest) > 0 {
				next = strings.TrimRight(target, `\`) + `\` + strings.Join(rest, `\`)
			}
			break
		}
		if next == "" {
			return nil
		}
		cur = next
	}
	return fmt.Errorf("%s passes through more than %d links: %w", quotePath(path), maxReachHops, errWebPath)
}

// reachTarget is the place the link at points to, as a path the walk goes
// on from: an NT path (\??\C:\x, \??\UNC\server\share) or a long one
// (\\?\C:\x, \\?\UNC\...) in its plain form, a rooted one (\Data) on the
// link's own drive, a relative one beside the link. A drive-relative one
// (D:x) depends on a current folder the service does not have: refused.
func reachTarget(at, target string) (string, error) {
	t := strings.ReplaceAll(target, "/", `\`)
	up := strings.ToUpper(t)
	if strings.HasPrefix(up, `\??\`) || strings.HasPrefix(up, `\\?\`) {
		rest := t[len(`\??\`):]
		switch {
		case strings.HasPrefix(strings.ToUpper(rest), `UNC\`):
			t = `\\` + rest[len(`UNC\`):]
		case len(rest) >= 2 && isASCIILetter(rest[0]) && rest[1] == ':':
			t = rest
		default:
			// A volume (\\?\Volume{...}\) is walked on; any other device
			// path (\\?\GLOBALROOT\...) is refused by checkReachStart.
			t = `\\?\` + rest
		}
	}
	switch {
	case strings.HasPrefix(t, `\\`):
		return t, nil // a share, a volume or another device path: checkReachStart decides
	case strings.HasPrefix(t, `\`):
		return filepath.Clean(filepath.VolumeName(at) + t), nil
	case len(t) >= 2 && t[1] == ':':
		if len(t) == 2 || t[2] != '\\' {
			return "", fmt.Errorf("a link to %s, relative to the current folder of drive %s, which the service does not have: %w", target, t[:2], errWebPath)
		}
		return filepath.Clean(t), nil
	}
	return filepath.Clean(filepath.Dir(at) + `\` + t), nil
}

// checkReachStart checks where a walk is: a network share (only with a
// saved login), a network drive (refused), another device path (refused),
// or a folder on this computer.
func checkReachStart(path, cur string) error {
	back := strings.ReplaceAll(cur, "/", `\`)
	if strings.HasPrefix(strings.ToUpper(back), `\\?\UNC\`) {
		back = `\\` + back[len(`\\?\UNC\`):]
	}
	if isVolumePath(back) {
		return nil // a disk of this computer mounted in a folder
	}
	if strings.HasPrefix(back, `\\?`) || strings.HasPrefix(back, `\\.\`) {
		return fmt.Errorf("%s leads through a link to %s, which is not a folder on this computer: %w", quotePath(path), cur, errWebPath)
	}
	if strings.HasPrefix(back, `\\`) {
		if server, _, ok := splitShare(back); ok {
			saved := false
			if login := webShareLoginNow(); login != nil {
				_, saved = login(server)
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

// webLinkGuard is the restore's link guard (RestoreOptions.LinkGuard) for
// the web page: a symbolic link or junction met in the place of a folder
// below the checked destination, or the place a restored link points to, is
// followed or looked at only where checkWebReach allows it ("");
// otherwise the reason.
func webLinkGuard(dir string) string {
	if up := strings.ToUpper(dir); strings.HasPrefix(up, `\\?\`) && len(dir) >= 7 && isASCIILetter(dir[4]) && dir[5] == ':' && dir[6] == '\\' {
		dir = dir[4:] // the long form of a drive path (pbscommon.OSPath)
	}
	if err := checkWebReach(dir); err != nil {
		return "nothing is written through it from the web page: " + err.Error()
	}
	return ""
}
