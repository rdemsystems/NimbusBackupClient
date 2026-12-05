package pbscommon

import (
	"testing"
)

// The glob rules, from pathpatterns' own tests (src/pattern.rs test()) and
// git's wildmatch: * and ? stop at a slash, ** spans folders only as a whole
// path part, classes, ranges and negation.
func TestPxGlobMatches(t *testing.T) {
	cases := []struct {
		pattern, text string
		want          bool
	}{
		{"/hey/*/you", "/hey/asdf/you", true},
		{"/hey/*/you", "/hey/asdf/more/you", false},
		{"/hey/*/you", "/heyasdf/you", false},
		{"/hey/*/you", "/hey/you", false},
		{"/hey/*/you", "/hey//you", true},
		{"/hey/**/you", "/hey/asdf/you", true},
		{"/hey/**/you", "/hey/asdf/more/you", true},
		{"/hey/**/you", "/hey/you", true},
		{"/hey/**/you", "/hey/asdfyou", false},
		{"/he[yx]/**/you", "/hex/asdf/you", true},
		{"/he[yx]/**/you", "/hez/asdf/you", false},
		{"/he[^yx]/**/you", "/hey/asdf/you", false},
		{"/he[^yx]/**/you", "/hez/asdf/you", true},
		{"*.log", "a.log", true},
		{"*.log", "dir/a.log", false},
		{"*.LOG", "a.log", false}, // case sensitive
		{"a?c", "abc", true},
		{"a?c", "a/c", false},
		{"[a-c]x", "bx", true},
		{"[c-a]x", "bx", true}, // a reversed range is turned round
		{"[[:digit:]]*", "7up", true},
		{"[[:digit:]]*", "up", false},
		{`\*`, "*", true},
		{`\*`, "a", false},
		{"**", "a/b/c", true},
		{"a**b", "axb", true},  // not a whole path part: a plain *
		{"a**b", "a/b", false}, // so it does not cross a slash
		{"**/x", "x", true},
		{"**/x", "a/b/x", true},
	}
	for _, c := range cases {
		p, err := parsePxPattern(c.pattern, false)
		if err != nil {
			t.Errorf("%q: %v", c.pattern, err)
			continue
		}
		if got := p.matchesExact([]byte(c.text)); got != c.want {
			t.Errorf("%q against %q = %v, want %v", c.pattern, c.text, got, c.want)
		}
	}
}

// A pattern is tried against each end of the path (pathpatterns
// matches_path_suffix): "a/b" matches at any depth, "/a/b" only at the top,
// an anchored one only exactly, a trailing / only folders.
func TestPxPatternPathSuffix(t *testing.T) {
	cases := []struct {
		pattern  string
		anchored bool
		path     string
		isDir    bool
		want     bool
	}{
		{"noslash", false, "/noslash", false, true},
		{"noslash", false, "/foo/noslash", false, true},
		{"a/b", false, "/x/a/b", false, true},
		{"a/b", false, "/a/b", false, true},
		{"/slash", false, "/slash", false, true},
		{"/slash", false, "/foo/slash", false, false},
		{"/sub/x", true, "/sub/x", false, true},
		{"/sub/x", true, "/other/sub/x", false, false},
		{"logs/", false, "/logs", true, true},
		{"logs/", false, "/logs", false, false},
		{"lost+found", false, "/a/lost+found", true, true},
	}
	for _, c := range cases {
		p, err := parsePxPattern(c.pattern, false)
		if err != nil {
			t.Fatalf("%q: %v", c.pattern, err)
		}
		p.anchored = c.anchored
		if got := p.matches([]byte(c.path), c.isDir); got != c.want {
			t.Errorf("%q (anchored %v) against %q dir=%v = %v, want %v", c.pattern, c.anchored, c.path, c.isDir, got, c.want)
		}
	}
}

