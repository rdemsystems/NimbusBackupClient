package tui

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"pbscommon"
)

// The search is opened from the first step of Restore, finds the file in the
// demo's backups (one of them encrypted, so the passphrase is asked for), and a
// result goes straight to the destination step with that file ticked.
func TestSearchFindsAFileAndGoesToTheDestination(t *testing.T) {
	be := &recordingBackend{demoBackend: newDemoBackend(), jobs: make(chan RestoreJob, 1)}
	h := newHarnessWith(t, be, 140, 46)
	h.typ('6')
	h.waitFor("host/DESKTOP-01")
	h.typ('/')
	h.waitFor("Search the backups for a file")
	h.typeText("invoice-2026-10")
	h.key(tcell.KeyEnter, 0)
	h.waitFor("Encrypted backup")
	h.typeText("demo-pass")
	h.key(tcell.KeyEnter, 0)
	h.waitFor("found in")
	s := h.screen()
	for _, want := range []string{"invoice-2026-10.pdf", "DESKTOP-01-photos", "Documents/Finance"} {
		if !strings.Contains(s, want) {
			t.Errorf("the results lack %q:\n%s", want, s)
		}
	}
	h.key(tcell.KeyEnter, 0) // the first result: the newest snapshot
	h.waitFor("Put the files")
	want := []string{"backup.pxar.didx/Documents/Finance/invoice-2026-10.pdf"}
	if got := h.a.rs.tickedPaths(); !reflect.DeepEqual(got, want) {
		t.Fatalf("ticked %q, want %q", got, want)
	}
	var id string
	h.onUI(func() { id = h.a.rs.snap.BackupID })
	if id != "DESKTOP-01" {
		t.Fatalf("snapshot of %q, want DESKTOP-01", id)
	}
	// The ordinary restore goes on from there.
	h.onUI(func() { h.a.rs.dest.SetText(t.TempDir()) })
	h.onUI(h.a.rs.start)
	job := <-be.jobs
	if !reflect.DeepEqual(job.Includes, want) {
		t.Fatalf("includes %q", job.Includes)
	}
	h.waitFor("Restore finished")
}

func TestSearchChecksTheFormAndClosesWithEsc(t *testing.T) {
	h := newHarness(t, 140, 46)
	h.typ('6')
	h.waitFor("host/DESKTOP-01")
	h.typ('f')
	h.waitFor("Search the backups for a file")
	h.key(tcell.KeyEnter, 0) // nothing typed
	h.waitFor("type what to search for")
	h.onUI(func() {
		s := h.a.rs.srch
		s.query.SetText("x")
		s.from.SetText("yesterday")
		s.start()
	})
	h.waitFor("is not a day")
	h.onUI(func() { h.a.app.SetFocus(h.a.rs.srch.form) })
	h.key(tcell.KeyEscape, 0)
	h.typ('q') // the window's own keys work again, and q quits it
	select {
	case <-h.done:
	case <-time.After(3 * time.Second):
		t.Fatal("Esc did not close the search")
	}
}

func TestSearchSaysWhenNothingIsFound(t *testing.T) {
	h := newHarness(t, 140, 46)
	h.typ('6')
	h.waitFor("host/DESKTOP-01")
	h.typ('/')
	h.waitFor("Search the backups for a file")
	// The disk image backup holds no files, so only it is named: nothing to find.
	h.onUI(func() {
		s := h.a.rs.srch
		s.query.SetText("no-such-file")
		s.prefix.SetText("DESKTOP-01-disk")
		s.start()
	})
	h.waitFor("Nothing found")
}

func TestParseSearchDay(t *testing.T) {
	if d, err := parseSearchDay("  ", false); err != nil || !d.IsZero() {
		t.Fatalf("empty: %v %v", d, err)
	}
	from, err := parseSearchDay("2026-03-01", false)
	if err != nil || from.Format("2006-01-02 15:04:05") != "2026-03-01 00:00:00" {
		t.Fatalf("from: %v %v", from, err)
	}
	to, err := parseSearchDay("2026-03-01", true)
	if err != nil || to.Format("2006-01-02 15:04:05") != "2026-03-01 23:59:59" {
		t.Fatalf("to: %v %v", to, err)
	}
	if _, err := parseSearchDay("1/3/2026", false); err == nil {
		t.Fatal("a day written another way was taken")
	}
}

