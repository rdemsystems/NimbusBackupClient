package main

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"pbscommon"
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
// the link check's limits); but a share of this very computer (localhost, its
// own names and addresses) and an administrative share (C$, ADMIN$) lead
// back to its own drives and are refused (ownShare). os.Lstat and finalPath
// are given the same form of the path, the one a restore writes with
// (pbscommon.APIPath: the \\?\ form for a name ending in a dot or a space,
// which a plain path loses, and for a long path), so a part both find is the
// part the write reaches (resolvedPathAs for another form). From the web
// page it is only asked after the link check (checkWebReach, the link guard)
// has allowed the way, so no link to another computer is followed here.
func resolvedPath(p string) (string, error) { return resolvedPathAs(p, pbscommon.APIPath) }

// plainForm is the path as typed, which Windows tidies (a dot or a space at
// the end of a name dropped): the form a write that does not use the \\?\
// form reaches.
func plainForm(p string) string { return p }

// resolvedPathAs is resolvedPath with the path handed to the system in the
// form form gives (pbscommon.APIPath, or plainForm).
func resolvedPathAs(p string, form func(string) string) (string, error) {
	p = filepath.Clean(plainPath(p))
	if runtime.GOOS == "windows" && strings.HasPrefix(strings.ReplaceAll(p, "/", `\`), `\\`) {
		if err := ownShare(p); err != nil {
			return "", err
		}
		return p, nil
	}
	rest := ""
	for cur := p; ; {
		_, err := os.Lstat(form(cur))
		if err == nil {
			r, err := finalPath(form(cur))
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

// ownShare refuses a network share path p (\\server\share\...) that leads
// back to this computer's own drives: an administrative share (C$, ADMIN$,
// any name ending in $), or a share of this computer reached by name or
// address (localhost, 127.0.0.1, ::1 and its IPv6 literal name, the
// computer's own name and the addresses of its network cards). The service
// folder check would otherwise not see C:\ProgramData through
// \\localhost\C$\ProgramData. Nothing is connected to.
func ownShare(p string) error {
	back := strings.TrimPrefix(strings.ReplaceAll(p, "/", `\`), `\\`)
	parts := strings.SplitN(back, `\`, 3)
	server := strings.TrimSuffix(strings.ToLower(parts[0]), ".")
	share := ""
	if len(parts) > 1 {
		share = parts[1]
	}
	if strings.HasSuffix(share, "$") {
		return fmt.Errorf("%s is an administrative share (%s), which is not written to from the web page: give the folder's own path or another share", quotePath(p), share)
	}
	if isOwnComputer(server) {
		return fmt.Errorf("%s is a share of this computer itself (%s), which is not written to from the web page: give the folder's own path", quotePath(p), parts[0])
	}
	return nil
}

// isOwnComputer reports whether server (lower case, no dot at the end) names
// this computer: localhost, a loopback address, the computer's own name (also
// with a domain after it) or one of its addresses.
func isOwnComputer(server string) bool {
	if server == "" || server == "localhost" || server == "." {
		return true
	}
	if strings.HasSuffix(server, ".ipv6-literal.net") {
		// 2001-db8--1.ipv6-literal.net is 2001:db8::1 (s is a zone).
		lit := strings.TrimSuffix(server, ".ipv6-literal.net")
		if i := strings.IndexByte(lit, 's'); i >= 0 {
			lit = lit[:i]
		}
		server = strings.ReplaceAll(lit, "-", ":")
	}
	ip := net.ParseIP(strings.Trim(server, "[]"))
	if ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
		return true
	}
	if ip == nil && server[0] >= '0' && server[0] <= '9' && strings.Trim(server, "0123456789abcdefx.") == "" {
		// An address in a short or number form Windows also takes (127.1,
		// 0x7f000001, 2130706433): which computer it is cannot be told here.
		return true
	}
	if host, err := os.Hostname(); err == nil {
		h := strings.ToLower(host)
		if server == h || strings.HasPrefix(server, h+".") {
			return true
		}
	}
	if ip == nil {
		return false
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return true // cannot be told: taken as this computer
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
			return true
		}
	}
	return false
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
	if why := serviceFolderRefusal(p, serviceOwnFolders()); why != nil {
		return why
	}
	return nil
}

// serviceFolderRefusal is why nothing is written at p (or through it, when
// it is a link or junction): it is, or leads into, one of folders, as it is
// spelled or as the system reaches it, in the form a restore writes with
// and, for a name that ends in a dot or a space on Windows, in the plain
// form too (a write that does not use the \\?\ form drops them, and so may
// reach another entry); or its way cannot be followed. nil when none.
func serviceFolderRefusal(p string, folders []string) error {
	if f := serviceFolderHolding(p, "", folders); f != "" {
		return errServiceFolder(p, f)
	}
	forms := []func(string) string{pbscommon.APIPath}
	if runtime.GOOS == "windows" && endsWithDotOrSpace(p) {
		forms = append(forms, plainForm)
	}
	for _, form := range forms {
		r, err := resolvedPathAs(p, form)
		if err != nil {
			return errUnresolved(p, err)
		}
		if f := serviceFolderHolding(p, r, folders); f != "" {
			return errServiceFolder(p, f)
		}
	}
	return nil
}

// endsWithDotOrSpace reports whether a name in p ends with a dot or a space
// (not the "." and ".." names).
func endsWithDotOrSpace(p string) bool {
	for _, part := range strings.FieldsFunc(p, func(r rune) bool { return r == '\\' || r == '/' }) {
		if part != "." && part != ".." && (strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ")) {
			return true
		}
	}
	return false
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
// as it is spelled or as it leads now, itself followed too when it is a link
// or junction (serviceFolderRefusal), or when its way cannot be followed.
// Nothing is kept between calls: the restore asks it when it first looks at
// an entry, again just before it creates the file and before it moves it
// into place, and the passes after the extraction ask it right before they
// change a file or folder (its times, mode, owner, ACL, attributes, recorded
// details: pbscommon.WithPlaceGuard), so a folder swapped for a link during
// the run is seen at the next change. A link or junction the restore makes
// is asked about where it leads too (pbscommon.LinkTargetRefused), so none
// made now leads a later write into those folders. The restore asks it after
// its link guard, so the folders on the way have been allowed before they
// are followed here.
func newServiceFolderGuard() func(fullPath string) string {
	folders := serviceOwnFolders()
	return func(fullPath string) string {
		if err := serviceFolderRefusal(fullPath, folders); err != nil {
			return err.Error()
		}
		return ""
	}
}
