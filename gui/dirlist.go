package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// DirEntry is one row in the Explorer-style folder tree the frontend renders
// for directory-backup folder selection. Path is always the full path the
// frontend should pass back to a further ListDirectory call (to expand) or
// use directly as a backup root (when selected).
type DirEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	IsDir bool   `json:"is_dir"`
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

	entries, err := os.ReadDir(path)
	if err != nil {
		writeDebugLog(fmt.Sprintf("ListDirectory(%q): %v", path, err))
		return nil, err
	}

	result := make([]DirEntry, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		info, err := e.Info()
		isDir := e.IsDir()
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

	return result, nil
}

// ListFolderPlaces is where the folder browser starts: the drives on Windows
// (as ListDirectory("") has them), "/" and the mounted file systems on Linux
// (a disk, a network share, a container's volume), "/" and /Volumes/* on
// macOS. Each is a folder the browser can open.
func (a *App) ListFolderPlaces() ([]DirEntry, error) {
	roots, err := listRoots()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, r := range roots {
		seen[r.Path] = true
	}
	for _, p := range mountPlaces() {
		if seen[p] {
			continue
		}
		if fi, err := os.Stat(p); err != nil || !fi.IsDir() {
			continue // gone, or a file bound in (a container's /etc/hosts)
		}
		seen[p] = true
		roots = append(roots, DirEntry{Name: p, Path: p, IsDir: true})
	}
	return roots, nil
}

// CreateFolder makes the folder name in parent (the folder browser's "New
// folder") and returns it. name is one folder's name, never a path.
func (a *App) CreateFolder(parent, name string) (DirEntry, error) {
	return a.createFolderFor(appActor, parent, name)
}

// createFolderFor is CreateFolder for who (actor.go).
func (a *App) createFolderFor(who actor, parent, name string) (DirEntry, error) {
	if err := checkFolderName(name); err != nil {
		return DirEntry{}, err
	}
	if !filepath.IsAbs(parent) {
		return DirEntry{}, fmt.Errorf("%q is not a full path", parent)
	}
	if err := who.mayWrite(parent); err != nil {
		return DirEntry{}, err
	}
	fi, err := os.Stat(parent)
	if err != nil {
		return DirEntry{}, fmt.Errorf("cannot open %s: %w", parent, err)
	}
	if !fi.IsDir() {
		return DirEntry{}, fmt.Errorf("%s is not a folder", parent)
	}
	p := filepath.Join(parent, name)
	if err := os.Mkdir(p, 0o755); err != nil {
		if os.IsExist(err) {
			return DirEntry{}, fmt.Errorf("%s already exists", p)
		}
		return DirEntry{}, fmt.Errorf("cannot make the folder %s: %w", p, err)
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
