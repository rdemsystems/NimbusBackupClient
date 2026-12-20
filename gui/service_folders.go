package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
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
		if r, err := filepath.EvalSymlinks(d); err == nil && r != d {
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
// and its capitals as they are on disk (filepath.EvalSymlinks), and the rest
// of p after it. "" when not even the top is there. From the web page it is
// only asked after the link check (checkWebReach, the link guard) has
// allowed the way, so no link to another computer is followed here.
func resolvedPath(p string) string {
	p = filepath.Clean(plainPath(p))
	rest := ""
	for cur := p; ; {
		if _, err := os.Lstat(cur); err == nil {
			r, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return ""
			}
			if rest == "" {
				return filepath.Clean(r)
			}
			return filepath.Join(r, rest)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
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
	r := resolvedPath(f)
	if r == "" {
		return false
	}
	for _, d := range []string{dir, resolvedPath(dir)} {
		if d != "" && withinFolder(r, d) {
			return true
		}
	}
	return false
}

// errServiceFolder is the refusal of a path in the service's own folder f.
func errServiceFolder(p, f string) error {
	return fmt.Errorf("%s is in the service's own folder %s, which is not written to from the web page: choose another folder", quotePath(p), f)
}

// checkServiceFolder refuses p when it is, or leads into, one of the
// service's own folders (serviceOwnFolders). Call it after checkWebReach.
func checkServiceFolder(p string) error {
	folders := serviceOwnFolders()
	if f := serviceFolderHolding(p, resolvedPath(p), folders); f != "" {
		return errServiceFolder(p, f)
	}
	return nil
}

// newServiceFolderGuard is the place guard of one restore, undelete or roll
// back from the web page (RestoreOptions.PlaceGuard): the place of each file,
// folder and link is refused when it is in one of the service's own folders,
// as it is spelled or as its folder leads (resolvedPath, kept per folder).
// The restore asks it after its link guard, so the folders on the way have
// been allowed before they are followed here.
func newServiceFolderGuard() func(fullPath string) string {
	folders := serviceOwnFolders()
	var mu sync.Mutex
	resolved := map[string]string{}
	return func(fullPath string) string {
		p := filepath.Clean(plainPath(fullPath))
		if f := serviceFolderHolding(p, "", folders); f != "" {
			return errServiceFolder(fullPath, f).Error()
		}
		dir := filepath.Dir(p)
		mu.Lock()
		r, ok := resolved[dir]
		if !ok {
			r = resolvedPath(dir)
			if len(resolved) >= 4096 {
				resolved = map[string]string{}
			}
			resolved[dir] = r
		}
		mu.Unlock()
		if r != "" {
			if f := serviceFolderHolding(p, filepath.Join(r, filepath.Base(p)), folders); f != "" {
				return errServiceFolder(fullPath, f).Error()
			}
		}
		return ""
	}
}
