package tui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"pbscommon"
)

// manageView is the Manage screen (10, key 0 or F10): what salvanza-cli's
// snapshot, group, prune, garbage-collect, change-owner, namespace, status
// and task commands do, for one server at a time. On the left the backup
// groups of a namespace, on the right the snapshots of the chosen group, below
// them what can be done and why not. Whatever removes something asks first,
// naming what goes and how much; prune shows its dry run first.
type manageView struct {
	a      *App
	root   *tview.Flex
	info   *tview.TextView
	groupT *tview.Table
	snapT  *tview.Table
	detail *tview.TextView

	mu         sync.Mutex
	serverID   string
	serverName string
	sess       *ManageSession
	ns         string
	namespaces []pbscommon.NamespaceInfo
	rights     pbscommon.DatastoreRights // nil: PBS did not say, the server decides
	rightsErr  string
	groups     []pbscommon.DatastoreGroup
	group      *pbscommon.DatastoreGroup
	snaps      []pbscommon.DatastoreSnapshot
	snapTitle  string // the group the snapshot list last showed (UI goroutine only)
	keepRow    int    // the snapshot row chosen before the list was read again (UI goroutine only)
	onSnaps    bool   // the snapshot list had the focus last (UI goroutine only)
	loadErr    string
	passphrase string
	opened     bool
}

func (a *App) buildManage() tview.Primitive {
	m := &manageView{a: a}
	a.mg = m
	m.info = tview.NewTextView().SetDynamicColors(true).SetWrap(true)
	m.groupT = newTable()
	m.groupT.SetTitle(" Backup groups ").SetTitleAlign(tview.AlignLeft)
	m.snapT = newTable()
	m.snapT.SetTitle(" Snapshots ").SetTitleAlign(tview.AlignLeft)
	m.detail = textBox("What can be done")
	m.groupT.SetSelectionChangedFunc(func(row, _ int) { m.pickGroup(row) })
	m.groupT.SetSelectedFunc(func(int, int) { m.onSnaps = true; m.a.app.SetFocus(m.snapT); m.renderDetail() })
	m.snapT.SetSelectionChangedFunc(func(int, int) { m.renderDetail() })
	// Which list had the focus last, also when it was clicked: a window opened
	// over the screen gives it back there.
	m.snapT.SetFocusFunc(func() { m.onSnaps = true; m.renderDetail() })
	// Not a focus func on the groups: closing a window focuses the screen's
	// first list whichever had it before.
	m.groupT.SetMouseCapture(func(action tview.MouseAction, ev *tcell.EventMouse) (tview.MouseAction, *tcell.EventMouse) {
		if action == tview.MouseLeftClick {
			m.onSnaps = false
			defer m.renderDetail()
		}
		return action, ev
	})
	m.groupT.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey { return m.key(ev, false) })
	m.snapT.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev.Key() == tcell.KeyEscape {
			m.onSnaps = false
			m.a.app.SetFocus(m.groupT)
			m.renderDetail()
			return nil
		}
		return m.key(ev, true)
	})
	right := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(m.snapT, 0, 3, false).AddItem(m.detail, 9, 0, false)
	body := tview.NewFlex().AddItem(m.groupT, 0, 2, true).AddItem(right, 0, 3, false)
	m.root = tview.NewFlex().SetDirection(tview.FlexRow).AddItem(m.info, 2, 0, false).AddItem(body, 0, 1, true)
	m.fillGroups()
	m.fillSnaps()
	return m.root
}

// enter opens the default server the first time, and gives the focus back.
func (m *manageView) enter() {
	m.mu.Lock()
	opened := m.opened
	m.opened = true
	m.mu.Unlock()
	if !opened {
		m.open(m.defaultServer())
	}
	if m.onSnaps {
		m.a.app.SetFocus(m.snapT)
	} else {
		m.a.app.SetFocus(m.groupT)
	}
	m.renderInfo()
	m.renderDetail()
}

func (m *manageView) defaultServer() string {
	m.a.mu.Lock()
	defer m.a.mu.Unlock()
	for _, s := range m.a.servers {
		if s.Default {
			return s.ID
		}
	}
	if len(m.a.servers) > 0 {
		return m.a.servers[0].ID
	}
	return ""
}

func (m *manageView) serverLabel(id string) string {
	m.a.mu.Lock()
	defer m.a.mu.Unlock()
	for _, s := range m.a.servers {
		if s.ID == id {
			return s.Name
		}
	}
	if id == "" {
		return "the default server"
	}
	return id
}

// api is the calls in the namespace shown, nil before a server is open.
func (m *manageView) api() AdminAPI {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sess == nil {
		return nil
	}
	return m.sess.In(m.ns)
}

// open asks the service for a login to the server and lists its namespaces;
// the server's own namespace is shown first.
func (m *manageView) open(serverID string) {
	name := m.serverLabel(serverID)
	m.mu.Lock()
	m.serverID, m.serverName, m.sess, m.groups, m.group, m.snaps, m.loadErr = serverID, name, nil, nil, nil, nil, "reading the server..."
	m.mu.Unlock()
	m.fillGroups()
	m.fillSnaps()
	m.renderInfo()
	go func() {
		mgr, err := managerOf(m.a.be)
		var sess *ManageSession
		if err == nil {
			sess, err = mgr.ManageSession(serverID)
		}
		var list []pbscommon.NamespaceInfo
		if err == nil {
			list, _ = sess.In("").ListNamespaces("", -1)
		}
		m.a.app.QueueUpdateDraw(func() {
			m.mu.Lock()
			if err != nil {
				m.loadErr = describeErr(err)
				m.mu.Unlock()
				m.fillGroups()
				m.renderInfo()
				return
			}
			m.sess, m.ns = sess, sess.ServerNS
			m.namespaces = sortNS(list, sess.ServerNS)
			m.mu.Unlock()
			m.load()
		})
	}()
}

// sortNS puts the root first, then every namespace after its parent; the
// server's own is there even when the list could not be read.
func sortNS(list []pbscommon.NamespaceInfo, own string) []pbscommon.NamespaceInfo {
	seen := map[string]bool{}
	out := []pbscommon.NamespaceInfo{}
	for _, n := range append([]pbscommon.NamespaceInfo{{NS: ""}, {NS: own}}, list...) {
		if !seen[n.NS] {
			seen[n.NS] = true
			out = append(out, n)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].NS < out[j].NS })
	return out
}

// load reads the namespace's groups and the login's rights there.
func (m *manageView) load() {
	api := m.api()
	if api == nil {
		return
	}
	m.mu.Lock()
	ns := m.ns
	m.loadErr = "reading the server..."
	m.mu.Unlock()
	m.fillGroups()
	go func() {
		rights, rerr := api.DatastoreRights(ns)
		groups, err := api.ListDatastoreGroups()
		sort.Slice(groups, func(i, j int) bool {
			return groups[i].BackupType+"/"+groups[i].BackupID < groups[j].BackupType+"/"+groups[j].BackupID
		})
		m.a.app.QueueUpdateDraw(func() {
			m.mu.Lock()
			m.rights, m.rightsErr = rights, ""
			if rerr != nil {
				m.rights, m.rightsErr = nil, describeErr(rerr)
			}
			m.groups, m.loadErr = groups, ""
			if err != nil {
				m.loadErr = describeErr(err)
			}
			keep := m.group
			m.group, m.snaps = nil, nil
			m.mu.Unlock()
			m.fillGroups()
			row := 1
			for i, g := range groups {
				if keep != nil && g.BackupType == keep.BackupType && g.BackupID == keep.BackupID {
					row = i + 1
				}
			}
			if len(groups) > 0 {
				selectKept(m.groupT, row)
				m.pickGroup(row)
			} else {
				m.fillSnaps()
			}
			m.renderInfo()
			m.renderDetail()
		})
	}()
}

func (m *manageView) pickGroup(row int) {
	m.mu.Lock()
	if row < 1 || row > len(m.groups) {
		m.mu.Unlock()
		return
	}
	g := m.groups[row-1]
	same := m.group != nil && m.group.BackupType == g.BackupType && m.group.BackupID == g.BackupID
	m.group = &g
	m.mu.Unlock()
	if !same {
		m.loadSnaps()
	}
	m.renderDetail()
}

