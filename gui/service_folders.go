package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// The service's own folders are never written to from the web page: they
// hold its settings, its keys, its restore cache and its logs, and a file or
// link put there (a key file that is a link to another computer, say) would
// be read by the service as the computer itself. A restore, an undelete, a
// roll back and its undo, and New folder from the web page refuse them and
// everything below them, however the path is spelled: through a link or
// junction, a short (8.3) name, other capitals (actor.mayWrite, placeGuard).

// serviceOwnFolders are the service's own folders: its settings folder
// (C:\ProgramData\<brand> on Windows, /var/lib/<brand> on Linux and in a
// container, /Library/Application Support/<brand> on macOS) and its log
// folder (the same on Windows; /var/log/<brand>, /Library/Logs/<brand>),
// each also as the system gives it with its links followed.
func serviceOwnFolders() []string {
	var out []string
	add := func(d string) {
		if strings.TrimSpace(d) == "" {
			return
		}
		d = filepath.Clean(d)
		out = append(out, d)
		if r, err := finalPath(d); err == nil && r != d {
			out = append(out, filepath.Clean(r))
		}
	}
	if d, err := getConfigDir(); err == nil {
		add(d)
	}
	add(logDir)
	return out
}

// foldsCase: names that differ only in case are one name (Windows, macOS).
var foldsCase = runtime.GOOS == "windows" || runtime.GOOS == "darwin"

// withinFolder reports whether p is root or below it, both cleaned, without
// case where the system ignores it.
func withinFolder(p, root string) bool {
	p, root = filepath.Clean(p), filepath.Clean(root)
	if foldsCase {
		p, root = strings.ToLower(p), strings.ToLower(root)
	}
	if p == root {
		return true
	}
	if !strings.HasSuffix(root, string(filepath.Separator)) {
		root += string(filepath.Separator)
	}
	return strings.HasPrefix(p, root)
}

// plainPath is p without the \\?\ form a restore writes with
// (pbscommon.OSPath): \\?\C:\x is C:\x, \\?\UNC\server\share is
// \\server\share.
func plainPath(p string) string {
	if runtime.GOOS != "windows" {
		return p
	}
	up := strings.ToUpper(p)
	switch {
	case strings.HasPrefix(up, `\\?\UNC\`):
		return `\\` + p[len(`\\?\UNC\`):]
	case strings.HasPrefix(up, `\\?\`) && len(p) >= 7 && isASCIILetter(p[4]) && p[5] == ':':
		return p[4:]
	}
	return p
}

// resolvedPath is p as the system reaches it: the deepest part of it that is
// there, with its links and junctions followed, its short names made long
// and its capitals as they are on disk (finalPath), and the rest of p after
// it. It fails closed: an error when a part that is there cannot be
// followed, or when it cannot be told whether a part is there; the callers
// then refuse. A path none of which is there (a drive that is not) is p
// itself: with nothing on the way there is no link to follow. A path on a
// network share (\\server\share\...) is p itself too: the service's own
// folders are on this computer, a share is reached with its saved login only
// once the call holds it, and a link on a share is the server's (WEB.md,
// the link check's limits). os.Lstat and finalPath are given the same form
// of the path (the plain one, as os gives it to the system), so a part both
// find is the same part. From the web page it is only asked after the link
// check (checkWebReach, the link guard) has allowed the way, so no link to
// another computer is followed here.
func resolvedPath(p string) (string, error) {
	p = filepath.Clean(plainPath(p))
	if runtime.GOOS == "windows" && strings.HasPrefix(strings.ReplaceAll(p, "/", `\`), `\\`) {
		return p, nil
	}
	rest := ""
	for cur := p; ; {
		_, err := os.Lstat(cur)
		if err == nil {
			r, err := finalPath(cur)
			if err != nil {
				return "", fmt.Errorf("%s cannot be followed to the folder it leads to: %w", quotePath(cur), err)
			}
			if rest == "" {
				return filepath.Clean(r), nil
			}
			return filepath.Join(r, rest), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("%s cannot be looked at: %w", quotePath(cur), err)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p, nil
		}
		if rest == "" {
			rest = filepath.Base(cur)
		} else {
			rest = filepath.Join(filepath.Base(cur), rest)
		}
		cur = parent
	}
}

// serviceFolderHolding is the service's own folder among folders that p (as
// it is spelled, or resolved: resolvedPath) is or is in; "" when none.
func serviceFolderHolding(p, resolved string, folders []string) string {
	for _, f := range folders {
		if withinFolder(plainPath(p), f) || resolved != "" && withinFolder(resolved, f) {
			return f
		}
	}
	return ""
}

// keyFileStaysIn reports whether f, followed through its links and short
// names (resolvedPath), is still in dir as the system gives it. Call it after
// checkWebReach.
func keyFileStaysIn(f, dir string) bool {
	r, err := resolvedPath(f)
	if err != nil {
		return false
	}
	if withinFolder(r, dir) {
		return true
	}
	rd, err := resolvedPath(dir)
	return err == nil && withinFolder(r, rd)
}

// errServiceFolder is the refusal of a path in the service's own folder f.
func errServiceFolder(p, f string) error {
	return fmt.Errorf("%s is in the service's own folder %s, which is not written to from the web page: choose another folder", quotePath(p), f)
}

// checkServiceFolder refuses p when it is, or leads into, one of the
// service's own folders (serviceOwnFolders). Call it after checkWebReach.
func checkServiceFolder(p string) error {
	folders := serviceOwnFolders()
	if f := serviceFolderHolding(p, "", folders); f != "" {
		return errServiceFolder(p, f)
	}
	r, err := resolvedPath(p)
	if err != nil {
		return errUnresolved(p, err)
	}
	if f := serviceFolderHolding(p, r, folders); f != "" {
		return errServiceFolder(p, f)
	}
	return nil
}

// errUnresolved is the refusal of a path whose way could not be followed
// (resolvedPath): it is not written to from the web page, as it cannot be
// told where it leads.
func errUnresolved(p string, err error) error {
	return fmt.Errorf("%s is not written to from the web page, as it cannot be told where it leads: %w", quotePath(p), err)
}

// newServiceFolderGuard is the place guard of one restore, undelete or roll
// back from the web page (RestoreOptions.PlaceGuard): the place of each file,
// folder and link is refused when it is in one of the service's own folders,
// as it is spelled or as its folder leads now (resolvedPath), or when its
// folder cannot be followed. Nothing is kept between calls: the restore asks
// it when it first looks at an entry and again just before it creates the
// file and before it moves it into place, so a folder on the way swapped for
// a link during the run is seen at the next entry's write. The restore asks
// it after its link guard, so the folders on the way have been allowed before
// they are followed here.
func newServiceFolderGuard() func(fullPath string) string {
	folders := serviceOwnFolders()
	return func(fullPath string) string {
		p := filepath.Clean(plainPath(fullPath))
		if f := serviceFolderHolding(p, "", folders); f != "" {
			return errServiceFolder(fullPath, f).Error()
		}
		r, err := resolvedPath(filepath.Dir(p))
		if err != nil {
			return errUnresolved(fullPath, err).Error()
		}
		if f := serviceFolderHolding(p, filepath.Join(r, filepath.Base(p)), folders); f != "" {
			return errServiceFolder(fullPath, f).Error()
		}
		return ""
	}
}
