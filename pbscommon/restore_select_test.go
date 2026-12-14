package pbscommon

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// The selection of a restore by pattern (restore_patterns.go) against the one
// that kept every entry in memory, before issue #180: refSelect and
// refSelectInArchives are that one, as it was.

type patternEntry struct {
	Path  string
	IsDir bool
}

// entryList is a tree as a list, each folder followed by what is in it.
type entryList []patternEntry

func (l entryList) each(add func(path string, isDir bool)) {
	for _, e := range l {
		add(e.Path, e.IsDir)
	}
}

func (l entryList) walk(add func(path string, isDir bool)) error {
	l.each(add)
	return nil
}

// byLevel is the list as the app's and the text window's trees gave it before:
// level by level.
func (l entryList) byLevel() entryList {
	children := map[string]entryList{}
	for _, e := range l {
		parent := ""
		if i := strings.LastIndexByte(e.Path, '/'); i >= 0 {
			parent = e.Path[:i]
		}
		children[parent] = append(children[parent], e)
	}
	var out entryList
	for queue := []string{""}; len(queue) > 0; queue = queue[1:] {
		for _, e := range children[queue[0]] {
			out = append(out, e)
			if e.IsDir {
				queue = append(queue, e.Path)
			}
		}
	}
	return out
}

func refMatches(m RestorePattern, p string, isDir bool) bool {
	if m.dirOnly && !isDir {
		return false
	}
	segs := strings.Split(p, "/")
	if m.anchored {
		return matchPatternSegs(m.parts, segs)
	}
	return matchPatternSegs(m.parts, segs[len(segs)-1:])
}

func refSelect(entries entryList, pats []RestorePattern) []string {
	state := map[string]bool{"": false}
	full := map[string]bool{}
	var order entryList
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
			if refMatches(m, p, e.IsDir) {
				in = !m.exclude
			}
		}
		state[p] = in
		order = append(order, patternEntry{Path: p, IsDir: e.IsDir})
	}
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
			continue
		}
		out = append(out, e.Path)
	}
	return out
}

func refSelectInArchives(entries entryList, patterns []string) []string {
	pats := ParseRestorePatterns(patterns)
	if len(pats) == 0 {
		return nil
	}
	byTop := map[string]entryList{}
	var tops []string
	for _, e := range entries {
		p := strings.Trim(e.Path, "/")
		top, rest, _ := strings.Cut(p, "/")
		if _, ok := byTop[top]; !ok {
			byTop[top] = nil
			tops = append(tops, top)
		}
		if rest != "" {
			byTop[top] = append(byTop[top], patternEntry{Path: rest, IsDir: e.IsDir})
		}
	}
	var out []string
	for _, top := range tops {
		for _, p := range refSelect(byTop[top], pats) {
			out = append(out, top+"/"+p)
		}
	}
	return out
}

var selectNames = []string{"a", "A", "b", "etc", "Etc", "ETC", "cache", "Cache", "x.conf", "X.CONF", "y.conf", "t.tmp",
	"T.TMP", "00 Finance", "00 finance", "n[1]", "a-b", "a b", "deep", ".ssh", "id", "ümlaut.txt"}

// randomTree is a tree of random shape, in an archive's order.
func randomTree(r *rand.Rand, prefix string, depth int, out entryList) entryList {
	for _, i := range r.Perm(len(selectNames))[:r.Intn(7)] {
		p := joinArchivePath(prefix, selectNames[i])
		dir := r.Intn(5) < 3 && depth < 6
		out = append(out, patternEntry{p, dir})
		if dir {
			out = randomTree(r, p, depth+1, out)
		}
	}
	return out
}

var selectPatterns = []string{"*.conf", "*.CONF", "!*.conf", "*.tmp", "!*.tmp", "/00*", "!/00*/a", "/00*/", "etc", "/etc", "!etc",
	"etc/", "!cache/", "cache/", "**", "!**", "**/deep/**", "!**/deep/**", "etc/**", "!etc/**/a", "a/*", "!a/*", "a/**/x.conf",
	"/*/*", "!/*/*/", "n[[]1]", "[a-c]", "!?", "nothing*here", "*", "!.ssh/", ".ssh/*", " ", "A/b/*", "!*/*/id", "\\etc\\*", "[", "a b*"}