func (m *manageView) loadSnaps() {
	m.keepRow, _ = m.snapT.GetSelection()
	api := m.api()
	m.mu.Lock()
	g := m.group
	m.snaps = nil
	m.mu.Unlock()
	m.fillSnaps()
	m.renderDetail()
	if api == nil || g == nil {
		return
	}
	ref := pbscommon.SnapshotRef{Type: g.BackupType, ID: g.BackupID}
	go func() {
		list, err := api.ListDatastoreSnapshots(&ref)
		sort.Slice(list, func(i, j int) bool { return list[i].BackupTime > list[j].BackupTime })
		m.a.app.QueueUpdateDraw(func() {
			m.mu.Lock()
			if m.group == nil || m.group.BackupType != g.BackupType || m.group.BackupID != g.BackupID {
				m.mu.Unlock()
				return // another group was chosen meanwhile
			}
			m.snaps = list
			m.mu.Unlock()
			if err != nil {
				m.a.setFlash(describeErr(err))
			}
			m.fillSnaps()
			m.renderDetail()
		})
	}()
}

// ---- drawing -----------------------------------------------------------------

func nsName(ns string) string {
	if ns == "" {
		return "root"
	}
	return ns
}

func (m *manageView) renderInfo() {
	m.mu.Lock()
	defer m.mu.Unlock()
	line := tag(colDim) + " Server " + tag(colText) + tview.Escape(m.serverName) + tag(colDim) + "   Namespace " + tag(colText) + tview.Escape(nsName(m.ns))
	if m.sess != nil {
		if m.ns == m.sess.ServerNS {
			line += tag(colDim) + " (the server's)"
		}
		line += tag(colDim) + "   Datastore " + tag(colText) + tview.Escape(m.sess.Datastore) + tag(colDim) + "   as " + tview.Escape(m.sess.Login)
	}
	rights := ""
	switch {
	case m.rightsErr != "":
		rights = "rights unknown (" + tview.Escape(m.rightsErr) + "): the server decides"
	case m.rights != nil:
		var have []string
		for _, p := range []string{"Audit", "Read", "Backup", "Prune", "Modify"} {
			if m.rights["Datastore."+p] {
				have = append(have, p)
			}
		}
		if len(have) == 0 {
			have = []string{"none"}
		}
		rights = "rights here: " + strings.Join(have, ", ")
	}
	m.info.SetText(line + "\n " + tag(colDim) + rights + "   " + tag(colKey) + "s" + tag(colDim) + " server  " + tag(colKey) + "n" + tag(colDim) + " namespace  " +
		tag(colKey) + "w" + tag(colDim) + " namespaces  " + tag(colKey) + "d" + tag(colDim) + " datastore  " + tag(colKey) + "t" + tag(colDim) + " tasks")
}

func (m *manageView) fillGroups() {
	t := m.groupT
	keep, _ := t.GetSelection()
	t.Clear()
	header(t, "Group", "Snapshots", "Last", "Owner")
	// A copy, and the lock let go before drawing: selecting a row calls back
	// into the view (pickGroup), which takes the lock.
	m.mu.Lock()
	groups, loadErr := append([]pbscommon.DatastoreGroup(nil), m.groups...), m.loadErr
	m.mu.Unlock()
	if len(groups) == 0 {
		msg := "no backups in this namespace"
		c := colDim
		if loadErr != "" {
			msg = loadErr
			if !strings.HasSuffix(msg, "...") {
				c = colErr
			}
		}
		t.SetCell(1, 0, cell(msg, c).SetSelectable(false))
		return
	}
	for i, g := range groups {
		last := ""
		if g.LastBackup > 0 {
			last = when(time.Unix(g.LastBackup, 0))
		}
		t.SetCell(i+1, 0, cell(g.BackupType+"/"+g.BackupID, colText))
		t.SetCell(i+1, 1, cell(strconv.Itoa(g.BackupCount), colText))
		t.SetCell(i+1, 2, cell(last, colDim))
		t.SetCell(i+1, 3, cell(g.Owner, colDim))
	}
	if keep >= 1 && keep <= len(groups) {
		t.Select(keep, 0)
	}
}

func (m *manageView) fillSnaps() {
	t := m.snapT
	t.Clear()
	header(t, "Taken", "Size", "", "Comment")
	m.mu.Lock() // a copy; selecting a row calls back into the view, which locks
	snaps, group := append([]pbscommon.DatastoreSnapshot(nil), m.snaps...), m.group
	m.mu.Unlock()
	title := " Snapshots "
	if group != nil {
		title = " Snapshots of " + group.BackupType + "/" + group.BackupID + " "
	}
	t.SetTitle(title)
	if len(snaps) == 0 {
		msg := "choose a group on the left"
		if group != nil {
			msg = "reading the snapshots..."
		}
		t.SetCell(1, 0, cell(msg, colDim).SetSelectable(false))
		return
	}
	for i, s := range snaps {
		state := ""
		if s.Protected {
			state = "protected"
		}
		if snapEncrypted(s) {
			state = strings.TrimSpace(state + " enc")
		}
		t.SetCell(i+1, 0, cell(time.Unix(s.BackupTime, 0).Format("2006-01-02 15:04:05"), colText))
		t.SetCell(i+1, 1, cell(human(float64(s.Size)), colDim))
		t.SetCell(i+1, 2, cell(state, colWarn))
		t.SetCell(i+1, 3, cell(s.Comment, colDim))
	}
	// The row stays where it was only for a list of the same group read again
	// (after a change to one of its snapshots); another group starts at the top.
	if title == m.snapTitle && m.keepRow >= 1 && m.keepRow <= len(snaps) {
		selectKept(t, m.keepRow)
	} else {
		selectTop(t)
	}
	m.snapTitle = title
}

func snapEncrypted(s pbscommon.DatastoreSnapshot) bool {
	for _, f := range s.Files {
		if f.CryptMode == pbscommon.CryptModeEncrypt {
			return true
		}
	}
	return false
}

func snapLabel(s pbscommon.DatastoreSnapshot) string { return s.Ref().String() }

// selectedSnap is the snapshot under the cursor.
func (m *manageView) selectedSnap() (pbscommon.DatastoreSnapshot, bool) {
	row, _ := m.snapT.GetSelection()
	m.mu.Lock()
	defer m.mu.Unlock()
	if row < 1 || row > len(m.snaps) {
		return pbscommon.DatastoreSnapshot{}, false
	}
	return m.snaps[row-1], true
}

func (m *manageView) currentGroup() (pbscommon.DatastoreGroup, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.group == nil {
		return pbscommon.DatastoreGroup{}, false
	}
	return *m.group, true
}

// ---- rights ---------------------------------------------------------------------

// why says why an action may not be done here, "" when it may (or when PBS
// did not say: then the server decides). The actions: forget, edit, log,
// read, modify, and protected for a protected snapshot.
func (m *manageView) why(action, owner string, protected bool) string {
	m.mu.Lock()
	r := m.rights
	login := ""
	if m.sess != nil {
		login = m.sess.Login
	}
	m.mu.Unlock()
	if action == "forget" && protected {
		return "the snapshot is protected: remove the protection first (p)"
	}
	if r == nil {
		return ""
	}
	switch action {
	case "forget":
		if !r.CanForget(owner, login) {
			if r["Datastore.Prune"] {
				return "only the group's owner may remove with this login (it has the Prune right, not Modify)"
			}
			return "this login has neither the Modify nor the Prune right here"
		}
	case "edit":
		if !r.CanEditSnapshot(owner, login) {
			if r["Datastore.Backup"] {
				return "only the group's owner may change it with this login (Backup right, not Modify)"
			}
			return "this login has neither the Modify nor the Backup right here"
		}
	case "log":
		if !r.CanUploadLog(owner, login) {
			return "only the group's owner, with the Backup right, may attach a log"
		}
	case "read":
		if !r.CanRead(owner, login) {
			return "this login may not read this group's files (Read right, or Backup and owning it)"
		}
	case "modify":
		if !r.CanModify() {
			return "this login has no Modify right here"
		}
	}
	return ""
}

