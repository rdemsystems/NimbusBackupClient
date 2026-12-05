package pbscommon

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Exclusion patterns as the official client reads them: its --exclude
// option, the .pxarexclude files it finds in the folders it backs up, and
// --skip-lost-and-found. The rules follow the pathpatterns crate
// (src/pattern.rs, src/match_list.rs), which in turn follows git's
// wildmatch.c, and proxmox-backup pbs-client/src/pxar/create.rs
// (read_pxar_excludes, generate_pxar_excludes_cli):
//
//   - Matching is case sensitive and byte by byte.
//   - * and ? never match a slash; ** as a whole path part matches any number
//     of folders; [abc], [a-z], [^x] and [[:digit:]] style classes; \ quotes
//     the next character.
//   - A pattern is tried against the end of the entry's path from the backup
//     root ("/sub/dir/name"): "name", "dir/name" and "sub/dir/name" are tried,
//     then the whole path, so "a/b" matches a/b at any depth and "/a/b" only
//     at the top.
//   - A trailing / matches folders only; a leading ! brings back what an
//     earlier pattern left out. The last pattern that matches decides.
//   - In a .pxarexclude file a line starting with / (or !/) is taken from the
//     folder the file is in, and only matches that exact path.

// pxPatternPart is one piece of a parsed glob.
type pxPatternPart struct {
	kind    byte // 'l' literal, '?' one character, '*' star, 'S' double star, 'c' class
	literal []byte
	class   *pxCharClass
}

// pxCharClass is a [...] class.
type pxCharClass struct {
	negated bool
	listed  []byte
	ranges  [][2]byte
	named   []func(byte) bool
}

func (c *pxCharClass) matches(ch byte) bool {
	found := bytes.IndexByte(c.listed, ch) >= 0
	if !found {
		for _, r := range c.ranges {
			if ch >= r[0] && ch <= r[1] {
				found = true
				break
			}
		}
	}
	if !found {
		for _, f := range c.named {
			if f(ch) {
				found = true
				break
			}
		}
	}
	return found != c.negated
}

// pxPattern is one exclusion pattern in the official client's form.
type pxPattern struct {
	text     string // the pattern as stored, without ! and trailing slashes
	include  bool   // a ! pattern: brings entries back
	dirsOnly bool   // a trailing /: folders only
	anchored bool   // from a .pxarexclude line starting with /: exact path only
	parts    []pxPatternPart
}

var (
	errPatternNul            = errors.New("null-byte in pattern")
	errPatternTrailingBslash = errors.New("trailing backslash in pattern")
)

// parsePxPattern reads one pattern the way pathpatterns MatchEntry::
// parse_pattern does with PATH_NAME: a leading ! turns an exclude into an
// include (and back), trailing slashes mean folders only and are dropped.
func parsePxPattern(raw string, include bool) (pxPattern, error) {
	p := []byte(raw)
	if len(p) > 0 && p[0] == '!' {
		p = p[1:]
		include = !include
	}
	dirsOnly := false
	end := len(p)
	for end > 0 && p[end-1] == '/' {
		end--
	}
	switch {
	case end == 0:
		// Nothing but slashes, or nothing at all: pathpatterns makes that
		// "/" for folders only, which matches no entry.
		p, dirsOnly = []byte("/"), true
	case end < len(p):
		p, dirsOnly = p[:end], true
	}
	parts, err := compilePxGlob(p)
	if err != nil {
		return pxPattern{}, err
	}
	return pxPattern{text: string(p), include: include, dirsOnly: dirsOnly, parts: parts}, nil
}

