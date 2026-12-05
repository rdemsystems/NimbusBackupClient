package tui

import (
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"pbscommon"
)

// The Search screen of Restore: find a file in all the snapshots of a server
// (the same search as the desktop app's, pbscommon/filesearch.go), pick a
// result and go straight to the destination step with that file ticked. It is
// opened from the first step of Restore with / and shows over it.

var searchModeChoices = []struct {
	label string
	mode  pbscommon.SearchMatchMode
}{
	{"Part of the file name (* and ? work)", pbscommon.SearchModeName},
	{"Part of the whole path (* and ? work)", pbscommon.SearchModePath},
	{"Regular expression on the file name", pbscommon.SearchModeRegex},
}

// searchView is the open search. Its fields are only used on the window's loop.
type searchView struct {
	r       *restoreView
	form    *tview.Form
	table   *tview.Table
	status  *tview.TextView
	query   *tview.InputField
	mode    *tview.DropDown
	prefix  *tview.InputField
	from    *tview.InputField
	to      *tview.InputField
	slow    *tview.Checkbox
	hits    []pbscommon.SearchHit
	pass    string // the key's passphrase, once asked for
	running bool
	stop    *atomic.Bool
	closed  bool
}

// openSearch shows the search over the Restore screen.
func (r *restoreView) openSearch() {
	a := r.a
	if a.modal || a.tab != 5 {
		return
	}
	if _, ok := a.be.(searchBackend); !ok {
		a.errorBox("This window cannot search the backups.")
		return
	}
	s := &searchView{r: r, stop: &atomic.Bool{}}
	r.srch = s

	s.query = tview.NewInputField().SetLabel("Search for ").SetFieldWidth(40)
	labels := make([]string, len(searchModeChoices))
	for i, c := range searchModeChoices {
		labels[i] = c.label
	}
	s.mode = tview.NewDropDown().SetLabel("Match ").SetOptions(labels, nil).SetCurrentOption(0)
	s.prefix = tview.NewInputField().SetLabel("Backup name contains ").SetFieldWidth(30)
	s.from = tview.NewInputField().SetLabel("From day ").SetFieldWidth(12).SetPlaceholder("YYYY-MM-DD")
	s.to = tview.NewInputField().SetLabel("To day ").SetFieldWidth(12).SetPlaceholder("YYYY-MM-DD")
	s.slow = tview.NewCheckbox().SetLabel("Also read snapshots with no file list (slow) ")

	s.form = styleForm(tview.NewForm())
	s.form.SetTitle(" Search the backups for a file ")
	s.form.AddFormItem(s.query).AddFormItem(s.mode).AddFormItem(s.prefix).AddFormItem(s.from).AddFormItem(s.to).AddFormItem(s.slow)
	s.form.AddButton("Search", s.start).AddButton("Close", s.close)
	s.query.SetDoneFunc(func(k tcell.Key) {
		if k == tcell.KeyEnter {
			r.later(s.start)
		}
	})
	s.form.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev.Key() == tcell.KeyEscape {
			s.close()
			return nil
		}
		return ev
	})

	s.table = newTable()
	s.table.SetTitle(" Found ").SetTitleAlign(tview.AlignLeft)
	header(s.table, "Taken", "Backup", "File", "Size")
	s.table.SetSelectedFunc(func(row, _ int) { s.pick(row) })
	s.table.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		switch ev.Key() {
		case tcell.KeyEscape, tcell.KeyLeft:
			a.app.SetFocus(s.form)
			return nil
		case tcell.KeyRight:
			if row, _ := s.table.GetSelection(); row > 0 {
				s.pick(row)
			}
			return nil
		}
		return ev
	})
	s.status = tview.NewTextView().SetDynamicColors(true)
	s.setStatus(tag(colDim) + "Search is across every snapshot of the server chosen on the first step. Enter on a result restores it.")

	box := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(s.form, 15, 0, true).
		AddItem(s.table, 0, 1, false).
		AddItem(s.status, 2, 0, false)
	outer := tview.NewFlex().AddItem(nil, 1, 0, false).AddItem(box, 0, 1, true).AddItem(nil, 1, 0, false)
	a.modal = true
	a.pages.AddPage("search", outer, true, true)
	a.app.SetFocus(s.query)
}

func (s *searchView) setStatus(text string) { s.status.SetText(text) }

// close leaves the search; one that is still running is stopped.
func (s *searchView) close() {
	if s.closed {
		return
	}
	s.closed = true
	s.stop.Store(true)
	a := s.r.a
	a.pages.RemovePage("search")
	a.modal = false
	s.r.srch = nil
	a.app.SetFocus(s.r.groupsTable)
}

// parseSearchDay reads a day typed as YYYY-MM-DD; "" is no limit. An end day
// runs to the end of that day.
func parseSearchDay(text string, end bool) (time.Time, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return time.Time{}, nil
	}
	t, err := time.ParseInLocation("2006-01-02", text, time.Local)
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is not a day: write it as YYYY-MM-DD, for example 2026-03-01", text)
	}
	if end {
		t = t.Add(24*time.Hour - time.Second)
	}
	return t, nil
}

