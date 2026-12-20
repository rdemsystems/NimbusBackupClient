package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"pbscommon"
)

// DirEntry is one row in the Explorer-style folder tree the frontend renders
// for directory-backup folder selection. Path is always the full path the
// frontend should pass back to a further ListDirectory call (to expand) or
// use directly as a backup root (when selected).
type DirEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	IsDir bool   `json:"is_dir"`
	// NeedLogin is the server of a place on a network share whose server has
	// no saved login (the folder browser offers to save one); Note is a remark
	// on a place, or a place that cannot be used (Path "").
	NeedLogin string `json:"need_login,omitempty"`
	Note      string `json:"note,omitempty"`
}

// ListDirectory lists the immediate children of path for the tree-picker's
// lazy per-expand loading (never a full upfront drive scan — a C:\ with
// millions of files must stay instant to expand one level at a time).
//
// path == "" returns the tree ROOTS instead of a directory's children: the
// logical drives on Windows (C:\, D:\, ...), or "/" on other platforms. This
// lets the frontend bootstrap the tree with one call before anything has been
// expanded.
//
// Unreadable entries (permission-denied subfolders, broken junctions, etc.)
// are skipped rather than failing the whole listing — one bad child must not
// block browsing its siblings, mirroring the "skip and log" philosophy the
// backup path itself already uses for unreadable files.
func (a *App) ListDirectory(path string) ([]DirEntry, error) {
	return a.listDirectoryFor(appActor, path)
}

// listDirectoryFor is ListDirectory for who (actor.go).
func (a *App) listDirectoryFor(who actor, path string) ([]DirEntry, error) {
	if server, ok := shareServerRoot(path); ok {
		return a.listServerShares(server)
	}
	if path != "" {
		if err := who.mayRead(path); err != nil {
			return nil, err
		}
	}
	if path == "" {
		roots, err := listRoots()
		if err != nil {
			writeDebugLog(fmt.Sprintf("ListDirectory(roots): %v", err))
			return nil, err
		}
		return roots, nil
	}

	release, err := a.holdShares(path)
	if err != nil {
		return nil, err
	}
	defer release()
	entries, err := os.ReadDir(path)
	if err != nil {
		writeDebugLog(fmt.Sprintf("ListDirectory(%q): %v", path, err))
		return nil, mountAccessError(path, shareIOError(path, err))
	}

	// To the web page at most webListCap entries (the first by name, as
	// ReadDir sorts them), and a last row that says so: no link beyond is
	// looked through.
	total := len(entries)
	if who.Web && total > webListCap {
		entries = entries[:webListCap]
	}
	result := make([]DirEntry, 0, len(entries)+1)
	for _, e := range entries {
		name := e.Name()
		info, err := e.Info()
		isDir := e.IsDir()
		if who.Web && err == nil && pbscommon.IsLinkEntry(filepath.Join(path, name), info) {
			// From the web page a link or junction is looked through only
			// where a path typed there may lead (checkWebReach, which looks
			// at each part without following it): one that leads to another
			// computer is listed as a folder, unopened, and refused when
			// opened.
			p := filepath.Join(path, name)
			note := ""
			if checkWebReach(p) == nil {
				target, terr := os.Stat(p)
				if terr != nil {
					continue // a broken link, as below
				}
				isDir = target.IsDir()
			} else {
				isDir, note = true, "a link to another computer"
			}
			result = append(result, DirEntry{Name: name, Path: p, IsDir: isDir, Note: note})
			continue
		}
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			// A symlink/junction: resolve whether the TARGET is a directory so
			// it renders (and is selectable) correctly rather than as a file.
			if target, terr := os.Stat(filepath.Join(path, name)); terr == nil {
				isDir = target.IsDir()
			} else {
				// Broken link target — skip it, same as any other unreadable entry.
				continue
			}
		}
		result = append(result, DirEntry{
			Name:  name,
			Path:  filepath.Join(path, name),
			IsDir: isDir,
		})
	}

	sort.Slice(result, func(i, j int) bool {
		if result[i].IsDir != result[j].IsDir {
			return result[i].IsDir // directories first
		}
		return strings.ToLower(result[i].Name) < strings.ToLower(result[j].Name)
	})
	if total > len(entries) {
		n := fmt.Sprintf("Showing the first %s of %s entries", groupThousands(webListCap), groupThousands(total))
		result = append(result, DirEntry{Name: n, Note: n + ": type the path of a folder further down to open it"})
	}

	return result, nil
}

