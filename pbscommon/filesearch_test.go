package pbscommon

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

type fakeSearchSource struct {
	snaps     []SearchSnapshot
	trees     map[string]*SearchTree // available cheaply
	slow      map[string]*SearchTree // only by assembling
	assembled int
	failWith  error
}

func skey(s SearchSnapshot) string { return fmt.Sprintf("%s@%d", s.BackupID, s.Time.Unix()) }

func (f *fakeSearchSource) Snapshots(prefix string) ([]SearchSnapshot, error) { return f.snaps, nil }
func (f *fakeSearchSource) Cached(s SearchSnapshot) (*SearchTree, bool) {
	t, ok := f.trees[skey(s)]
	return t, ok
}
func (f *fakeSearchSource) Assemble(s SearchSnapshot) (*SearchTree, error) {
	if f.failWith != nil {
		return nil, f.failWith
	}
	f.assembled++
	if t, ok := f.slow[skey(s)]; ok {
		return t, nil
	}
	return nil, errors.New("not there")
}

func tree(paths ...string) *SearchTree {
	t := &SearchTree{}
	for _, p := range paths {
		t.Entries = append(t.Entries, SearchEntry{Path: p, Size: 1})
	}
	return t
}

func TestRunFileSearchOrderPeriodAndAssembling(t *testing.T) {
	base := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	s1 := SearchSnapshot{BackupType: "host", BackupID: "PC", Time: base.Add(-72 * time.Hour)}
	s2 := SearchSnapshot{BackupType: "host", BackupID: "PC", Time: base}
	s3 := SearchSnapshot{BackupType: "host", BackupID: "PC", Time: base.Add(-24 * time.Hour)}
	src := &fakeSearchSource{
		snaps: []SearchSnapshot{s1, s2, s3},
		trees: map[string]*SearchTree{skey(s2): tree("d/Notes.txt", "d/other.bin")},
		slow:  map[string]*SearchTree{skey(s3): tree("d/old-notes.txt"), skey(s1): tree("d/notes.md")},
	}
	p := SearchParams{Query: "notes", Mode: SearchModeName}

	res, err := RunFileSearch(p, src)
	if err != nil || len(res.Hits) != 1 || res.SnapshotsSkipped != 2 || res.SnapshotsInRange != 3 || src.assembled != 0 {
		t.Fatalf("cached only: %+v %v", res, err)
	}
	if !res.Hits[0].FromCache || res.Hits[0].BackupType != "host" {
		t.Errorf("hit %+v", res.Hits[0])
	}

	p.AssembleMissing = true
	res, err = RunFileSearch(p, src)
	if err != nil || len(res.Hits) != 3 || res.SnapshotsAssembled != 2 {
		t.Fatalf("assembling: %+v %v", res, err)
	}
	for i := 1; i < len(res.Hits); i++ {
		if res.Hits[i-1].SnapshotTime < res.Hits[i].SnapshotTime {
			t.Errorf("not newest first: %+v", res.Hits)
		}
	}

	p.From, p.To = base.Add(-30*time.Hour), base.Add(-12*time.Hour)
	res, err = RunFileSearch(p, src)
	if err != nil || res.SnapshotsInRange != 1 || len(res.Hits) != 1 || res.Hits[0].Path != "d/old-notes.txt" {
		t.Fatalf("period: %+v %v", res, err)
	}
}

func TestRunFileSearchStopsAndFails(t *testing.T) {
	s := SearchSnapshot{BackupID: "PC", Time: time.Now()}
	src := &fakeSearchSource{snaps: []SearchSnapshot{s}, trees: map[string]*SearchTree{skey(s): tree("a/x.txt")}}

	if _, err := RunFileSearch(SearchParams{Query: "  "}, src); err == nil {
		t.Error("a blank query was taken")
	}
	if _, err := RunFileSearch(SearchParams{Query: "(", Mode: SearchModeRegex}, src); err == nil {
		t.Error("a bad regular expression was taken")
	}
	res, err := RunFileSearch(SearchParams{Query: "x", Cancelled: func() bool { return true }}, src)
	if err != nil || !res.Cancelled || len(res.Hits) != 0 {
		t.Errorf("cancel: %+v %v", res, err)
	}

	// A snapshot that fails to assemble is skipped, unless the error is fatal.
	src = &fakeSearchSource{snaps: []SearchSnapshot{s}, failWith: errors.New("boom")}
	res, err = RunFileSearch(SearchParams{Query: "x", AssembleMissing: true}, src)
	if err != nil || res.SnapshotsSkipped != 1 {
		t.Errorf("failed assemble: %+v %v", res, err)
	}
	_, err = RunFileSearch(SearchParams{Query: "x", AssembleMissing: true, Fatal: func(error) bool { return true }}, src)
	if err == nil || err.Error() != "boom" {
		t.Errorf("fatal: %v", err)
	}
}

func TestRunFileSearchCapsTheResults(t *testing.T) {
	s := SearchSnapshot{BackupID: "PC", Time: time.Now()}
	big := &SearchTree{}
	for i := 0; i < MaxSearchHits+50; i++ {
		big.Entries = append(big.Entries, SearchEntry{Path: fmt.Sprintf("d/f%d.txt", i)})
	}
	src := &fakeSearchSource{snaps: []SearchSnapshot{s}, trees: map[string]*SearchTree{skey(s): big}}
	res, err := RunFileSearch(SearchParams{Query: ".txt"}, src)
	if err != nil || !res.Truncated || len(res.Hits) != MaxSearchHits {
		t.Fatalf("cap: %d hits truncated=%v err=%v", len(res.Hits), res.Truncated, err)
	}
}

func TestBuildSearchMatcherModes(t *testing.T) {
	cases := []struct {
		mode  SearchMatchMode
		query string
		path  string
		want  bool
	}{
		{SearchModeName, "report", "a/b/Annual REPORT.doc", true},
		{SearchModeName, "report", "report/b/other.doc", false}, // the folder is not the name
		{SearchModeName, "*.TXT", "a/b/c.txt", true},
		{SearchModePath, "a/b", "x/a/B/c.txt", true},
		{SearchModePath, "etc/*/config", "etc/ssh/config", true},
		{SearchModeRegex, `^v[0-9]+\.`, "d/V12.txt", true},
		{SearchModeRegex, `^v[0-9]+\.`, "d/x/v.txt", false},
		{"", "notes", "d/MyNotes", true},
	}
	for _, c := range cases {
		m, err := BuildSearchMatcher(c.mode, c.query)
		if err != nil {
			t.Fatalf("%v %q: %v", c.mode, c.query, err)
		}
		if got := m(c.path); got != c.want {
			t.Errorf("%v %q on %q = %v, want %v", c.mode, c.query, c.path, got, c.want)
		}
	}
	if _, err := BuildSearchMatcher("nope", "x"); err == nil {
		t.Error("an unknown mode was taken")
	}
}

func TestJoinOriginPath(t *testing.T) {
	win := &BackupMeta{OriginalPath: `C:\Data\Docs`, OS: "windows"}
	if got := JoinOriginPath(win, "Docs/a/b.txt"); got != `C:\Data\Docs\a\b.txt` {
		t.Errorf("windows: %q", got)
	}
	if got := JoinOriginPath(win, "Docs"); got != `C:\Data\Docs` {
		t.Errorf("the folder itself: %q", got)
	}
	if got := JoinOriginPath(nil, "x"); got != "" {
		t.Errorf("no meta: %q", got)
	}
	if OriginalFolderName(`C:\`) != "" || OriginalFolderName("/srv/backup/") != "backup" {
		t.Error("OriginalFolderName")
	}
}
