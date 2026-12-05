package pbscommon

// The pattern selection of a restore, as the official client's
// restore --pattern: match patterns in the gitignore style (pathpatterns),
// case sensitive. Used by salvanza-cli restore -pattern, and by the app and
// the text window to tick what matches.
//
//   - a pattern without a / (other than a last one) matches a name at any
//     depth: *.conf, node_modules;
//   - one with a / is anchored at the archive's root: etc/hosts, /home/*/.ssh;
//   - ** matches any number of folders: var/log/**/*.gz;
//   - a / at the end matches folders only: cache/;
//   - ! first excludes again what an earlier pattern took in;
//   - the last pattern that matches an entry decides; a folder that is taken
//     in brings everything below it, unless a later pattern leaves part out.

import (
	"path"
	"strings"
)

// RestorePattern is one parsed restore pattern.
type RestorePattern struct {
	exclude  bool
	dirOnly  bool
	anchored bool
	parts    []string // the pattern split at /
}

// ParseRestorePatterns reads restore patterns; blank ones are dropped.
func ParseRestorePatterns(in []string) []RestorePattern {
	var out []RestorePattern
	for _, p := range in {
		p = strings.TrimSpace(strings.ReplaceAll(p, `\`, "/"))
		if p == "" {
			continue
		}
		var m RestorePattern
		if strings.HasPrefix(p, "!") {
			m.exclude = true
			p = p[1:]
		}
		if strings.HasSuffix(p, "/") {
			m.dirOnly = true
			p = strings.TrimRight(p, "/")
		}
		if strings.HasPrefix(p, "/") {
			m.anchored = true
			p = strings.TrimLeft(p, "/")
		}
		if p == "" {
			continue
		}
		if strings.Contains(p, "/") {
			m.anchored = true
		}
		m.parts = strings.Split(p, "/")
		out = append(out, m)
	}
	return out
}

// IsLiteralRestorePattern: no wildcard, no !, so the pattern is a path to
// restore as it is (no need to list the archive first).
func IsLiteralRestorePattern(p string) bool {
	return !strings.ContainsAny(p, "*?[!")
}

// matches reports whether the entry at p (archive path, forward slashes, no
// leading /) is matched.
func (m RestorePattern) matches(p string, isDir bool) bool {
	if m.dirOnly && !isDir {
		return false
	}
	segs := strings.Split(p, "/")
	if m.anchored {
		return matchPatternSegs(m.parts, segs)
	}
	// Unanchored: the pattern (one part) matches the name.
	return matchPatternSegs(m.parts, segs[len(segs)-1:])
}

// matchPatternSegs matches pattern parts against path segments, ** standing
// for any number (also none) of segments.
func matchPatternSegs(pat, segs []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			pat = pat[1:]
			if len(pat) == 0 {
				return true
			}
			for i := 0; i <= len(segs); i++ {
				if matchPatternSegs(pat, segs[i:]) {
					return true
				}
			}
			return false
		}
		if len(segs) == 0 {
			return false
		}
		if ok, err := path.Match(pat[0], segs[0]); err != nil || !ok {
			return false
		}
		pat, segs = pat[1:], segs[1:]
	}
	return len(segs) == 0
}

// RestoreEntry is one archive entry for SelectByRestorePatterns.
type RestoreEntry struct {
	Path  string
	IsDir bool
}

// SelectByRestorePatterns returns the archive paths to restore for the
// patterns, as few as possible: a folder taken in whole stands for
// everything below it. entries must list every entry of the archive,
// parents before children.
func SelectByRestorePatterns(entries []RestoreEntry, pats []RestorePattern) []string {
	state := map[string]bool{"": false}
	full := map[string]bool{}
	var order []RestoreEntry
	for _, e := range entries {
		p := strings.Trim(e.Path, "/")
		if p == "" {
			continue
		}
		parent := ""
		if i := strings.LastIndex(p, "/"); i >= 0 {
			parent = p[:i]
		}
		in := state[parent]
		for _, m := range pats {
			if m.matches(p, e.IsDir) {
				in = !m.exclude
			}
		}
		state[p] = in
		order = append(order, RestoreEntry{Path: p, IsDir: e.IsDir})
	}
	// A folder is whole when it and everything below it is taken in.
	for i := len(order) - 1; i >= 0; i-- {
		full[order[i].Path] = state[order[i].Path]
	}
	for _, e := range order {
		if !state[e.Path] {
			for p := e.Path; ; {
				i := strings.LastIndex(p, "/")
				if i < 0 {
					break
				}
				p = p[:i]
				full[p] = false
			}
		}
	}
	var out []string
	for _, e := range order {
		if !state[e.Path] {
			continue
		}
		parent := ""
		if i := strings.LastIndex(e.Path, "/"); i >= 0 {
			parent = e.Path[:i]
		}
		if parent != "" && full[parent] {
			continue
		}
		if e.IsDir && !full[e.Path] {
			continue // its taken in parts are listed one by one
		}
		out = append(out, e.Path)
	}
	return out
}

// RestoreSelection turns restore patterns into the archive paths to
// restore. Plain paths (no wildcard, no !) are used as they are, without
// listing the archive; otherwise list gives every entry (parents first) and
// the patterns are matched against it. No patterns gives nil (everything).
func RestoreSelection(patterns []string, list func() ([]RestoreEntry, error)) ([]string, error) {
	if len(patterns) == 0 {
		return nil, nil
	}
	literal := true
	for _, p := range patterns {
		literal = literal && IsLiteralRestorePattern(p)
	}
	if literal {
		var out []string
		for _, p := range patterns {
			if p = strings.Trim(strings.ReplaceAll(p, `\`, "/"), "/"); p != "" {
				out = append(out, p)
			}
		}
		return out, nil
	}
	entries, err := list()
	if err != nil {
		return nil, err
	}
	return SelectByRestorePatterns(entries, ParseRestorePatterns(patterns)), nil
}

// SelectInArchives matches patterns per archive in a listing whose paths
// start with the archive's own folder ("docs/a/b.txt" with top "docs"): each
// top folder is matched as its own archive root, and the result keeps the
// prefix. This is how the app's and the text window's trees show several
// folders of one snapshot. Plain paths match too, but only when they exist.
func SelectInArchives(entries []RestoreEntry, patterns []string) []string {
	pats := ParseRestorePatterns(patterns)
	if len(pats) == 0 {
		return nil
	}
	byTop := map[string][]RestoreEntry{}
	var tops []string
	for _, e := range entries {
		p := strings.Trim(e.Path, "/")
		top, rest, _ := strings.Cut(p, "/")
		if _, ok := byTop[top]; !ok {
			byTop[top] = nil
			tops = append(tops, top)
		}
		if rest != "" {
			byTop[top] = append(byTop[top], RestoreEntry{Path: rest, IsDir: e.IsDir})
		}
	}
	var out []string
	for _, top := range tops {
		for _, p := range SelectByRestorePatterns(byTop[top], pats) {
			out = append(out, top+"/"+p)
		}
	}
	return out
}