// compilePxGlob splits a glob into its parts (pathpatterns Pattern::new).
func compilePxGlob(p []byte) ([]pxPatternPart, error) {
	var parts []pxPatternPart
	var lit []byte
	flush := func() {
		if len(lit) > 0 {
			parts = append(parts, pxPatternPart{kind: 'l', literal: lit})
			lit = nil
		}
	}
	for i := 0; i < len(p); i++ {
		switch c := p[i]; c {
		case 0:
			return nil, errPatternNul
		case '\\':
			i++
			if i >= len(p) {
				return nil, errPatternTrailingBslash
			}
			lit = append(lit, p[i])
		case '?':
			flush()
			parts = append(parts, pxPatternPart{kind: '?'})
		case '*':
			flush()
			if i+1 < len(p) && p[i+1] == '*' {
				begin := i
				i++
				for i+1 < len(p) && p[i+1] == '*' {
					i++
				}
				// As in git, ** only spans folders as a whole path part:
				// "**", "a/**", "a/**/b" and "**/b".
				if (begin == 0 || p[begin-1] == '/') && (i+1 == len(p) || p[i+1] == '/') {
					parts = append(parts, pxPatternPart{kind: 'S'})
				} else {
					parts = append(parts, pxPatternPart{kind: '*'})
				}
			} else {
				parts = append(parts, pxPatternPart{kind: '*'})
			}
		case '[':
			flush()
			class, next, err := compilePxClass(p, i)
			if err != nil {
				return nil, err
			}
			i = next
			parts = append(parts, pxPatternPart{kind: 'c', class: class})
		default:
			lit = append(lit, c)
		}
	}
	flush()
	return parts, nil
}

// pxNamedClasses are the [[:name:]] classes pathpatterns knows (ASCII only).
var pxNamedClasses = map[string]func(byte) bool{
	"alnum:]":  func(b byte) bool { return isASCIIAlpha(b) || isASCIIDigit(b) },
	"alpha:]":  isASCIIAlpha,
	"blank:]":  func(b byte) bool { return b == ' ' || b == '\t' },
	"cntrl:]":  func(b byte) bool { return b < 0x20 || b == 0x7f },
	"digit:]":  isASCIIDigit,
	"graph:]":  func(b byte) bool { return b > 0x20 && b < 0x7f },
	"lower:]":  func(b byte) bool { return b >= 'a' && b <= 'z' },
	"print:]":  func(b byte) bool { return b >= 0x20 && b <= 0x7f },
	"punct:]":  func(b byte) bool { return b > 0x20 && b < 0x7f && !isASCIIAlpha(b) && !isASCIIDigit(b) },
	"space:]":  func(b byte) bool { return b == ' ' || b == '\t' || b == '\n' || b == '\f' || b == '\r' },
	"upper:]":  func(b byte) bool { return b >= 'A' && b <= 'Z' },
	"xdigit:]": func(b byte) bool { return isASCIIDigit(b) || (b|0x20 >= 'a' && b|0x20 <= 'f') },
}

func isASCIIAlpha(b byte) bool { return (b|0x20) >= 'a' && (b|0x20) <= 'z' }
func isASCIIDigit(b byte) bool { return b >= '0' && b <= '9' }

// compilePxClass reads the class starting at p[begin] == '[' and returns the
// index of its closing ] (or len(p) when it never closes, as pathpatterns
// accepts that too once something follows the [).
func compilePxClass(p []byte, begin int) (*pxCharClass, int, error) {
	i := begin + 1
	c := &pxCharClass{}
	if i < len(p) && p[i] == '^' {
		c.negated = true
		i++
	}
	if i == len(p) {
		return nil, 0, fmt.Errorf("unclosed character class in pattern, starting at byte %d", begin)
	}
	var prev byte
	hasPrev := false
	for ; i < len(p); i++ {
		newPrev, newHasPrev := byte(0), false
		switch ch := p[i]; {
		case ch == 0:
			return nil, 0, errPatternNul
		case ch == '[' && i+1 < len(p) && p[i+1] == ':':
			matched := false
			for name, f := range pxNamedClasses {
				if bytes.HasPrefix(p[i+2:], []byte(name)) {
					c.named = append(c.named, f)
					i += 1 + len(name)
					matched = true
					break
				}
			}
			if !matched {
				return nil, 0, fmt.Errorf("malformed named character class in pattern, starting at byte %d", begin)
			}
		case ch == ']':
			return c, i, nil
		case ch == '\\':
			i++
			if i >= len(p) {
				return nil, 0, errPatternTrailingBslash
			}
			c.listed = append(c.listed, p[i])
			newPrev, newHasPrev = p[i], true
		case ch == '-' && hasPrev:
			// The start of the range was listed on its own: take it back.
			c.listed = c.listed[:len(c.listed)-1]
			i++
			if i >= len(p) {
				return nil, 0, fmt.Errorf("unclosed character class in pattern, starting at byte %d", begin)
			}
			end := p[i]
			if end == '\\' {
				i++
				if i >= len(p) {
					return nil, 0, fmt.Errorf("unclosed character class in pattern, starting at byte %d", begin)
				}
				end = p[i]
			}
			lo, hi := prev, end
			if lo > hi {
				lo, hi = hi, lo
			}
			c.ranges = append(c.ranges, [2]byte{lo, hi})
		default:
			c.listed = append(c.listed, ch)
			newPrev, newHasPrev = ch, true
		}
		prev, hasPrev = newPrev, newHasPrev
	}
	return c, i, nil
}