func TestSearchTextHelpers(t *testing.T) {
	if got := hitName(pbscommon.SearchHit{Path: "docs.pxar.didx/a/b.txt"}); got != "a/b.txt" {
		t.Errorf("hitName %q", got)
	}
	if got := hitName(pbscommon.SearchHit{Path: "a/b.txt"}); got != "a/b.txt" {
		t.Errorf("hitName without an archive %q", got)
	}
	if got := hitName(pbscommon.SearchHit{Path: "x.pxar.didx/b.txt", OriginPath: `C:\Data\b.txt`}); got != `C:\Data\b.txt` {
		t.Errorf("hitName origin %q", got)
	}
	sum := searchSummary(&pbscommon.SearchResult{SnapshotsInRange: 5, SnapshotsSearched: 3, SnapshotsSkipped: 2, Truncated: true})
	for _, want := range []string{"Nothing found in 3 of 5", "2 snapshots have no file list", "Stopped at 5000"} {
		if !strings.Contains(sum, want) {
			t.Errorf("summary lacks %q: %s", want, sum)
		}
	}
	now := time.Now()
	snaps := []SnapshotInfo{{Time: now}, {Time: now.Add(-24 * time.Hour)}}
	if s, ok := closestSnapshot(snaps, now.Add(-24*time.Hour).Unix()); !ok || !s.Time.Equal(snaps[1].Time) {
		t.Errorf("closestSnapshot %v %v", s, ok)
	}
	if _, ok := closestSnapshot(snaps, now.Add(-5*time.Hour).Unix()); ok {
		t.Error("a snapshot hours away was taken")
	}
}

// The search source reads a snapshot's catalog, and one without a catalog only
// when asked to; a key that needs its passphrase ends the search with that error.
func TestCatalogSearchSource(t *testing.T) {
	t0 := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	withCat := SnapshotInfo{Type: "host", BackupID: "PC", Time: t0, Archives: []string{"d.pxar.didx"}, HasCatalog: true}
	noCat := SnapshotInfo{Type: "host", BackupID: "PC", Time: t0.Add(-48 * time.Hour), Archives: []string{"d.pxar.didx"}}
	other := SnapshotInfo{Type: "host", BackupID: "SERVER", Time: t0, Archives: []string{"d.pxar.didx"}, HasCatalog: true}
	walked := 0
	newSrc := func() *catalogSearchSource {
		return &catalogSearchSource{
			list: func() ([]SnapshotInfo, error) { return []SnapshotInfo{withCat, noCat, other}, nil },
			catalog: func(s SnapshotInfo) ([]CatalogItem, error) {
				return []CatalogItem{{Path: "d.pxar.didx", Dir: true}, {Path: "d.pxar.didx/a/Report.TXT", Size: 5}}, nil
			},
			walk: func(s SnapshotInfo) ([]CatalogItem, error) {
				walked++
				return []CatalogItem{{Path: "d.pxar.didx/old/report-old.txt"}}, nil
			},
		}
	}
	req := SearchRequest{Query: "report", Mode: pbscommon.SearchModeName, HostPrefix: "PC"}

	res, err := newSrc().run(req, nil, nil)
	if err != nil || len(res.Hits) != 1 || res.SnapshotsSkipped != 1 || res.SnapshotsInRange != 2 || walked != 0 {
		t.Fatalf("without assembling: %+v %v walked=%d", res, err, walked)
	}
	if h := res.Hits[0]; h.BackupID != "PC" || h.Path != "d.pxar.didx/a/Report.TXT" || h.BackupType != "host" {
		t.Fatalf("hit %+v", h)
	}

	req.AssembleMissing = true
	res, err = newSrc().run(req, nil, nil)
	if err != nil || len(res.Hits) != 2 || res.SnapshotsAssembled != 1 || walked != 1 {
		t.Fatalf("assembling: %+v %v walked=%d", res, err, walked)
	}
	if res.Hits[0].SnapshotTime < res.Hits[1].SnapshotTime {
		t.Error("the newest snapshot is not first")
	}

	req.From = t0.Add(-24 * time.Hour)
	res, err = newSrc().run(req, nil, nil)
	if err != nil || len(res.Hits) != 1 || res.SnapshotsInRange != 1 {
		t.Fatalf("period: %+v %v", res, err)
	}

	src := newSrc()
	src.catalog = func(SnapshotInfo) ([]CatalogItem, error) { return nil, ErrNeedPassphrase }
	if _, err := src.run(req, nil, nil); !errors.Is(err, ErrNeedPassphrase) {
		t.Fatalf("a key that needs its passphrase: %v", err)
	}
}