// renderDetail lists what can be done with the group or snapshot in focus,
// greyed out with the reason when the login may not.
func (m *manageView) renderDetail() {
	g, ok := m.currentGroup()
	var b strings.Builder
	line := func(key, what, why string) {
		if why == "" {
			fmt.Fprintf(&b, " %s%-6s%s%s\n", tag(colKey), key, tag(colText), what)
		} else {
			fmt.Fprintf(&b, " %s%-6s%s (%s)\n", tag(colDim), key, what, tview.Escape(why))
		}
	}
	switch {
	case !ok:
		b.WriteString(tag(colDim) + " Choose a backup group. Enter goes to its snapshots, Esc back.\n")
	case m.onSnaps:
		s, sok := m.selectedSnap()
		if !sok {
			b.WriteString(tag(colDim) + " No snapshot chosen.\n")
			break
		}
		prot := "protect it from prune and removal"
		if s.Protected {
			prot = "remove its protection"
		}
		line("e", "notes (the first line is its comment)", m.why("edit", g.Owner, false))
		line("p", prot, m.why("edit", g.Owner, false))
		line("f", "files: list, view or save the manifest, log and other blobs", "")
		line("l", "attach a log file (client.log.blob)", m.why("log", g.Owner, false))
		line("x", "remove this snapshot", m.why("forget", g.Owner, s.Protected))
	default:
		line("Enter", "its snapshots", "")
		line("p", "prune: keep rules, with a dry run first", m.why("forget", g.Owner, false))
		line("m", "move it to another namespace", m.why("modify", g.Owner, false))
		line("o", "give it another owner", m.why("edit", g.Owner, false))
		line("x", fmt.Sprintf("remove the group with its %d snapshot(s)", g.BackupCount), m.why("forget", g.Owner, false))
	}
	m.detail.SetText(b.String())
}

// refuse puts the reason an action is not allowed on the status line.
func (m *manageView) refuse(why string) bool {
	if why == "" {
		return false
	}
	m.a.setFlash("not available: " + why)
	return true
}

// ---- keys -------------------------------------------------------------------------

func (m *manageView) key(ev *tcell.EventKey, onSnaps bool) *tcell.EventKey {
	if ev.Key() != tcell.KeyRune {
		return ev
	}
	switch ev.Rune() {
	case 's':
		m.chooseServer()
		return nil
	case 'n':
		m.chooseNamespace()
		return nil
	case 'w':
		m.namespacesWindow()
		return nil
	case 'd':
		m.datastoreWindow()
		return nil
	case 't':
		m.tasksWindow()
		return nil
	}
	g, ok := m.currentGroup()
	if !ok || m.api() == nil {
		return ev
	}
	if !onSnaps {
		switch ev.Rune() {
		case 'p':
			if !m.refuse(m.why("forget", g.Owner, false)) {
				m.pruneForm(g)
			}
		case 'm':
			if !m.refuse(m.why("modify", g.Owner, false)) {
				m.moveGroupForm(g)
			}
		case 'o':
			if !m.refuse(m.why("edit", g.Owner, false)) {
				m.ownerForm(g)
			}
		case 'x':
			if !m.refuse(m.why("forget", g.Owner, false)) {
				m.forgetGroup(g)
			}
		default:
			return ev
		}
		return nil
	}
	s, ok := m.selectedSnap()
	if !ok {
		return ev
	}
	switch ev.Rune() {
	case 'e':
		if !m.refuse(m.why("edit", g.Owner, false)) {
			m.notesForm(s)
		}
	case 'p':
		if !m.refuse(m.why("edit", g.Owner, false)) {
			m.toggleProtected(s)
		}
	case 'f':
		m.filesWindow(s, g.Owner)
	case 'l':
		if !m.refuse(m.why("log", g.Owner, false)) {
			m.logForm(s)
		}
	case 'x':
		if !m.refuse(m.why("forget", g.Owner, s.Protected)) {
			m.forgetSnapshot(s)
		}
	default:
		return ev
	}
	return nil
}

// do runs a call off the UI goroutine, then puts its result on the status
// line and reloads what it changed.
func (m *manageView) do(fn func() error, ok string, after func()) {
	go func() {
		err := fn()
		m.a.app.QueueUpdateDraw(func() {
			if err != nil {
				m.a.errorBox(describeErr(err))
			} else {
				m.a.setFlash(ok)
			}
			if after != nil {
				after()
			}
		})
	}()
}

// ---- server and namespace -------------------------------------------------------

// pickList shows a list to choose from; Esc closes it.
func (m *manageView) pickList(title string, items []string, current int, pick func(int)) {
	l := tview.NewList().ShowSecondaryText(false)
	l.SetBorder(true).SetTitle(" " + title + " ").SetBackgroundColor(colPanel)
	l.SetSelectedStyle(onColour(colSel))
	for i, it := range items {
		i := i
		l.AddItem(tview.Escape(it), "", 0, func() {
			m.a.closeModal("mgpick")
			pick(i)
		})
	}
	if current >= 0 && current < len(items) {
		l.SetCurrentItem(current)
	}
	l.SetDoneFunc(func() { m.a.closeModal("mgpick") })
	h := len(items) + 2
	if h > 20 {
		h = 20
	}
	flex := tview.NewFlex().AddItem(nil, 0, 1, false).
		AddItem(tview.NewFlex().SetDirection(tview.FlexRow).AddItem(nil, 0, 1, false).AddItem(l, h, 0, true).AddItem(nil, 0, 1, false), 60, 0, true).
		AddItem(nil, 0, 1, false)
	m.a.modal = true
	m.a.pages.AddPage("mgpick", flex, true, true)
	m.a.app.SetFocus(l)
}

func (m *manageView) chooseServer() {
	m.a.mu.Lock()
	servers := append([]Server(nil), m.a.servers...)
	m.a.mu.Unlock()
	if len(servers) == 0 {
		m.a.setFlash("no server is set up yet: add one on the Servers screen (5)")
		return
	}
	var names []string
	cur := 0
	for i, s := range servers {
		n := s.Name
		if s.Default {
			n += "  (default)"
		}
		names = append(names, n)
		if s.ID == m.serverID {
			cur = i
		}
	}
	m.pickList("Server to manage", names, cur, func(i int) { m.open(servers[i].ID) })
}

func (m *manageView) chooseNamespace() {
	m.mu.Lock()
	list := append([]pbscommon.NamespaceInfo(nil), m.namespaces...)
	cur, own := m.ns, ""
	if m.sess != nil {
		own = m.sess.ServerNS
	}
	m.mu.Unlock()
	if len(list) == 0 {
		return
	}
	var names []string
	at := 0
	for i, n := range list {
		s := nsName(n.NS)
		if n.NS == own {
			s += "  (the server's)"
		}
		if n.Comment != "" {
			s += "  " + n.Comment
		}
		names = append(names, s)
		if n.NS == cur {
			at = i
		}
	}
	m.pickList("Namespace to show", names, at, func(i int) { m.showNS(list[i].NS) })
}

func (m *manageView) showNS(ns string) {
	m.onSnaps = false
	m.mu.Lock()
	m.ns, m.group, m.snaps = ns, nil, nil
	m.mu.Unlock()
	m.fillSnaps()
	m.renderInfo()
	m.load()
}

// reloadNamespaces reads the namespace list again (after one was made,
// moved or removed); a namespace shown that is gone falls back to the root.
func (m *manageView) reloadNamespaces(then func()) {
	m.mu.Lock()
	sess := m.sess
	m.mu.Unlock()
	if sess == nil {
		return
	}
	go func() {
		list, err := sess.In("").ListNamespaces("", -1)
		m.a.app.QueueUpdateDraw(func() {
			if err == nil {
				m.mu.Lock()
				m.namespaces = sortNS(list, sess.ServerNS)
				found := false
				for _, n := range m.namespaces {
					found = found || n.NS == m.ns
				}
				if !found {
					m.ns = ""
				}
				m.mu.Unlock()
			}
			m.renderInfo()
			m.load()
			if then != nil {
				then()
			}
		})
	}()
}