// pxMatch results, as wildmatch.c has them.
const (
	pxMatched = iota
	pxNoMatch
	pxAbortAll
	pxAbortToStarStar
)

func pxStartsWithSlash(part pxPatternPart) bool {
	if part.kind != 'l' || len(part.literal) == 0 {
		return false
	}
	return part.literal[0] == '/' || (part.literal[0] == '\\' && len(part.literal) > 1 && part.literal[1] == '/')
}

func pxEndsWithSlash(part pxPatternPart) bool {
	return part.kind == 'l' && len(part.literal) > 0 && part.literal[len(part.literal)-1] == '/'
}

// matchPxGlob matches the whole of text against parts from index ci on.
func matchPxGlob(parts []pxPatternPart, ci int, text []byte, skipSlash bool) int {
	for ; ci < len(parts); ci++ {
		skip := skipSlash
		skipSlash = false
		part := parts[ci]
		switch part.kind {
		case 'l':
			if len(text) == 0 {
				return pxAbortAll
			}
			lit := part.literal
			if skip {
				lit = lit[1:]
			}
			if !bytes.HasPrefix(text, lit) {
				return pxNoMatch
			}
			text = text[len(lit):]
		case '?':
			if len(text) == 0 {
				return pxAbortAll
			}
			if text[0] == '/' {
				return pxNoMatch
			}
			text = text[1:]
		case 'c':
			if len(text) == 0 {
				return pxAbortAll
			}
			if !part.class.matches(text[0]) {
				return pxNoMatch
			}
			text = text[1:]
		case '*':
			// A single star does not cross a slash.
			if ci+1 == len(parts) && bytes.IndexByte(text, '/') < 0 {
				return pxMatched
			}
			for {
				if len(text) == 0 {
					return pxAbortAll
				}
				r := matchPxGlob(parts, ci+1, text, false)
				if r != pxNoMatch {
					return r
				}
				if text[0] == '/' {
					return pxAbortToStarStar
				}
				text = text[1:]
			}
		case 'S':
			if ci+1 == len(parts) {
				return pxMatched
			}
			if (ci == 0 || pxEndsWithSlash(parts[ci-1])) && pxStartsWithSlash(parts[ci+1]) {
				// "a/**/b" also matches "a/b": let ** match nothing.
				if matchPxGlob(parts, ci+1, text, true) == pxMatched {
					return pxMatched
				}
			}
			for {
				if len(text) == 0 {
					return pxAbortAll
				}
				r := matchPxGlob(parts, ci+1, text, false)
				if r != pxNoMatch && r != pxAbortToStarStar {
					return r
				}
				text = text[1:]
			}
		}
	}
	if len(text) == 0 {
		return pxMatched
	}
	return pxNoMatch
}

// matchesExact reports whether the pattern matches path as a whole.
func (p *pxPattern) matchesExact(path []byte) bool {
	return matchPxGlob(p.parts, 0, path, false) == pxMatched
}

// matches reports whether the pattern matches the entry at path ("/a/b",
// from the backup root); isDir says whether the entry is a folder (not
// following a link).
func (p *pxPattern) matches(path []byte, isDir bool) bool {
	if p.dirsOnly && !isDir {
		return false
	}
	if p.anchored {
		return p.matchesExact(path)
	}
	if len(path) == 0 {
		return false
	}
	for start := len(path) - 1; start >= 0; start-- {
		if path[start] == '/' && p.matchesExact(path[start+1:]) {
			return true
		}
	}
	return p.matchesExact(path)
}