func randomPatterns(r *rand.Rand) []string {
	pats := make([]string, 1+r.Intn(4))
	for i := range pats {
		pats[i] = selectPatterns[r.Intn(len(selectPatterns))]
	}
	return pats
}

// TestSelectionAsBefore: whatever the tree and the patterns, the same paths in
// the same order as the selection that kept every entry.
func TestSelectionAsBefore(t *testing.T) {
	r := rand.New(rand.NewSource(180))
	runs, some, parts := 8000, 0, 0
	if testing.Short() {
		runs = 2000
	}
	for i := 0; i < runs; i++ {
		tree := randomTree(r, "", 0, nil)
		pats := randomPatterns(r)
		want := refSelect(tree, ParseRestorePatterns(pats))
		got, err := SelectByRestorePatterns(tree.walk, ParseRestorePatterns(pats))
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("patterns %q on\n%v\ngot  %q %v\nwant %q", pats, tree, got, err, want)
		}
		if len(got) > 0 {
			some++
		}
		if len(got) > 5 {
			parts++
		}
		want = refSelectInArchives(tree.byLevel(), pats)
		if got := SelectInArchives(tree.each, pats); !reflect.DeepEqual(got, want) {
			t.Fatalf("in archives, patterns %q on\n%v\ngot  %q\nwant %q", pats, tree, got, want)
		}
	}
	if some < runs/3 || parts < runs/50 {
		t.Fatalf("too few selections to mean anything: %d of %d, %d of more than 5 paths", some, runs, parts)
	}
}

// TestSelectionWalkError: an entry list that fails gives its error and no
// selection, so that half a listing is never taken for the whole.
func TestSelectionWalkError(t *testing.T) {
	broken := errors.New("broken")
	got, err := RestoreSelection([]string{"*.conf"}, func(add func(string, bool)) error {
		add("x.conf", false)
		return broken
	})
	if got != nil || !errors.Is(err, broken) {
		t.Fatalf("got %q %v", got, err)
	}
	// A pattern that matches nothing is no error here: the callers say so.
	got, err = RestoreSelection([]string{"nothing*"}, entryList{{"a", false}}.walk)
	if got != nil || err != nil {
		t.Fatalf("no match: %q %v", got, err)
	}
}

// TestSelectionFromCatalogAndArchive: a real archive with a hard link, names
// that differ in case where the disk keeps them apart, and an empty folder.
// Its catalog and the archive itself give the same selection, and the one
// made before.
func TestSelectionFromCatalogAndArchive(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{"etc/hosts", "etc/app/a.conf", "etc/app/b.txt", "home/u/x.conf", "home/u/.ssh/id", "Etc2/X.conf", "top.conf"} {
		p := filepath.Join(root, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(root, "empty.conf"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(root, "etc", "app", "a.conf"), filepath.Join(root, "home", "link.conf")); err != nil {
		t.Logf("no hard link here: %v", err)
	}
	_ = os.WriteFile(filepath.Join(root, "etc", "HOSTS"), []byte("other case"), 0o644)
	pxar, catalog := writeTestArchive(t, root, false)

	listed, err := NewPXARReader(pxar).ListEntries()
	if err != nil {
		t.Fatal(err)
	}
	var list, catList entryList
	for _, e := range listed {
		list = append(list, patternEntry{e.Path, e.IsDir})
	}
	fromArchive := func(add func(string, bool)) error {
		return NewPXARReader(pxar).EachEntryLazy(func(e PXARTreeEntry) error { add(e.Path, e.IsDir); return nil })
	}
	const top = "backup.pxar.didx/"
	fromCatalog := func(add func(string, bool)) error {
		return WalkCatalog(bytes.NewReader(catalog), int64(len(catalog)), "backup.pxar.didx", func(e CatalogEntry) error {
			if p, ok := strings.CutPrefix(e.Path, top); ok {
				add(p, e.IsDir)
			}
			return nil
		})
	}
	entries, err := refParseCatalog(catalog)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if p, ok := strings.CutPrefix(e.Path, top); ok {
			catList = append(catList, patternEntry{p, e.IsDir})
		}
	}
	for _, pats := range [][]string{{"*.conf"}, {"*.CONF"}, {"/etc*"}, {"/Etc*"}, {"home/*"}, {"etc/**", "!*.conf"}, {"**", "!link.conf"}, {"hosts*"}, {"H*"}, {"*.conf/"}, {"none*"}} {
		for _, c := range []struct {
			name string
			walk EntryWalk
			list entryList
		}{{"archive", fromArchive, list}, {"catalog", fromCatalog, catList}} {
			got, err := RestoreSelection(pats, c.walk)
			if want := refSelect(c.list, ParseRestorePatterns(pats)); err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("%s, %q: got %q %v, want %q", c.name, pats, got, err, want)
			}
		}
	}
}

