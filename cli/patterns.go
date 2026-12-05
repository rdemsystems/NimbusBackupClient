package main

// The -pattern selection of restore, as the official client's --pattern:
// match patterns in the gitignore style (pathpatterns), case sensitive.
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

type matchPattern struct {
	exclude  bool
	dirOnly  bool
	anchored bool
	parts    []string // the pattern split at /
}

func parsePatterns(in []string) []matchPattern {
	var out []matchPattern
	for _, p := range in {
		p = strings.TrimSpace(strings.ReplaceAll(p, `\`, "/"))
		if p == "" {
			continue
		}
		var m matchPattern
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

// isLiteralPattern: no wildcard, no !, so the pattern is a path to restore
// as it is (no need to list the archive first).
func isLiteralPattern(p string) bool {
	return !strings.ContainsAny(p, "*?[!")
}

// matches reports whether the entry at p (archive path, forward slashes, no
// leading /) is matched.
func (m matchPattern) matches(p string, isDir bool) bool {
	if m.dirOnly && !isDir {
		return false
	}
	segs := strings.Split(p, "/")
	if m.anchored {
		return matchSegs(m.parts, segs)
	}
	// Unanchored: the pattern (one part) matches the name.
	return matchSegs(m.parts, segs[len(segs)-1:])
}

// matchSegs matches pattern parts against path segments, ** standing for
// any number (also none) of segments.
func matchSegs(pat, segs []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			pat = pat[1:]
			if len(pat) == 0 {
				return true
			}
			for i := 0; i <= len(segs); i++ {
				if matchSegs(pat, segs[i:]) {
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

// selectEntry is one archive entry for selectByPatterns.
type selectEntry struct {
	path  string
	isDir bool
}

// selectByPatterns returns the archive paths to restore for the patterns,
// as few as possible: a folder taken in whole stands for everything below it.
// entries must list every entry of the archive, parents before children.
func selectByPatterns(entries []selectEntry, pats []matchPattern) []string {
	state := map[string]bool{"": false}
	full := map[string]bool{}
	var order []selectEntry
	for _, e := range entries {
		p := strings.Trim(e.path, "/")
		if p == "" {
			continue
		}
		parent := ""
		if i := strings.LastIndex(p, "/"); i >= 0 {
			parent = p[:i]
		}
		in := state[parent]
		for _, m := range pats {
			if m.matches(p, e.isDir) {
				in = !m.exclude
			}
		}
		state[p] = in
		order = append(order, selectEntry{path: p, isDir: e.isDir})
	}
	// A folder is whole when it and everything below it is taken in.
	for i := len(order) - 1; i >= 0; i-- {
		full[order[i].path] = state[order[i].path]
	}
	for _, e := range order {
		if !state[e.path] {
			for p := e.path; ; {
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
		if !state[e.path] {
			continue
		}
		parent := ""
		if i := strings.LastIndex(e.path, "/"); i >= 0 {
			parent = e.path[:i]
		}
		if parent != "" && full[parent] {
			continue
		}
		if e.isDir && !full[e.path] {
			continue // its taken in parts are listed one by one
		}
		out = append(out, e.path)
	}
	return out
}