// webListCap is the most entries of one folder listed to the web page.
var webListCap = 20000

// groupThousands writes n with a comma every three digits.
func groupThousands(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// ListFolderPlaces is where the folder browser starts: the drives on Windows
// (as ListDirectory("") has them), "/" and the mounted file systems on Linux
// (a disk, a network share, a container's volume), "/" and /Volumes/* on
// macOS. Each is a folder the browser can open.
func (a *App) ListFolderPlaces() ([]DirEntry, error) {
	return a.listFolderPlacesFor(appActor)
}

// listFolderPlacesFor is ListFolderPlaces for who: on Windows, for the
// account signed in to the web page, also the servers with a saved network
// share login and that account's own mapped drives (never another user's),
// each pointing at the share itself; on Linux a note when that account has
// desktop (gvfs) shares the service cannot use.
func (a *App) listFolderPlacesFor(who actor) ([]DirEntry, error) {
	roots, err := listRoots()
	if err != nil {
		return nil, err
	}
	if who.Web {
		// The service's own session: its drive letters only, not the mapped
		// drives of whoever's registry it reads (those come below, for who).
		roots = withoutMappedDriveRoots(roots)
	}
	seen := map[string]bool{}
	for _, r := range roots {
		seen[strings.ToLower(r.Path)] = true
	}
	for _, m := range mountPlaces() {
		p := m.At
		if seen[strings.ToLower(p)] {
			continue
		}
		if fi, err := os.Stat(p); err != nil || !fi.IsDir() {
			continue // gone, or a file bound in (a container's /etc/hosts)
		}
		seen[strings.ToLower(p)] = true
		e := DirEntry{Name: p, Path: p, IsDir: true}
		if m.Network {
			e.Name = fmt.Sprintf("%s (network share: %s)", p, m.Source)
		}
		roots = append(roots, e)
	}
	if who.Web {
		for _, e := range a.sharePlaces(who) {
			if e.Path != "" && seen[strings.ToLower(e.Path)] {
				continue
			}
			seen[strings.ToLower(e.Path)] = true
			roots = append(roots, e)
		}
	}
	return roots, nil
}

// sharePlaces are the network share places for account (signed in to the web
// page): the servers with a saved login (\\server, which lists its shares),
// account's own mapped drives ("Z: (\\server\share)", the share itself, marked
// when its server has no saved login), and notes on shares the service
// cannot use.
func (a *App) sharePlaces(who actor) []DirEntry {
	var out []DirEntry
	if useShareLogins && a.config != nil {
		for _, l := range a.ListShareLogins() {
			if a.savedShareLogin(l.Server) == nil {
				continue
			}
			out = append(out, DirEntry{Name: fmt.Sprintf(`\\%s (network share login: %s)`, l.Server, l.Username), Path: `\\` + l.Server, IsDir: true})
		}
	}
	for _, d := range accountMappedDrives(who.SID) {
		server, _, ok := splitShare(d.Remote)
		if !ok {
			continue
		}
		e := DirEntry{Name: fmt.Sprintf("%s: (%s)", d.Letter, d.Remote), Path: d.Remote, IsDir: true}
		if a.savedShareLogin(server) == nil {
			e.NeedLogin = server
		}
		out = append(out, e)
	}
	return append(out, accountShareNotes(who.Account)...)
}

// shareServerRoot reports a path that is a server on its own (\\server, no
// share), on Windows: the folder browser lists its shares.
func shareServerRoot(path string) (string, bool) {
	if runtime.GOOS != "windows" {
		return "", false
	}
	p := strings.TrimRight(strings.ReplaceAll(path, "/", `\`), `\`)
	if !strings.HasPrefix(p, `\\`) || len(p) < 3 {
		return "", false
	}
	server := p[2:]
	if server == "" || strings.ContainsAny(server, `\:*?"<>| `) || server == "." {
		return "", false
	}
	return server, true
}

// listServerShares lists the folder shares of server, connected with its
// saved login; a server without one is refused before anything reaches the
// network.
func (a *App) listServerShares(server string) ([]DirEntry, error) {
	login := a.savedShareLogin(server)
	if login == nil {
		return nil, fmt.Errorf("no network share login is saved for \\\\%s: %w", server, errWebShare)
	}
	ipc := `\\` + server + `\IPC$`
	if err := acquireShare(context.Background(), ipc, login, false); err != nil {
		return nil, fmt.Errorf("cannot connect to \\\\%s as %s: %w", server, login.Username, err)
	}
	defer releaseShare(ipc)
	names, err := serverShares(server)
	if err != nil {
		return nil, fmt.Errorf("cannot list the shares of \\\\%s: %w", server, err)
	}
	out := make([]DirEntry, 0, len(names))
	for _, n := range names {
		out = append(out, DirEntry{Name: n, Path: `\\` + server + `\` + n, IsDir: true})
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

// CreateFolder makes the folder name in parent (the folder browser's "New
// folder") and returns it. name is one folder's name, never a path.
func (a *App) CreateFolder(parent, name string) (DirEntry, error) {
	return a.createFolderFor(appActor, parent, name)
}

// createFolderFor is CreateFolder for who (actor.go).
func (a *App) createFolderFor(who actor, parent, name string) (DirEntry, error) {
	if err := who.mayChange(); err != nil {
		return DirEntry{}, err
	}
	if err := checkFolderName(name); err != nil {
		return DirEntry{}, err
	}
	if !filepath.IsAbs(parent) {
		return DirEntry{}, fmt.Errorf("%s is not a full path", quotePath(parent))
	}
	if err := who.mayWrite(parent); err != nil {
		return DirEntry{}, err
	}
	// The new folder itself too: in a folder the service's own one is in, its
	// name may be that of the service's folder (checkServiceFolder).
	if err := who.mayWrite(filepath.Join(parent, name)); err != nil {
		return DirEntry{}, err
	}
	release, err := a.holdShares(parent)
	if err != nil {
		return DirEntry{}, err
	}
	defer release()
	fi, err := os.Stat(parent)
	if err != nil {
		return DirEntry{}, fmt.Errorf("cannot open %s: %w", parent, shareIOError(parent, err))
	}
	if !fi.IsDir() {
		return DirEntry{}, fmt.Errorf("%s is not a folder", parent)
	}
	// The plain path, as the checks above looked at it (os.Lstat and
	// finalPath are given the same form): what was checked is what is made.
	p := filepath.Join(parent, name)
	if err := os.Mkdir(p, 0o755); err != nil {
		if os.IsExist(err) {
			return DirEntry{}, fmt.Errorf("%s already exists", p)
		}
		return DirEntry{}, fmt.Errorf("cannot make the folder %s: %w", p, shareIOError(p, err))
	}
	writeDebugLog(fmt.Sprintf("CreateFolder: made %s", p))
	return DirEntry{Name: name, Path: p, IsDir: true}, nil
}

// checkFolderName accepts one folder's name as every system the app runs
// on takes it: not empty, "." or "..", no separator (/ or \), no control
// character, no <>:"|?*, no space or dot at its end (Windows drops them), not
// a Windows device name (CON, NUL, COM1...), at most 255 bytes.
func checkFolderName(name string) error {
	switch {
	case strings.TrimSpace(name) == "":
		return errors.New("type a name for the new folder")
	case name == "." || name == "..":
		return fmt.Errorf("%q cannot be a folder's name", name)
	case len(name) > 255:
		return errors.New("the name is longer than 255 bytes")
	case strings.HasSuffix(name, " ") || strings.HasSuffix(name, "."):
		return errors.New("a folder's name cannot end with a space or a dot")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`/\<>:"|?*`, r) {
			return fmt.Errorf("a folder's name cannot hold %q", r)
		}
	}
	base := strings.ToUpper(name)
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	base = strings.TrimRight(base, " ")
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return fmt.Errorf("%q is a name Windows keeps for a device", name)
	}
	if len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '0' && base[3] <= '9' {
		return fmt.Errorf("%q is a name Windows keeps for a device", name)
	}
	return nil
}