// request reads the form.
func (s *searchView) request() (SearchRequest, error) {
	var req SearchRequest
	req.Query = strings.TrimSpace(s.query.GetText())
	if req.Query == "" {
		return req, errors.New("type what to search for")
	}
	i, _ := s.mode.GetCurrentOption()
	if i < 0 || i >= len(searchModeChoices) {
		i = 0
	}
	req.Mode = searchModeChoices[i].mode
	if _, err := pbscommon.BuildSearchMatcher(req.Mode, req.Query); err != nil {
		return req, err
	}
	req.HostPrefix = strings.TrimSpace(s.prefix.GetText())
	var err error
	if req.From, err = parseSearchDay(s.from.GetText(), false); err != nil {
		return req, err
	}
	if req.To, err = parseSearchDay(s.to.GetText(), true); err != nil {
		return req, err
	}
	if !req.From.IsZero() && !req.To.IsZero() && req.From.After(req.To) {
		return req, errors.New("the From day is after the To day")
	}
	req.AssembleMissing = s.slow.IsChecked()
	req.Passphrase = s.pass
	return req, nil
}

// start runs the search on the form as it is.
func (s *searchView) start() {
	if s.running || s.closed {
		return
	}
	req, err := s.request()
	if err != nil {
		s.setStatus(tag(colErr) + tview.Escape(err.Error()))
		return
	}
	be := s.r.a.be.(searchBackend)
	srv := s.r.serverID()
	s.running = true
	s.stop.Store(false)
	stop := s.stop
	s.hits = nil
	s.table.Clear()
	header(s.table, "Taken", "Backup", "File", "Size")
	s.setStatus(tag(colHead) + "Searching ...")
	a := s.r.a
	go func() {
		progress := func(_ float64, msg string) {
			a.app.QueueUpdateDraw(func() {
				if !s.closed && s.running {
					s.setStatus(tag(colHead) + tview.Escape(msg))
				}
			})
		}
		res, err := be.SearchFiles(srv, req, progress, stop.Load)
		a.app.QueueUpdateDraw(func() {
			s.running = false
			if s.closed {
				return
			}
			s.finish(res, err)
		})
	}()
}

// finish shows what a search found.
func (s *searchView) finish(res *pbscommon.SearchResult, err error) {
	switch {
	case isPassphraseErr(err):
		note := ""
		if !errors.Is(err, ErrNeedPassphrase) {
			note = "That passphrase did not unlock the key. Try again."
		}
		s.setStatus(tag(colWarn) + "Some backups are encrypted: the key's passphrase is needed.")
		s.askPassphrase(note)
		return
	case err != nil:
		s.setStatus(tag(colErr) + tview.Escape(describeErr(err)))
		return
	}
	s.hits = res.Hits
	s.table.Clear()
	header(s.table, "Taken", "Backup", "File", "Size")
	for i, h := range res.Hits {
		size := ""
		if !h.IsDir {
			size = human(float64(h.Size))
		}
		s.table.SetCell(i+1, 0, cell(time.Unix(h.SnapshotTime, 0).Format("Mon 2 Jan 2006 15:04"), colDim))
		s.table.SetCell(i+1, 1, cell(h.BackupID, colText))
		s.table.SetCell(i+1, 2, cell(hitName(h), colText))
		s.table.SetCell(i+1, 3, cell(size, colDim))
	}
	s.setStatus(searchSummary(res))
	if len(res.Hits) > 0 {
		selectTop(s.table)
		s.r.a.app.SetFocus(s.table)
	}
}

// hitName is how a found file is shown: its place in the backup, without the
// archive's name that starts a catalog path.
func hitName(h pbscommon.SearchHit) string {
	if h.OriginPath != "" {
		return h.OriginPath
	}
	if i := strings.Index(h.Path, "/"); i >= 0 && isDataArchive(h.Path[:i]) {
		return h.Path[i+1:]
	}
	return h.Path
}

// searchSummary says what a search covered, and what it did not.
func searchSummary(res *pbscommon.SearchResult) string {
	var b strings.Builder
	switch {
	case len(res.Hits) == 0:
		fmt.Fprintf(&b, "%sNothing found", tag(colWarn))
	default:
		fmt.Fprintf(&b, "%s%d found", tag(colOK), len(res.Hits))
	}
	fmt.Fprintf(&b, " in %d of %d snapshots.[-]", res.SnapshotsSearched, res.SnapshotsInRange)
	if res.SnapshotsInRange == 0 {
		b.WriteString(" No snapshot is in that period: widen the days.")
	}
	if res.Truncated {
		fmt.Fprintf(&b, " Stopped at %d results: narrow the search.", pbscommon.MaxSearchHits)
	}
	if res.Cancelled {
		b.WriteString(" Stopped before the end.")
	}
	if res.SnapshotsSkipped > 0 {
		fmt.Fprintf(&b, " %d snapshots have no file list and were left out: tick \"Also read snapshots with no file list\" to include them.", res.SnapshotsSkipped)
	}
	return b.String()
}