// TestSelectionMemory: selecting one folder of a large catalog needs the
// memory of the selection, not of the catalog: here 400,000 files, whose
// entries alone took over 60 MiB, in under 8 MiB of live heap.
func TestSelectionMemory(t *testing.T) {
	oldAt, oldDir := CatalogSpillAt, RestoreSpillDir
	CatalogSpillAt, RestoreSpillDir = 1<<20, t.TempDir()
	t.Cleanup(func() { CatalogSpillAt, RestoreSpillDir = oldAt, oldDir })
	const dirs, perDir = 2000, 200
	c := &testCatalog{buf: append([]byte{}, catalog_magic...)}
	starts := make([]uint64, dirs)
	for d := range starts {
		var body []byte
		for f := 0; f < perDir; f++ {
			body = append(body, catalogItem('f', fmt.Sprintf("A file with a long enough name %06d.docx", f), 100, 1700000000)...)
		}
		starts[d] = c.table(body, perDir)
	}
	start := uint64(len(c.buf))
	var body []byte
	for d, s := range starts {
		body = append(body, catalogItem('d', fmt.Sprintf("%04d project", d), start-s)...)
	}
	root := c.table(body, dirs)
	data := c.finish(catalogItem('d', "backup.mpxar.didx", uint64(len(c.buf))-root), 1)

	live := func() uint64 {
		runtime.GC()
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		return ms.HeapAlloc
	}
	for _, c := range []struct {
		pats []string
		want int
	}{
		{[]string{"/0007*"}, 1},                  // one folder
		{[]string{"/0007*", "!*0199.docx"}, 199}, // its files but one
		{[]string{"**"}, dirs},                   // everything, folder by folder
		{[]string{"**", "!none"}, dirs},          // the same, only known to be whole at the end of each
		{[]string{"nothing*"}, 0},
	} {
		base := live()
		local, done, err := localCatalog(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		n, peak := 0, uint64(0)
		got, err := RestoreSelection(c.pats, func(add func(string, bool)) error {
			return WalkCatalog(local, int64(len(data)), "backup.mpxar.didx", func(e CatalogEntry) error {
				if p, ok := strings.CutPrefix(e.Path, "backup.mpxar.didx/"); ok {
					add(p, e.IsDir)
				}
				if n++; n%40000 == 0 {
					peak = max(peak, live())
				}
				return nil
			})
		})
		done()
		if err != nil || len(got) != c.want {
			t.Fatalf("%q: %d paths, want %d (%v)", c.pats, len(got), c.want, err)
		}
		if n != 1+dirs*(1+perDir) {
			t.Fatalf("%q: %d entries walked", c.pats, n)
		}
		if peak > base+8<<20 {
			t.Errorf("%q: %d KiB of live heap during the selection", c.pats, (peak-base)>>10)
		}
		t.Logf("%q: live heap during the selection %+d KiB, catalog %d KiB", c.pats, (int64(peak)-int64(base))>>10, len(data)>>10)
	}
	runtime.KeepAlive(data)
}