// ---- snapshot actions ------------------------------------------------------------

func (m *manageView) notesForm(s pbscommon.DatastoreSnapshot) {
	api := m.api()
	go func() {
		notes, err := api.SnapshotNotes(s.Ref())
		m.a.app.QueueUpdateDraw(func() {
			if err != nil {
				m.a.errorBox(describeErr(err))
				return
			}
			area := tview.NewTextArea().SetLabel("Notes ").SetText(notes, true).SetSize(8, 60)
			form := styleForm(tview.NewForm()).AddFormItem(area)
			form.SetTitle(" Notes of " + snapLabel(s) + " ")
			addHint(form, tag(colDim)+"The first line is the snapshot's comment, shown in lists. Ctrl+S or Save keeps them.", 2)
			cancel := func() { m.a.closeModal("mgform") }
			save := func() {
				text := area.GetText()
				m.a.closeModal("mgform")
				m.do(func() error { return api.SetSnapshotNotes(s.Ref(), text) }, "notes of "+snapLabel(s)+" saved", m.loadSnaps)
			}
			form.AddButton("Save", save)
			form.AddButton("Cancel", cancel)
			m.a.formModal("mgform", form, 80, cancel)
			form.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
				switch ev.Key() {
				case tcell.KeyEscape:
					cancel()
					return nil
				case tcell.KeyCtrlS:
					save()
					return nil
				}
				return ev
			})
		})
	}()
}

func (m *manageView) toggleProtected(s pbscommon.DatastoreSnapshot) {
	api := m.api()
	on := !s.Protected
	msg := snapLabel(s) + " is protected"
	if !on {
		msg = snapLabel(s) + " is no longer protected"
	}
	m.do(func() error { return api.SetSnapshotProtected(s.Ref(), on) }, msg, m.loadSnaps)
}

func (m *manageView) forgetSnapshot(s pbscommon.DatastoreSnapshot) {
	api := m.api()
	m.mu.Lock()
	ns := nsName(m.ns)
	m.mu.Unlock()
	m.a.confirm(fmt.Sprintf("Remove 1 snapshot?\n\n%s\n%s, namespace %s\n\nIt cannot be undone; its data goes at the next garbage collection.", snapLabel(s), human(float64(s.Size)), ns), func() {
		m.do(func() error { return api.ForgetSnapshot(s.Ref()) }, "removed "+snapLabel(s), m.load)
	})
}

// cryptFor gets the server's key for an encrypted snapshot, asking for its
// passphrase when it is protected and not remembered; then runs with it.
func (m *manageView) cryptFor(encrypted bool, then func(*pbscommon.CryptConfig)) {
	if !encrypted {
		then(nil)
		return
	}
	m.mu.Lock()
	sess, pass := m.sess, m.passphrase
	m.mu.Unlock()
	crypt, err := sess.Crypt(pass)
	switch {
	case errors.Is(err, ErrNeedPassphrase) || (err != nil && pass != "" && strings.Contains(err.Error(), "could not be unlocked")):
		field := tview.NewInputField().SetLabel("Passphrase ").SetFieldWidth(40).SetMaskCharacter('*')
		form := styleForm(tview.NewForm()).AddFormItem(field)
		form.SetTitle(" Encrypted snapshot ")
		addHint(form, tag(colDim)+"This snapshot is encrypted. Enter the passphrase of the server's key.", 2)
		cancel := func() { m.a.closeModal("mgpass") }
		form.AddButton("Unlock", func() {
			p := field.GetText()
			m.a.closeModal("mgpass")
			m.mu.Lock()
			m.passphrase = p
			m.mu.Unlock()
			if p != "" {
				m.cryptFor(true, then)
			}
		})
		form.AddButton("Cancel", cancel)
		m.a.formModal("mgpass", form, 64, cancel)
	case err != nil:
		m.a.errorBox(describeErr(err))
	default:
		then(crypt)
	}
}

func (m *manageView) logForm(s pbscommon.DatastoreSnapshot) {
	api := m.api()
	path := tview.NewInputField().SetLabel("Log file ").SetFieldWidth(56)
	form := styleForm(tview.NewForm()).AddFormItem(path)
	form.SetTitle(" Attach a log to " + snapLabel(s) + " ")
	enc := ""
	if snapEncrypted(s) {
		enc = " It is encrypted with the server's key, as the snapshot is."
	}
	addHint(form, tag(colDim)+"The file is stored with the snapshot as client.log.blob (replacing one already there), as salvanza-cli snapshot upload-log does. At most 15 MiB."+enc, 3)
	cancel := func() { m.a.closeModal("mgform") }
	form.AddButton("Attach", func() {
		p := strings.TrimSpace(path.GetText())
		if p == "" {
			return
		}
		st, err := os.Stat(p)
		switch {
		case err != nil:
			m.a.errorBox(describeErr(err))
			return
		case st.IsDir() || st.Size() > 15<<20:
			m.a.errorBox(p + " is a folder or larger than 15 MiB")
			return
		}
		m.a.closeModal("mgform")
		m.cryptFor(snapEncrypted(s), func(crypt *pbscommon.CryptConfig) {
			m.do(func() error {
				data, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				return api.UploadSnapshotLog(s.Ref(), data, crypt)
			}, p+" attached to "+snapLabel(s), m.loadSnaps)
		})
	})
	form.AddButton("Cancel", cancel)
	m.a.formModal("mgform", form, 80, cancel)
}

// filesWindow lists a snapshot's files; a blob can be viewed (v) or saved to
// a file (w).
func (m *manageView) filesWindow(s pbscommon.DatastoreSnapshot, owner string) {
	api := m.api()
	tbl := tview.NewTable().SetSelectable(true, false).SetFixed(1, 0)
	tbl.SetBorder(true).SetTitle(" Files of " + snapLabel(s) + " ").SetBackgroundColor(colPanel)
	tbl.SetSelectedStyle(onColour(colSel))
	foot := tview.NewTextView().SetDynamicColors(true)
	readWhy := m.why("read", owner, false)
	if readWhy == "" {
		foot.SetText(" " + tag(colKey) + "v" + tag(colDim) + " view a blob   " + tag(colKey) + "w" + tag(colDim) + " save a blob to a file   Esc back")
	} else {
		foot.SetText(" " + tag(colDim) + "v view, w save: not available (" + tview.Escape(readWhy) + ")   Esc back")
	}
	var files []pbscommon.SnapshotFile
	tbl.SetCell(0, 0, tview.NewTableCell("reading the file list...").SetTextColor(colDim).SetSelectable(false))
	go func() {
		list, err := api.SnapshotFiles(s.Ref())
		m.a.app.QueueUpdateDraw(func() {
			tbl.Clear()
			for i, h := range []string{"File", "Size", "Encryption"} {
				tbl.SetCell(0, i, tview.NewTableCell(h).SetTextColor(colHead).SetSelectable(false).SetExpansion(1))
			}
			if err != nil {
				tbl.SetCell(1, 0, tview.NewTableCell(describeErr(err)).SetTextColor(colErr))
				return
			}
			files = list
			for i, f := range list {
				size := ""
				if f.Size > 0 {
					size = human(float64(f.Size))
				}
				tbl.SetCell(i+1, 0, tview.NewTableCell(f.Filename).SetTextColor(colText))
				tbl.SetCell(i+1, 1, tview.NewTableCell(size).SetTextColor(colDim))
				tbl.SetCell(i+1, 2, tview.NewTableCell(f.CryptMode).SetTextColor(colDim))
			}
			selectTop(tbl)
		})
	}()
	selected := func() (pbscommon.SnapshotFile, bool) {
		row, _ := tbl.GetSelection()
		if row < 1 || row > len(files) {
			return pbscommon.SnapshotFile{}, false
		}
		return files[row-1], true
	}
	tbl.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		switch {
		case ev.Key() == tcell.KeyEscape:
			m.a.closeModal("mgfiles")
			return nil
		case ev.Key() == tcell.KeyRune && (ev.Rune() == 'v' || ev.Rune() == 'w'):
			f, ok := selected()
			if !ok || m.refuse(readWhy) {
				return nil
			}
			if !strings.HasSuffix(f.Filename, ".blob") {
				m.a.setFlash(f.Filename + " is an index, not a blob: restore its contents on the Restore screen (6)")
				return nil
			}
			enc := f.CryptMode == pbscommon.CryptModeEncrypt
			if ev.Rune() == 'v' {
				m.a.closeModal("mgfiles")
				m.cryptFor(enc, func(crypt *pbscommon.CryptConfig) {
					m.a.viewLog(f.Filename+" of "+snapLabel(s), func(filter string, _ bool) ([]string, error) {
						data, err := api.DownloadSnapshotBlob(s.Ref(), f.Filename, crypt)
						if err != nil {
							return nil, err
						}
						return filterLines(strings.Split(strings.TrimRight(string(data), "\n"), "\n"), filter), nil
					})
				})
			} else {
				m.a.closeModal("mgfiles")
				m.saveBlobForm(s, f, enc)
			}
			return nil
		}
		return ev
	})
	flex := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(tbl, 0, 1, true).AddItem(foot, 1, 0, false)
	m.a.modal = true
	m.a.pages.AddPage("mgfiles", flex, true, false)
	m.a.pages.SwitchToPage("mgfiles")
	m.a.app.SetFocus(tbl)
}