// askPassphrase asks for the key's passphrase over the search and searches
// again with it.
func (s *searchView) askPassphrase(note string) {
	a := s.r.a
	field := tview.NewInputField().SetLabel("Passphrase ").SetFieldWidth(40).SetMaskCharacter('*')
	form := styleForm(tview.NewForm()).AddFormItem(field)
	text := "A backup is encrypted. Enter the passphrase of the key."
	if note != "" {
		text = note
	}
	addHint(form, tag(colDim)+text, 2)
	form.SetTitle(" Encrypted backup ")
	closeAsk := func() {
		a.pages.RemovePage("searchpass")
		a.app.SetFocus(s.form)
	}
	unlock := func() {
		p := field.GetText()
		closeAsk()
		if p == "" {
			return
		}
		s.pass = p
		s.start()
	}
	form.AddButton("Unlock", unlock)
	form.AddButton("Cancel", closeAsk)
	field.SetDoneFunc(func(k tcell.Key) {
		if k == tcell.KeyEnter {
			// After the form has handled Enter itself, as in the pattern field.
			s.r.later(unlock)
		}
	})
	form.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev.Key() == tcell.KeyEscape {
			closeAsk()
			return nil
		}
		return ev
	})
	box := tview.NewFlex().AddItem(nil, 0, 1, false).
		AddItem(tview.NewFlex().SetDirection(tview.FlexRow).AddItem(nil, 0, 1, false).AddItem(form, 11, 0, true).AddItem(nil, 0, 1, false), 66, 0, true).
		AddItem(nil, 0, 1, false)
	a.pages.AddPage("searchpass", box, true, true)
	a.app.SetFocus(form)
}

// pick goes from a result to the destination step of its restore.
func (s *searchView) pick(row int) {
	if row < 1 || row > len(s.hits) {
		return
	}
	h := s.hits[row-1]
	pass := s.pass
	s.close()
	s.r.openHit(h, pass)
}

// closestSnapshot finds the snapshot a result came from by its time.
func closestSnapshot(snaps []SnapshotInfo, unix int64) (SnapshotInfo, bool) {
	best, bestGap, found := SnapshotInfo{}, int64(1<<62), false
	for _, s := range snaps {
		gap := s.Time.Unix() - unix
		if gap < 0 {
			gap = -gap
		}
		if gap < bestGap {
			best, bestGap, found = s, gap, true
		}
	}
	// Exact on a server; a minute's give covers a demo whose clock moves.
	return best, found && bestGap <= 60
}

// openHit makes the found file the ticked item of its snapshot and shows the
// destination step, as if the groups, snapshots and files had been walked by
// hand. Back goes to the snapshot's files.
func (r *restoreView) openHit(h pbscommon.SearchHit, pass string) {
	typ := h.BackupType
	if typ == "" {
		typ = "host"
	}
	g := Group{Type: typ, ID: h.BackupID}
	r.mu.Lock()
	for _, known := range r.groups { // the group as the first step listed it
		if known.Type == g.Type && known.ID == g.ID {
			g = known
		}
	}
	r.group = g
	r.mu.Unlock()
	r.loadSnapshots(g, func(snaps []SnapshotInfo) {
		s, ok := closestSnapshot(snaps, h.SnapshotTime)
		if !ok {
			r.a.errorBox("That snapshot is no longer on the server.")
			return
		}
		if len(s.Archives) == 0 {
			r.a.errorBox("This snapshot is a disk image, not files. Restore it with the bare-metal restore.")
			return
		}
		r.mu.Lock()
		r.snap = s
		r.passphrase = pass
		r.selected = map[string]bool{}
		r.children = map[string][]CatalogItem{}
		r.pendingTick = []string{h.Path}
		r.mu.Unlock()
		root := tview.NewTreeNode(tag(colDim) + "reading the file list...").SetSelectable(false)
		r.tree.SetRoot(root).SetCurrentNode(root)
		r.refreshInfo()
		if !s.HasCatalog {
			// No file list to show: the file is ticked, and the destination is
			// all that is left to choose.
			r.mu.Lock()
			r.selected[h.Path] = true
			r.pendingTick = nil
			r.mu.Unlock()
			root.SetText(tag(colDim) + "this snapshot has no file list: the file found is ticked")
			r.refreshInfo()
			r.toDestination()
			return
		}
		r.show(2)
		r.readCatalog(s, pass)
	})
}

// takePendingTick ticks what a search result asked for, once the snapshot's
// files are loaded, and moves on to the destination.
func (r *restoreView) takePendingTick() {
	r.mu.Lock()
	pending := r.pendingTick
	r.pendingTick = nil
	for _, p := range pending {
		r.selected[p] = true
	}
	r.mu.Unlock()
	if len(pending) == 0 {
		return
	}
	r.refreshLabels()
	r.refreshInfo()
	r.toDestination()
}