// matchPxPatterns applies a pattern list: the last pattern that matches
// decides. It returns whether any matched and, if so, whether the entry is
// left out.
func matchPxPatterns(list []pxPattern, path string, isDir bool) (matched, excluded bool) {
	b := []byte(path)
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].matches(b, isDir) {
			return true, !list[i].include
		}
	}
	return false, false
}

// normalizePatternPath drops "." parts and resolves ".." parts of a pattern
// the way the official client does before reading it (pbs-client pxar
// tools.rs normalize_lexically): repeated slashes become one, a leading / and
// a trailing / are kept. It also reports whether anything changed.
func normalizePatternPath(p string) (string, bool) {
	trailing := strings.HasSuffix(p, "/")
	rooted := strings.HasPrefix(p, "/")
	var parts []string
	for _, part := range strings.Split(p, "/") {
		switch part {
		case "":
			continue
		case ".":
			continue
		case "..":
			if len(parts) > 0 {
				parts = parts[:len(parts)-1]
			}
			continue
		}
		parts = append(parts, part)
	}
	out := strings.Join(parts, "/")
	if rooted {
		out = "/" + out
	}
	if trailing && out != "" && !strings.HasSuffix(out, "/") {
		out += "/"
	}
	return out, out != p
}

// parseOfficialExclude reads one pattern given on the command line the way
// the official client reads --exclude: tidied up (see normalizePatternPath),
// then parsed. sanitized reports that "." or ".." parts were taken out, which
// the official client warns about.
func parseOfficialExclude(raw string) (p pxPattern, sanitized bool, err error) {
	norm, changed := normalizePatternPath(raw)
	p, err = parsePxPattern(norm, false)
	return p, changed, err
}

// CheckOfficialExclude says why raw is not a valid pattern in the official
// client's form, or returns nil.
func CheckOfficialExclude(raw string) error {
	_, _, err := parseOfficialExclude(raw)
	return err
}

// pxarExcludeLine reads one line of a .pxarexclude file found in the folder
// at relDir ("" for the backup root, else "sub/dir"), as create.rs
// read_pxar_excludes does. ok is false for a blank or comment line.
func pxarExcludeLine(line []byte, relDir string) (p pxPattern, sanitized, ok bool, err error) {
	line = bytes.TrimFunc(line, func(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' || r == '\v' })
	if len(line) == 0 || line[0] == '#' {
		return pxPattern{}, false, false, nil
	}
	include, anchored := false, false
	text := string(line)
	prefix := ""
	if relDir != "" {
		prefix = "/" + relDir
	}
	switch {
	case line[0] == '/':
		text, anchored = prefix+text, true
	case bytes.HasPrefix(line, []byte("!/")):
		text, include, anchored = prefix+text[1:], true, true
	case line[0] == '!':
		text, include = text[1:], true
	}
	norm, changed := normalizePatternPath(text)
	p, err = parsePxPattern(norm, include)
	if err != nil {
		return pxPattern{}, changed, false, err
	}
	p.anchored = anchored
	return p, changed, true, nil
}

// pxarExcludesCLI writes a pattern list as the official client records it in
// .pxarexclude-cli and in the prelude of a split archive
// (generate_pxar_excludes_cli): one pattern a line, ! before one that brings
// entries back, / after one for folders only.
func pxarExcludesCLI(list []pxPattern) []byte {
	var b bytes.Buffer
	for _, p := range list {
		if p.include {
			b.WriteByte('!')
		}
		b.WriteString(p.text)
		if p.dirsOnly && !p.anchored && b.Bytes()[b.Len()-1] != '/' {
			b.WriteByte('/')
		}
		b.WriteByte('\n')
	}
	return b.Bytes()
}

// PxarExcludeCLIName is the file at the root of an archive that holds the
// exclusion patterns it was made with (the official client's name).
const PxarExcludeCLIName = ".pxarexclude-cli"

// PxarExcludeName is the file that holds exclusion patterns for the folder
// it is in and the folders below.
const PxarExcludeName = ".pxarexclude"

// pxarPreludeJSON is the prelude of a split archive made with exclusion
// patterns: {"exclude-patterns":"<.pxarexclude-cli contents>"}, as create.rs
// PbsClientPrelude is written by serde_json (no HTML escaping).
func pxarPreludeJSON(patterns []byte) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(struct {
		ExcludePatterns string `json:"exclude-patterns"`
	}{string(patterns)}); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}