// blobFileName is the file a blob is saved as by default: the backup ID, the
// snapshot's time and the blob's name without .blob.
func blobFileName(s pbscommon.DatastoreSnapshot, name string) string {
	safe := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?*`, r) || r < 32 {
			return '_'
		}
		return r
	}, s.BackupID)
	return safe + "-" + time.Unix(s.BackupTime, 0).UTC().Format("20060102-150405") + "-" + strings.TrimSuffix(name, ".blob")
}

func (m *manageView) saveBlobForm(s pbscommon.DatastoreSnapshot, f pbscommon.SnapshotFile, enc bool) {
	api := m.api()
	home, _ := os.UserHomeDir()
	path := tview.NewInputField().SetLabel("Save as ").SetFieldWidth(60).SetText(filepath.Join(home, blobFileName(s, f.Filename)))
	form := styleForm(tview.NewForm()).AddFormItem(path)
	form.SetTitle(" Save " + f.Filename + " ")
	addHint(form, tag(colDim)+"The blob's contents (decrypted when it is encrypted). An existing file is never written over.", 2)
	cancel := func() { m.a.closeModal("mgform") }
	form.AddButton("Save", func() {
		p := strings.TrimSpace(path.GetText())
		if p == "" {
			return
		}
		if _, err := os.Stat(p); err == nil {
			m.a.errorBox(p + " already exists: choose another name")
			return
		}
		m.a.closeModal("mgform")
		m.cryptFor(enc, func(crypt *pbscommon.CryptConfig) {
			m.do(func() error {
				data, err := api.DownloadSnapshotBlob(s.Ref(), f.Filename, crypt)
				if err != nil {
					return err
				}
				fh, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
				if err != nil {
					return err
				}
				if _, err := fh.Write(data); err != nil {
					fh.Close()
					return err
				}
				return fh.Close()
			}, "saved "+f.Filename+" to "+p, nil)
		})
	})
	form.AddButton("Cancel", cancel)
	m.a.formModal("mgform", form, 84, cancel)
}

// ---- group actions -------------------------------------------------------------

func (m *manageView) forgetGroup(g pbscommon.DatastoreGroup) {
	api := m.api()
	ref := pbscommon.SnapshotRef{Type: g.BackupType, ID: g.BackupID}
	m.mu.Lock()
	ns := nsName(m.ns)
	m.mu.Unlock()
	go func() {
		list, err := api.ListDatastoreSnapshots(&ref)
		m.a.app.QueueUpdateDraw(func() {
			if err != nil {
				m.a.errorBox(describeErr(err))
				return
			}
			prot := 0
			var size int64
			for _, s := range list {
				size += s.Size
				if s.Protected {
					prot++
				}
			}
			text := fmt.Sprintf("Remove the group %s with all its %d snapshot(s) (%s)?\nNamespace %s.\n\nIt cannot be undone.", ref.String(), len(list), human(float64(size)), ns)
			if prot > 0 {
				text = fmt.Sprintf("Remove %d of the %d snapshot(s) of %s (%s)?\nNamespace %s.\n\nThe %d protected snapshot(s) stay, and so does the group. It cannot be undone.", len(list)-prot, len(list), ref.String(), human(float64(size)), ns, prot)
			}
			m.a.confirm(text, func() {
				m.do(func() error { return api.ForgetGroup(ref) }, "removed the group "+ref.String(), m.load)
			})
		})
	}()
}

func (m *manageView) nsOptions(exclude func(string) bool) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, n := range m.namespaces {
		if !exclude(n.NS) {
			out = append(out, n.NS)
		}
	}
	return out
}

func (m *manageView) moveGroupForm(g pbscommon.DatastoreGroup) {
	api := m.api()
	m.mu.Lock()
	from := m.ns
	m.mu.Unlock()
	targets := m.nsOptions(func(n string) bool { return n == from })
	if len(targets) == 0 {
		m.a.setFlash("not available: there is no other namespace to move it to")
		return
	}
	var names []string
	for _, n := range targets {
		names = append(names, nsName(n))
	}
	to := tview.NewDropDown().SetLabel("Move to ").SetOptions(names, nil).SetCurrentOption(0)
	merge := tview.NewCheckbox().SetLabel("Merge into a group of the same name there ").SetChecked(true)
	form := styleForm(tview.NewForm()).AddFormItem(to).AddFormItem(merge)
	ref := pbscommon.SnapshotRef{Type: g.BackupType, ID: g.BackupID}
	form.SetTitle(" Move " + ref.String() + " ")
	addHint(form, tag(colDim)+"The group goes with all its snapshots. Merging needs the same owner and no snapshot at the same time in both.", 2)
	cancel := func() { m.a.closeModal("mgform") }
	form.AddButton("Move", func() {
		i, _ := to.GetCurrentOption()
		target, mg := targets[i], merge.IsChecked()
		m.a.closeModal("mgform")
		m.startTask("Move "+ref.String()+" to "+nsName(target), func() (string, error) { return api.MoveGroup(ref, target, mg) }, m.load)
	})
	form.AddButton("Cancel", cancel)
	m.a.formModal("mgform", form, 80, cancel)
}

func (m *manageView) ownerForm(g pbscommon.DatastoreGroup) {
	api := m.api()
	who := tview.NewInputField().SetLabel("New owner ").SetFieldWidth(44)
	form := styleForm(tview.NewForm()).AddFormItem(who)
	ref := pbscommon.SnapshotRef{Type: g.BackupType, ID: g.BackupID}
	form.SetTitle(" Owner of " + ref.String() + " ")
	addHint(form, tag(colDim)+"Owner now: "+tview.Escape(g.Owner)+". A user (name@realm) or an API token (name@realm!token). A login that is not the owner may then be unable to back up into the group.", 3)
	cancel := func() { m.a.closeModal("mgform") }
	form.AddButton("Change", func() {
		w := strings.TrimSpace(who.GetText())
		if w == "" || w == g.Owner {
			return
		}
		m.a.closeModal("mgform")
		m.a.confirm(fmt.Sprintf("Give %s with its %d snapshot(s) to %s?\nOwner now: %s", ref.String(), g.BackupCount, w, g.Owner), func() {
			m.do(func() error { return api.ChangeGroupOwner(ref, w) }, ref.String()+" now belongs to "+w, m.load)
		})
	})
	form.AddButton("Cancel", cancel)
	m.a.formModal("mgform", form, 80, cancel)
}

// pruneForm takes the keep rules; Preview shows the dry run, and y then
// removes what it listed.
func (m *manageView) pruneForm(g pbscommon.DatastoreGroup) {
	api := m.api()
	ref := pbscommon.SnapshotRef{Type: g.BackupType, ID: g.BackupID}
	field := func(label, v string) *tview.InputField {
		return tview.NewInputField().SetLabel(label).SetFieldWidth(5).SetAcceptanceFunc(tview.InputFieldInteger).SetText(v)
	}
	last, hourly, daily := field("Keep last ", ""), field("Hourly ", ""), field("Daily ", "7")
	weekly, monthly, yearly := field("Weekly ", "4"), field("Monthly ", "6"), field("Yearly ", "")
	form := styleForm(tview.NewForm()).AddFormItem(last).AddFormItem(hourly).AddFormItem(daily).AddFormItem(weekly).AddFormItem(monthly).AddFormItem(yearly)
	form.SetTitle(" Prune " + ref.String() + " ")
	addHint(form, tag(colDim)+"Keeps the newest snapshot of each of the last N hours, days, weeks, months and years, and the last N; the rest goes. Protected snapshots are always kept. Preview lists what would go; nothing is removed until you press y there.", 3)
	cancel := func() { m.a.closeModal("mgform") }
	form.AddButton("Preview", func() {
		keep := pbscommon.KeepRules{Last: atoi(last), Hourly: atoi(hourly), Daily: atoi(daily), Weekly: atoi(weekly), Monthly: atoi(monthly), Yearly: atoi(yearly)}
		if keep.Empty() {
			m.a.errorBox("Give at least one keep rule: with none, prune would remove every snapshot of the group.")
			return
		}
		m.a.closeModal("mgform")
		m.prunePreview(api, ref, keep)
	})
	form.AddButton("Cancel", cancel)
	m.a.formModal("mgform", form, 90, cancel)
}

func pruneText(items []pbscommon.PruneItem) (string, int) {
	var b strings.Builder
	remove, prot := 0, 0
	for _, i := range items {
		word, c := "keep  ", colOK
		if !i.Keep {
			word, c = "remove", colErr
			remove++
		}
		extra := ""
		if i.Protected {
			extra = "  (protected)"
			prot++
		}
		fmt.Fprintf(&b, " %s%s[-]  %s%s\n", tag(c), word, time.Unix(i.BackupTime, 0).Format("2006-01-02 15:04:05"), extra)
	}
	head := fmt.Sprintf(" Would remove %d, keep %d (%d protected).\n\n", remove, len(items)-remove, prot)
	return head + b.String(), remove
}

func (m *manageView) prunePreview(api AdminAPI, ref pbscommon.SnapshotRef, keep pbscommon.KeepRules) {
	tv := tview.NewTextView().SetDynamicColors(true).SetScrollable(true)
	tv.SetBorder(true).SetTitle(" Prune " + ref.String() + ": preview ").SetBackgroundColor(colPanel)
	foot := tview.NewTextView().SetDynamicColors(true)
	foot.SetText(" " + tag(colDim) + "dry run...")
	remove := -1
	go func() {
		items, err := api.PruneGroup(ref, keep, true)
		m.a.app.QueueUpdateDraw(func() {
			if err != nil {
				tv.SetText(tag(colErr) + tview.Escape(describeErr(err)))
				foot.SetText(" " + tag(colDim) + "Esc closes")
				return
			}
			var text string
			text, remove = pruneText(items)
			tv.SetText(text)
			if remove == 0 {
				foot.SetText(" " + tag(colDim) + "Nothing to remove.  Esc closes")
			} else {
				foot.SetText(" " + tag(colWarn) + fmt.Sprintf("Press y to remove these %d snapshot(s) (it cannot be undone), Esc to cancel", remove))
			}
		})
	}()
	tv.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		switch {
		case ev.Key() == tcell.KeyEscape:
			m.a.closeModal("mgprune")
			return nil
		case ev.Key() == tcell.KeyRune && (ev.Rune() == 'y' || ev.Rune() == 'Y') && remove > 0:
			n := remove
			remove = -1
			m.a.closeModal("mgprune")
			m.do(func() error {
				items, err := api.PruneGroup(ref, keep, false)
				if err == nil {
					_, n = pruneText(items)
				}
				return err
			}, fmt.Sprintf("prune of %s removed %d snapshot(s)", ref.String(), n), m.load)
			return nil
		}
		return ev
	})
	flex := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(tv, 0, 1, true).AddItem(foot, 1, 0, false)
	m.a.modal = true
	m.a.pages.AddPage("mgprune", flex, true, false)
	m.a.pages.SwitchToPage("mgprune")
	m.a.app.SetFocus(tv)
}

// ---- tasks ------------------------------------------------------------------------

// startTask runs a call that starts a server task and shows the task's log.
func (m *manageView) startTask(title string, start func() (string, error), after func()) {
	go func() {
		upid, err := start()
		m.a.app.QueueUpdateDraw(func() {
			if err != nil {
				m.a.errorBox(describeErr(err))
				return
			}
			m.taskView(title, upid, after)
		})
	}()
}

// taskView follows a server task's log until it ends (every second); s asks
// the server to stop it, Esc closes the window (the task goes on).
func (m *manageView) taskView(title, upid string, after func()) {
	api := m.api()
	tv := tview.NewTextView().SetDynamicColors(true).SetScrollable(true).SetWrap(true)
	tv.SetBorder(true).SetTitle(" " + tview.Escape(title) + " ").SetBackgroundColor(colPanel)
	foot := tview.NewTextView().SetDynamicColors(true)
	stop := make(chan struct{})
	var once sync.Once
	closeView := func() {
		once.Do(func() { close(stop) })
		m.a.closeModal("mgtask")
		if after != nil {
			after()
		}
	}
	running := true
	setFoot := func(state string) {
		keys := tag(colDim) + "Esc closes (the task goes on)"
		if running {
			keys = tag(colKey) + "s" + tag(colDim) + " stop the task   " + keys
		} else {
			keys = tag(colDim) + "Esc closes"
		}
		foot.SetText(" " + state + "   " + keys)
	}
	setFoot(tag(colDim) + "running")
	go func() {
		next := 0
		for {
			st, err := api.TaskStatus(upid)
			var lines []pbscommon.TaskLogLine
			if err == nil {
				lines, err = api.TaskLog(upid, next, 500)
			}
			m.a.app.QueueUpdateDraw(func() {
				if err != nil {
					_, _ = fmt.Fprintf(tv, "%s%s[-]\n", tag(colErr), tview.Escape(describeErr(err)))
					return
				}
				for _, l := range lines {
					_, _ = fmt.Fprintln(tv, colourLogLine(l.T))
				}
				tv.ScrollToEnd()
				if st.Status == "stopped" {
					running = false
					switch {
					case st.Failed():
						setFoot(tag(colErr) + "failed: " + tview.Escape(st.ExitStatus))
					default:
						setFoot(tag(colOK) + "ended: " + tview.Escape(st.ExitStatus))
					}
				}
			})
			for _, l := range lines {
				next = l.N + 1
			}
			if err != nil || st.Status == "stopped" {
				return
			}
			select {
			case <-stop:
				return
			case <-time.After(time.Second):
			}
		}
	}()
	tv.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		switch {
		case ev.Key() == tcell.KeyEscape:
			closeView()
			return nil
		case ev.Key() == tcell.KeyRune && ev.Rune() == 's' && running:
			m.a.confirm("Stop this task?\n"+upid, func() {
				go func() {
					err := api.StopTask(upid)
					m.a.app.QueueUpdateDraw(func() {
						if err != nil {
							m.a.errorBox(describeErr(err))
						} else {
							m.a.setFlash("asked the server to stop the task")
						}
					})
				}()
			})
			return nil
		}
		return ev
	})
	flex := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(tv, 0, 1, true).AddItem(foot, 1, 0, false)
	m.a.modal = true
	m.a.pages.AddPage("mgtask", flex, true, false)
	m.a.pages.SwitchToPage("mgtask")
	m.a.app.SetFocus(tv)
}

// taskName names a task by its kind and what it worked on.
func taskName(t pbscommon.ServerTask) string {
	kinds := map[string]string{"garbage_collection": "Garbage collection", "prune": "Prune", "verify": "Verify", "verificationjob": "Verify",
		"backup": "Backup", "reader": "Restore or read", "sync": "Sync", "move-group": "Move group", "move-namespace": "Move namespace"}
	k := kinds[t.WorkerType]
	if k == "" {
		k = t.WorkerType
	}
	if t.WorkerID == "" {
		return k
	}
	id := t.WorkerID
	for _, r := range [][2]string{{`\x2d`, "-"}, {`\x3a`, ":"}, {`\x2f`, "/"}} {
		id = strings.ReplaceAll(id, r[0], r[1])
	}
	return k + ": " + id
}

func (m *manageView) tasksWindow() {
	api := m.api()
	if api == nil {
		return
	}
	m.mu.Lock()
	login := m.sess.Login
	m.mu.Unlock()
	tbl := tview.NewTable().SetSelectable(true, false).SetFixed(1, 0)
	tbl.SetBorder(true).SetBackgroundColor(colPanel)
	tbl.SetSelectedStyle(onColour(colSel))
	foot := tview.NewTextView().SetDynamicColors(true)
	foot.SetText(" " + tag(colKey) + "Enter" + tag(colDim) + " the task's log   " + tag(colKey) + "s" + tag(colDim) + " stop it   " +
		tag(colKey) + "a" + tag(colDim) + " running only, or ended too   " + tag(colKey) + "r" + tag(colDim) + " refresh   Esc back")
	all := false
	var tasks []pbscommon.ServerTask
	load := func() {
		title := " Running tasks of " + login + " "
		if all {
			title = " Tasks of " + login + " (ended ones too) "
		}
		tbl.SetTitle(title)
		go func() {
			list, err := api.ListTasks(all, 200, login)
			m.a.app.QueueUpdateDraw(func() {
				tasks = list
				tbl.Clear()
				for i, h := range []string{"Started", "Ended", "Task", "State"} {
					tbl.SetCell(0, i, tview.NewTableCell(h).SetTextColor(colHead).SetSelectable(false).SetExpansion(1))
				}
				if err != nil {
					tbl.SetCell(1, 0, tview.NewTableCell(describeErr(err)).SetTextColor(colErr))
					return
				}
				if len(list) == 0 {
					tbl.SetCell(1, 0, tview.NewTableCell("no tasks").SetTextColor(colDim).SetSelectable(false))
				}
				for i, t := range list {
					state, c := t.Status, colOK
					switch {
					case t.Running():
						state, c = "running", colWarn
					case state != "OK" && !strings.HasPrefix(state, "WARNINGS"):
						c = colErr
					}
					ended := ""
					if t.EndTime > 0 {
						ended = when(time.Unix(t.EndTime, 0))
					}
					tbl.SetCell(i+1, 0, tview.NewTableCell(when(time.Unix(t.StartTime, 0))).SetTextColor(colText))
					tbl.SetCell(i+1, 1, tview.NewTableCell(ended).SetTextColor(colDim))
					tbl.SetCell(i+1, 2, tview.NewTableCell(tview.Escape(taskName(t))).SetTextColor(colText))
					tbl.SetCell(i+1, 3, tview.NewTableCell(tview.Escape(state)).SetTextColor(c))
				}
				selectTop(tbl)
			})
		}()
	}
	selected := func() (pbscommon.ServerTask, bool) {
		row, _ := tbl.GetSelection()
		if row < 1 || row > len(tasks) {
			return pbscommon.ServerTask{}, false
		}
		return tasks[row-1], true
	}
	tbl.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		switch {
		case ev.Key() == tcell.KeyEscape:
			m.a.closeModal("mgtasks")
			return nil
		case ev.Key() == tcell.KeyEnter:
			if t, ok := selected(); ok {
				m.a.closeModal("mgtasks")
				m.taskView(taskName(t), t.UPID, nil)
			}
			return nil
		case ev.Key() == tcell.KeyRune && ev.Rune() == 'a':
			all = !all
			load()
			return nil
		case ev.Key() == tcell.KeyRune && ev.Rune() == 'r':
			load()
			return nil
		case ev.Key() == tcell.KeyRune && ev.Rune() == 's':
			t, ok := selected()
			if !ok {
				return nil
			}
			if !t.Running() {
				m.a.setFlash("not available: the task has ended")
				return nil
			}
			m.a.confirm("Stop this task?\n"+taskName(t), func() {
				go func() {
					err := api.StopTask(t.UPID)
					m.a.app.QueueUpdateDraw(func() {
						if err != nil {
							m.a.errorBox(describeErr(err))
						}
						load()
					})
				}()
			})
			return nil
		}
		return ev
	})
	flex := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(tbl, 0, 1, true).AddItem(foot, 1, 0, false)
	m.a.modal = true
	m.a.pages.AddPage("mgtasks", flex, true, false)
	m.a.pages.SwitchToPage("mgtasks")
	m.a.app.SetFocus(tbl)
	load()
}

// ---- datastore ----------------------------------------------------------------------

func (m *manageView) datastoreWindow() {
	m.mu.Lock()
	sess := m.sess
	m.mu.Unlock()
	if sess == nil {
		return
	}
	api := sess.In("")
	text := tview.NewTextView().SetDynamicColors(true).SetWrap(true)
	text.SetText(tag(colDim) + "reading the datastore...")
	form := styleForm(tview.NewForm())
	form.SetTitle(" Datastore " + sess.Datastore + " ")
	var gcWhy string
	closed := false // UI goroutine only
	cancel := func() { closed = true; m.a.closeModal("mgform") }
	form.AddFormItem(formHint{text})
	text.SetSize(6, 0)
	form.AddButton("Start garbage collection", func() {
		if gcWhy != "" {
			m.a.errorBox("Garbage collection is not available: " + gcWhy)
			return
		}
		closed = true
		m.a.closeModal("mgform")
		m.a.confirm("Start garbage collection on "+sess.Datastore+"?\n\nIt frees the space of data no snapshot uses any more (after snapshots were removed or pruned). It removes no snapshot. The whole datastore is checked; on a big one it can take hours. Backups can go on meanwhile.", func() {
			m.startTask("Garbage collection of "+sess.Datastore, api.StartGarbageCollection, nil)
		})
	})
	form.AddButton("Close", cancel)
	m.a.formModal("mgform", form, 84, cancel)
	form.SetFocus(1) // the first button, not the text
	m.a.app.SetFocus(form)
	go func() {
		u, err := api.DatastoreStatus()
		r, rerr := api.DatastoreRights("")
		m.a.app.QueueUpdateDraw(func() {
			if closed {
				return
			}
			var b strings.Builder
			if err != nil {
				b.WriteString(tag(colErr) + "Use: " + tview.Escape(describeErr(err)) + "\n")
			} else {
				pct := 0.0
				if u.Total > 0 {
					pct = float64(u.Used) * 100 / float64(u.Total)
				}
				fmt.Fprintf(&b, "%s %s\n%sSize %s   Used %s (%.0f %%)   Free %s\n", bar(pct, 40, colAccent), "", tag(colText), human(float64(u.Total)), human(float64(u.Used)), pct, human(float64(u.Avail)))
			}
			if rerr == nil && !r.CanModify() {
				gcWhy = "this login has no Modify right on the datastore"
				b.WriteString("\n" + tag(colDim) + "Garbage collection: not available (" + gcWhy + ").")
				// Greyed out, not hidden; Close takes the focus.
				form.GetButton(0).SetDisabled(true)
				form.SetFocus(2)
				m.a.app.SetFocus(form)
			} else {
				b.WriteString("\n" + tag(colDim) + "Garbage collection frees the space of removed snapshots; it removes no snapshot.")
			}
			text.SetText(b.String())
		})
	}()
}

// ---- namespaces ---------------------------------------------------------------------

func parentNS(ns string) string {
	if i := strings.LastIndex(ns, "/"); i >= 0 {
		return ns[:i]
	}
	return ""
}

func (m *manageView) namespacesWindow() {
	m.mu.Lock()
	sess := m.sess
	m.mu.Unlock()
	if sess == nil {
		return
	}
	root := sess.In("")
	tbl := tview.NewTable().SetSelectable(true, false).SetFixed(1, 0)
	tbl.SetBorder(true).SetTitle(" Namespaces of " + sess.Datastore + " ").SetBackgroundColor(colPanel)
	tbl.SetSelectedStyle(onColour(colSel))
	foot := tview.NewTextView().SetDynamicColors(true)
	foot.SetText(" " + tag(colKey) + "Enter" + tag(colDim) + " show its backups   " + tag(colKey) + "c" + tag(colDim) + " create one inside it   " +
		tag(colKey) + "m" + tag(colDim) + " move it   " + tag(colKey) + "x" + tag(colDim) + " remove it   Esc back")
	rights := map[string]pbscommon.DatastoreRights{}
	var list []pbscommon.NamespaceInfo
	fill := func() {
		m.mu.Lock()
		list = append([]pbscommon.NamespaceInfo(nil), m.namespaces...)
		m.mu.Unlock()
		tbl.Clear()
		for i, h := range []string{"Namespace", "Comment", "Can"} {
			tbl.SetCell(0, i, tview.NewTableCell(h).SetTextColor(colHead).SetSelectable(false).SetExpansion(1))
		}
		for i, n := range list {
			depth := 0
			if n.NS != "" {
				depth = strings.Count(n.NS, "/")
			}
			can := ""
			if r, ok := rights[n.NS]; ok && r != nil {
				if r.CanModify() {
					can = "create, move"
				} else {
					can = "(no Modify right: create, move)"
				}
			}
			tbl.SetCell(i+1, 0, tview.NewTableCell(strings.Repeat("  ", depth)+nsName(n.NS)).SetTextColor(colText))
			tbl.SetCell(i+1, 1, tview.NewTableCell(n.Comment).SetTextColor(colDim))
			tbl.SetCell(i+1, 2, tview.NewTableCell(can).SetTextColor(colDim))
		}
	}
	loadRights := func() {
		m.mu.Lock()
		names := make([]string, 0, len(m.namespaces))
		for _, n := range m.namespaces {
			names = append(names, n.NS)
		}
		m.mu.Unlock()
		go func() {
			got := map[string]pbscommon.DatastoreRights{}
			for _, n := range names {
				if r, err := root.DatastoreRights(n); err == nil {
					got[n] = r
				} else {
					got[n] = nil
				}
			}
			m.a.app.QueueUpdateDraw(func() { rights = got; fill() })
		}()
	}
	fill()
	selectTop(tbl)
	loadRights()
	// whyModify: "" when the login may change namespace ns (or PBS did not say).
	whyModify := func(ns string) string {
		if r, ok := rights[ns]; ok && r != nil && !r.CanModify() {
			if ns == "" {
				return "this login has no Modify right on the datastore's root"
			}
			return "this login has no Modify right on " + ns
		}
		return ""
	}
	selected := func() (string, bool) {
		row, _ := tbl.GetSelection()
		if row < 1 || row > len(list) {
			return "", false
		}
		return list[row-1].NS, true
	}
	again := func() {
		m.reloadNamespaces(func() { m.namespacesWindow() })
	}
	tbl.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		ns, ok := selected()
		switch {
		case ev.Key() == tcell.KeyEscape:
			m.a.closeModal("mgns")
			return nil
		case ev.Key() == tcell.KeyEnter && ok:
			m.a.closeModal("mgns")
			m.showNS(ns)
			return nil
		case ev.Key() != tcell.KeyRune || !ok:
			return ev
		}
		switch ev.Rune() {
		case 'c':
			if m.refuse(whyModify(ns)) {
				return nil
			}
			name := tview.NewInputField().SetLabel("Name ").SetFieldWidth(32)
			form := styleForm(tview.NewForm()).AddFormItem(name)
			form.SetTitle(" New namespace inside " + nsName(ns) + " ")
			addHint(form, tag(colDim)+"Letters, digits, dot, dash and underscore; at most 7 levels deep.", 2)
			cancel := func() { m.a.closeModal("mgform") }
			form.AddButton("Create", func() {
				n := strings.TrimSpace(name.GetText())
				if n == "" || strings.Contains(n, "/") {
					return
				}
				full := n
				if ns != "" {
					full = ns + "/" + n
				}
				m.a.closeModal("mgform")
				m.do(func() error { return root.CreateNamespace(full) }, "created the namespace "+full, func() { m.reloadNamespaces(nil) })
			})
			form.AddButton("Cancel", cancel)
			m.a.closeModal("mgns")
			m.a.formModal("mgform", form, 70, cancel)
		case 'm':
			if ns == "" {
				m.a.setFlash("not available: the root namespace cannot be moved")
				return nil
			}
			if m.refuse(whyModify(ns)) {
				return nil
			}
			targets := m.nsOptions(func(n string) bool { return n == ns || strings.HasPrefix(n, ns+"/") || n == parentNS(ns) })
			if len(targets) == 0 {
				m.a.setFlash("not available: there is nowhere else to move it")
				return nil
			}
			var names []string
			for _, n := range targets {
				names = append(names, nsName(n))
			}
			to := tview.NewDropDown().SetLabel("Move into ").SetOptions(names, nil).SetCurrentOption(0)
			merge := tview.NewCheckbox().SetLabel("Merge into groups of the same name there ").SetChecked(true)
			form := styleForm(tview.NewForm()).AddFormItem(to).AddFormItem(merge)
			form.SetTitle(" Move namespace " + ns + " ")
			addHint(form, tag(colDim)+"It goes below the namespace chosen, with everything in it, and is then removed from where it was.", 2)
			cancel := func() { m.a.closeModal("mgform") }
			form.AddButton("Move", func() {
				i, _ := to.GetCurrentOption()
				leaf := ns[strings.LastIndex(ns, "/")+1:]
				dest := leaf
				if targets[i] != "" {
					dest = targets[i] + "/" + leaf
				}
				mg := merge.IsChecked()
				m.a.closeModal("mgform")
				m.startTask("Move namespace "+ns+" to "+dest, func() (string, error) { return root.MoveNamespace(ns, dest, -1, true, mg) }, func() { m.reloadNamespaces(nil) })
			})
			form.AddButton("Cancel", cancel)
			m.a.closeModal("mgns")
			m.a.formModal("mgform", form, 80, cancel)
		case 'x':
			if ns == "" {
				m.a.setFlash("not available: the root namespace is always there")
				return nil
			}
			if m.refuse(whyModify(parentNS(ns))) {
				return nil
			}
			m.a.closeModal("mgns")
			m.deleteNamespace(root, ns, again)
		default:
			return ev
		}
		return nil
	})
	flex := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(tbl, 0, 1, true).AddItem(foot, 1, 0, false)
	m.a.modal = true
	m.a.pages.AddPage("mgns", flex, true, false)
	m.a.pages.SwitchToPage("mgns")
	m.a.app.SetFocus(tbl)
}

// deleteNamespace counts what is in the namespace and below it, then asks:
// an empty one is removed as it is; one with backups only with them, after a
// second question that names how many.
func (m *manageView) deleteNamespace(root AdminAPI, ns string, again func()) {
	m.mu.Lock()
	sess := m.sess
	var below []string
	for _, n := range m.namespaces {
		if n.NS == ns || strings.HasPrefix(n.NS, ns+"/") {
			below = append(below, n.NS)
		}
	}
	m.mu.Unlock()
	go func() {
		groups, snaps := 0, 0
		for _, n := range below {
			if list, err := sess.In(n).ListDatastoreGroups(); err == nil {
				groups += len(list)
				for _, g := range list {
					snaps += g.BackupCount
				}
			}
		}
		m.a.app.QueueUpdateDraw(func() {
			if groups == 0 {
				m.a.confirm(fmt.Sprintf("Remove the namespace %s?\nIt and the %d namespace(s) in it hold no backups.", ns, len(below)-1), func() {
					m.do(func() error { return root.DeleteNamespace(ns, false) }, "removed the namespace "+ns, func() { m.reloadNamespaces(nil) })
				})
				return
			}
			m.a.confirm(fmt.Sprintf("The namespace %s and the %d namespace(s) below it hold %d backup group(s) with %d snapshot(s).\n\nRemove them all with it? Protected snapshots stay, and so do the namespaces that hold them. It cannot be undone.", ns, len(below)-1, groups, snaps), func() {
				m.do(func() error { return root.DeleteNamespace(ns, true) }, fmt.Sprintf("removed the namespace %s with %d snapshot(s)", ns, snaps), func() { m.reloadNamespaces(nil) })
			})
		})
	}()
}
