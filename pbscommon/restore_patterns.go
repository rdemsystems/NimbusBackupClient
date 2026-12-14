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
	"slices"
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

// matches reports whether the entry whose archive path has the names segs
// (the path split at /) is matched.
func (m *RestorePattern) matches(segs []string, isDir bool) bool {
	if m.dirOnly && !isDir {
		return false
	}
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

// EntryWalk hands every entry of an archive to add, each folder followed by
// everything in it before the next entry beside it (the order of an archive
// and of its catalog).
type EntryWalk func(add func(path string, isDir bool)) error

// SelectByRestorePatterns returns the archive paths to restore for the
// patterns, as few as possible: a folder taken in whole stands for
// everything below it. The entries are looked at as walk hands them over and
// not kept, so the memory needed is that of the paths selected and of the
// folders above the current entry, however many files the archive holds.
func SelectByRestorePatterns(walk EntryWalk, pats []RestorePattern) ([]string, error) {
	s := newPatternSelector(pats)
	if err := walk(s.add); err != nil {
		return nil, err
	}
	return s.finish(), nil
}

// patternSelector works out the selection from the entries of one archive,
// handed over in the order of EntryWalk.
type patternSelector struct {
	pats     []RestorePattern
	excludes bool // a pattern leaves out again, so a folder taken in may not be whole
	open     []selectFolder
	segs     []string
	out      []string
	gaps     bool // out has folders that turned out not to be whole, as ""
}

// selectFolder is a folder the current entry is in.
type selectFolder struct {
	path  string
	in    bool // taken in
	whole bool // it and everything in it so far is taken in
	at    int  // where its own path is in out, when taken in
}

func newPatternSelector(pats []RestorePattern) *patternSelector {
	s := &patternSelector{pats: pats}
	for i := range pats {
		s.excludes = s.excludes || pats[i].exclude
	}
	return s
}

func (s *patternSelector) add(path string, isDir bool) {
	p := strings.Trim(path, "/")
	if p == "" {
		return
	}
	for n := len(s.open); n > 0 && !isBelow(p, s.open[n-1].path); n-- {
		s.closeFolder()
	}
	in := false
	var above *selectFolder
	if n := len(s.open); n > 0 {
		above = &s.open[n-1]
		in = above.in
		if in && !s.excludes {
			return // nothing can take it out of its folder's selection
		}
	}
	s.segs = s.segs[:0]
	for rest, more := p, true; more; {
		var seg string
		seg, rest, more = strings.Cut(rest, "/")
		s.segs = append(s.segs, seg)
	}
	for i := range s.pats {
		if s.pats[i].matches(s.segs, isDir) {
			in = !s.pats[i].exclude
		}
	}
	if !in && above != nil {
		above.whole = false
	}
	if isDir {
		s.open = append(s.open, selectFolder{path: p, in: in, whole: in, at: len(s.out)})
	}
	if in {
		s.out = append(s.out, p)
	}
}

// closeFolder ends the innermost folder: taken in whole, its path stands for
// everything in it; otherwise the parts taken in stay listed one by one, and
// the folder above it is not whole either.
func (s *patternSelector) closeFolder() {
	n := len(s.open) - 1
	f := s.open[n]
	s.open = s.open[:n]
	if f.whole {
		clear(s.out[f.at+1:])
		s.out = s.out[:f.at+1]
		return
	}
	if f.in {
		s.out[f.at] = ""
		s.gaps = true
	}
	if n > 0 {
		s.open[n-1].whole = false
	}
}

func (s *patternSelector) finish() []string {
	for len(s.open) > 0 {
		s.closeFolder()
	}
	if s.gaps {
		s.out = slices.DeleteFunc(s.out, func(p string) bool { return p == "" })
	}
	if len(s.out) == 0 {
		return nil
	}
	return s.out
}

// isBelow reports whether p is inside the folder dir.
func isBelow(p, dir string) bool {
	return len(p) > len(dir) && p[len(dir)] == '/' && p[:len(dir)] == dir
}

// RestoreSelection turns restore patterns into the archive paths to
// restore. Plain paths (no wildcard, no !) are used as they are, without
// listing the archive; otherwise walk gives every entry and the patterns are
// matched against it. No patterns gives nil (everything).
func RestoreSelection(patterns []string, walk EntryWalk) ([]string, error) {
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
	return SelectByRestorePatterns(walk, ParseRestorePatterns(patterns))
}

// SelectInArchives matches patterns per archive in a tree whose paths start
// with the archive's own folder ("docs/a/b.txt" with top "docs"): each top
// folder is matched as its own archive root, and the result keeps the prefix,
// with the paths nearest the root first. This is how the app's and the text
// window's trees show several folders of one snapshot. walk hands over the
// tree's entries in the order of EntryWalk. Plain paths match too, but only
// when they exist.
func SelectInArchives(walk func(add func(path string, isDir bool)), patterns []string) []string {
	pats := ParseRestorePatterns(patterns)
	if len(pats) == 0 {
		return nil
	}
	var out []string
	top, sel := "", newPatternSelector(pats)
	endTop := func() {
		for _, p := range nearestFirst(sel.finish()) {
			out = append(out, top+"/"+p)
		}
	}
	walk(func(path string, isDir bool) {
		t, rest, _ := strings.Cut(strings.Trim(path, "/"), "/")
		if t != top {
			endTop()
			top, sel = t, newPatternSelector(pats)
		}
		sel.add(rest, isDir)
	})
	endTop()
	return out
}

// nearestFirst orders paths by how deep they are, keeping the order of those
// equally deep.
func nearestFirst(paths []string) []string {
	var byDepth [][]string
	for _, p := range paths {
		d := strings.Count(p, "/")
		for len(byDepth) <= d {
			byDepth = append(byDepth, nil)
		}
		byDepth[d] = append(byDepth[d], p)
	}
	return slices.Concat(byDepth...)
}