// The last pattern that matches decides, and ! brings back.
func TestPxPatternListLastWins(t *testing.T) {
	var list []pxPattern
	for _, raw := range []string{"*.tmp", "!keep.tmp"} {
		p, err := parsePxPattern(raw, false)
		if err != nil {
			t.Fatal(err)
		}
		list = append(list, p)
	}
	if m, ex := matchPxPatterns(list, "/a/x.tmp", false); !m || !ex {
		t.Errorf("x.tmp: matched %v excluded %v, want left out", m, ex)
	}
	if m, ex := matchPxPatterns(list, "/a/keep.tmp", false); !m || ex {
		t.Errorf("keep.tmp: matched %v excluded %v, want brought back", m, ex)
	}
	if m, _ := matchPxPatterns(list, "/a/x.txt", false); m {
		t.Errorf("x.txt matched")
	}
}

// Lines of a .pxarexclude file, as create.rs read_pxar_excludes reads them:
// comments and blank lines skipped, / anchored to the file's folder, !/ the
// same brought back, spaces around trimmed, . and .. taken out.
func TestPxarExcludeLines(t *testing.T) {
	cases := []struct {
		line, relDir string
		ok           bool
		text         string
		include      bool
		anchored     bool
		sanitized    bool
	}{
		{"# comment", "", false, "", false, false, false},
		{"   ", "", false, "", false, false, false},
		{"*.o", "src", true, "*.o", false, false, false},
		{"/build", "", true, "/build", false, true, false},
		{"/build", "src/lib", true, "/src/lib/build", false, true, false},
		{"!/build/keep", "src", true, "/src/build/keep", true, true, false},
		{"!keep.o", "src", true, "keep.o", true, false, false},
		{"  cache/  ", "", true, "cache", false, false, false},
		{"./a/../b", "", true, "b", false, false, true},
	}
	for _, c := range cases {
		p, sanitized, ok, err := pxarExcludeLine([]byte(c.line), c.relDir)
		if err != nil {
			t.Errorf("%q: %v", c.line, err)
			continue
		}
		if ok != c.ok {
			t.Errorf("%q: ok = %v, want %v", c.line, ok, c.ok)
			continue
		}
		if !ok {
			continue
		}
		if p.text != c.text || p.include != c.include || p.anchored != c.anchored || sanitized != c.sanitized {
			t.Errorf("%q in %q: got text %q include %v anchored %v sanitized %v; want %q %v %v %v",
				c.line, c.relDir, p.text, p.include, p.anchored, sanitized, c.text, c.include, c.anchored, c.sanitized)
		}
	}
	p, _, _, _ := pxarExcludeLine([]byte("cache/"), "")
	if !p.dirsOnly {
		t.Errorf("cache/ is not for folders only")
	}
}

// What .pxarexclude-cli and the prelude hold (generate_pxar_excludes_cli,
// PbsClientPrelude).
func TestPxarExcludesCLIAndPrelude(t *testing.T) {
	var list []pxPattern
	for _, raw := range []string{"*.tmp", "cache//", "!keep<&>", "./x/../y"} {
		p, _, err := parseOfficialExclude(raw)
		if err != nil {
			t.Fatal(err)
		}
		list = append(list, p)
	}
	got := string(pxarExcludesCLI(list))
	want := "*.tmp\ncache/\n!keep<&>\ny\n"
	if got != want {
		t.Errorf("cli contents = %q, want %q", got, want)
	}
	pre, err := pxarPreludeJSON([]byte(got))
	if err != nil {
		t.Fatal(err)
	}
	if string(pre) != `{"exclude-patterns":"*.tmp\ncache/\n!keep<&>\ny\n"}` {
		t.Errorf("prelude = %s", pre)
	}
}

func TestNormalizePatternPath(t *testing.T) {
	cases := map[string]string{
		"a/b":       "a/b",
		"a//b/":     "a/b/",
		"/a/./b":    "/a/b",
		"a/../../b": "b",
		"/../a":     "/a",
		"./":        "",
		"/":         "/",
	}
	for in, want := range cases {
		if got, _ := normalizePatternPath(in); got != want {
			t.Errorf("normalizePatternPath(%q) = %q, want %q", in, got, want)
		}
	}
}
