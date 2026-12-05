package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"pbscommon"
)

// openManage goes to the Manage screen and waits for the demo's groups.
func openManage(t *testing.T, w, hgt int) *harness {
	t.Helper()
	h := newHarness(t, w, hgt)
	h.typ('0')
	h.waitFor("host/laptop")
	return h
}

// waitDetail waits for the "What can be done" box to say s (its lines may wrap).
func (h *harness) waitDetail(s string) {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	got := ""
	for time.Now().Before(deadline) {
		h.onUI(func() { got = strings.Join(strings.Fields(h.a.mg.detail.GetText(true)), " ") })
		if strings.Contains(got, s) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	h.t.Fatalf("the box never said %q: %q", s, got)
}

func (h *harness) demoSnapCount(ns, id string) int {
	ad := demoBackendOf(h.t, h).admin()
	ad.mu.Lock()
	defer ad.mu.Unlock()
	for _, g := range ad.groups[ns] {
		if g.id == id {
			return len(g.snaps)
		}
	}
	return -1
}

func TestManageScreenOpensWithZeroAndF10(t *testing.T) {
	h := openManage(t, 130, 36)
	for _, s := range []string{"Backup groups", "vm/101", "Namespace root", "Datastore demo", "as demo@pbs!tui", "rights here: Audit, Read, Backup, Prune, Modify"} {
		h.waitFor(s)
	}
	h.typ('1')
	h.waitFor("Running now")
	h.sim.InjectKey(tcell.KeyF10, 0, tcell.ModNone)
	h.waitFor("Backup groups")
}

func TestManageAllTenTabsFitAt80Columns(t *testing.T) {
	h := newHarness(t, 80, 25)
	h.waitFor("service running")
	bar := screenLines(h)[1]
	if !strings.Contains(bar, "0 Mng") || !strings.Contains(bar, "9 Prefs") {
		t.Errorf("the tab bar at 80 columns: %q", bar)
	}
	for _, w := range []int{80, 90, 101, 102, 126, 127, 140} {
		if got := tabBarWidth(tabNamesFor(w)); got > w-1 {
			t.Errorf("width %d: the tab bar needs %d columns", w, got)
		}
	}
	// a click on the tenth tab opens Manage
	h.a.mu.Lock()
	sp := h.a.tabSpans[9]
	h.a.mu.Unlock()
	h.sim.InjectMouse(sp[0]+2, 1, tcell.Button1, tcell.ModNone)
	h.sim.InjectMouse(sp[0]+2, 1, tcell.ButtonNone, tcell.ModNone)
	h.waitFor("Backup groups")
}

func TestManageRemovesASnapshotAfterAskingAndKeepsProtectedOnes(t *testing.T) {
	h := openManage(t, 130, 36)
	h.key(tcell.KeyEnter, 0) // the snapshots of host/laptop
	h.waitFor("Snapshots of host/laptop")
	h.waitFor("remove this snapshot")
	h.typ('x')
	h.waitFor("Remove 1 snapshot?")
	h.key(tcell.KeyEnter, 0) // Yes
	h.waitFor("removed host/laptop/")
	if n := h.demoSnapCount("", "laptop"); n != 4 {
		t.Fatalf("%d snapshots left, want 4", n)
	}
	// a protected snapshot: the action is greyed out with the reason, and x refuses
	h.key(tcell.KeyEscape, 0)
	h.typ('n')
	h.waitFor("Namespace to show")
	h.key(tcell.KeyDown, 0)
	h.key(tcell.KeyEnter, 0) // office
	h.waitFor("host/files")
	h.key(tcell.KeyEnter, 0)
	h.waitFor("Snapshots of host/files")
	h.key(tcell.KeyDown, 0)
	h.key(tcell.KeyDown, 0)
	h.waitDetail("remove this snapshot (the snapshot is protected")
	h.typ('x')
	h.waitFor("not available: the snapshot is protected")
	if n := h.demoSnapCount("office", "files"); n != 9 {
		t.Fatalf("a protected snapshot was removed: %d left", n)
	}
}

func TestManageGreysOutWhatTheLoginMayNotDo(t *testing.T) {
	h := newHarness(t, 130, 36)
	ad := demoBackendOf(t, h).admin()
	ad.mu.Lock()
	ad.rights = pbscommon.DatastoreRights{"Datastore.Audit": true, "Datastore.Backup": true, "Datastore.Prune": true}
	ad.mu.Unlock()
	h.typ('0')
	h.waitFor("host/laptop")
	h.waitFor("rights here: Audit, Backup, Prune")
	// vm/101 belongs to backup@pbs, not to this login
	h.key(tcell.KeyDown, 0)
	h.waitDetail("move it to another namespace (this login has no Modify right here)")
	h.waitDetail("remove the group with its 3 snapshot(s) (only the group's owner may remove with this login")
	h.typ('x')
	h.waitFor("not available: only the group's owner may remove")
	h.typ('m')
	h.waitFor("not available: this login has no Modify right here")
	// its own group may be pruned
	h.key(tcell.KeyUp, 0)
	h.waitDetail("remove the group with its 5 snapshot(s)")
	h.onUI(func() {
		if txt := h.a.mg.detail.GetText(true); strings.Contains(txt, "5 snapshot(s) (") || strings.Contains(txt, "dry run first (") {
			t.Errorf("the owner's own group is greyed out: %q", txt)
		}
	})
	h.typ('d')
	h.waitFor("Garbage collection: not available")
}

func TestManagePrunesAfterADryRun(t *testing.T) {
	h := openManage(t, 130, 40)
	h.typ('p')
	h.waitFor("Prune host/laptop")
	// keep the last 2 only: clear the defaults (Daily 7, Weekly 4, Monthly 6)
	h.typeText("2")
	time.Sleep(200 * time.Millisecond)
	for i := 0; i < 2; i++ {
		h.key(tcell.KeyTab, 0)
	}
	for i := 0; i < 3; i++ { // Daily, Weekly, Monthly emptied
		h.key(tcell.KeyBackspace2, 0)
		h.key(tcell.KeyTab, 0)
	}
	h.key(tcell.KeyTab, 0) // from Yearly to Preview
	h.key(tcell.KeyEnter, 0)
	h.waitFor("Would remove 3, keep 2 (0 protected).")
	if n := h.demoSnapCount("", "laptop"); n != 5 {
		t.Fatalf("the dry run removed something: %d left", n)
	}
	h.waitFor("Press y to remove these 3 snapshot(s)")
	h.typ('y')
	h.waitFor("prune of host/laptop removed 3 snapshot(s)")
	if n := h.demoSnapCount("", "laptop"); n != 2 {
		t.Fatalf("%d left after the prune, want 2", n)
	}
}

func TestManageNamespacesTasksAndGarbageCollection(t *testing.T) {
	h := openManage(t, 130, 36)
	h.typ('w')
	h.waitFor("Namespaces of demo")
	h.waitFor("office/old")
	h.typ('c')
	h.waitFor("New namespace inside root")
	h.typeText("pm-new")
	time.Sleep(200 * time.Millisecond)
	h.key(tcell.KeyTab, 0)
	h.key(tcell.KeyEnter, 0)
	h.waitFor("created the namespace pm-new")
	ad := demoBackendOf(t, h).admin()
	if !ad.hasNS("pm-new") {
		t.Fatal("the namespace was not created")
	}
	// removing a namespace with backups names them first
	h.typ('w')
	h.waitFor("Namespaces of demo")
	h.key(tcell.KeyDown, 0) // office
	h.typ('x')
	h.waitFor("group(s) with 9 snapshot(s)")
	h.key(tcell.KeyTab, 0) // No
	h.key(tcell.KeyEnter, 0)
	if !ad.hasNS("office") {
		t.Fatal("No removed the namespace")
	}

	// garbage collection: asks, then follows the task's log
	h.typ('d')
	h.waitFor("Datastore demo")
	h.waitFor("Free")
	h.key(tcell.KeyEnter, 0)
	h.waitFor("Start garbage collection on demo?")
	h.key(tcell.KeyEnter, 0)
	h.waitFor("Garbage collection of demo")
	h.waitFor("Removed garbage")
	h.waitFor("ended: OK")
	h.key(tcell.KeyEscape, 0)
	h.typ('t')
	h.waitFor("Running tasks of demo@pbs!tui")
	h.typ('a')
	h.waitFor("Garbage collection: demo")
}

func TestManageNotesAndProtection(t *testing.T) {
	h := openManage(t, 130, 36)
	h.key(tcell.KeyEnter, 0)
	h.waitFor("Snapshots of host/laptop")
	h.waitFor("protect it from prune and removal")
	h.typ('p')
	h.waitFor("host/laptop/2026-12-05T02:00:00Z is protected")
	ad := demoBackendOf(t, h).admin()
	ad.mu.Lock()
	prot := ad.groups[""][0].snaps[0].protected
	ad.mu.Unlock()
	if !prot {
		t.Fatal("p did not protect the snapshot")
	}
	h.typ('e')
	h.waitFor("Notes of host/laptop")
	h.typeText(" checked")
	h.waitFor("nightly checked")
	h.key(tcell.KeyCtrlS, 0)
	h.waitFor("Z saved")
	ad.mu.Lock()
	notes := ad.groups[""][0].snaps[0].notes
	ad.mu.Unlock()
	if notes != "Documents | nightly checked" {
		t.Fatalf("notes %q\n%s", notes, h.screen())
	}
	h.waitDetail("files: list") // the list is read again after the save
	h.typ('f')
	h.waitFor("index.json.blob")
	h.typ('v')
	h.waitFor(`"backup-id": "laptop"`)
}

// TestDumpManageScreens writes the Manage screens as text and HTML when
// TUI_DUMP names a folder.
func TestDumpManageScreens(t *testing.T) {
	dir := os.Getenv("TUI_DUMP")
	if dir == "" {
		t.Skip("TUI_DUMP not set")
	}
	_ = os.MkdirAll(dir, 0o755)
	h := openManage(t, 130, 38)
	shot := func(name string) {
		time.Sleep(300 * time.Millisecond)
		_ = os.WriteFile(filepath.Join(dir, name+".txt"), []byte(h.screen()), 0o644)
		_ = os.WriteFile(filepath.Join(dir, name+".html"), []byte(h.htmlScreen()), 0o644)
	}
	shot("m1-groups")
	h.key(tcell.KeyEnter, 0)
	h.waitFor("remove this snapshot")
	shot("m2-snapshots")
	h.typ('f')
	h.waitFor("index.json.blob")
	shot("m3-files")
	h.key(tcell.KeyEscape, 0)
	h.key(tcell.KeyEscape, 0)
	h.typ('p')
	h.waitFor("Prune host/laptop")
	shot("m4-prune")
	h.key(tcell.KeyEscape, 0)
	h.typ('w')
	h.waitFor("office/old")
	shot("m5-namespaces")
	h.key(tcell.KeyEscape, 0)
	h.typ('d')
	h.waitFor("Free")
	shot("m6-datastore")
	h.key(tcell.KeyEscape, 0)
	h.typ('t')
	h.typ('a')
	h.waitFor("Garbage collection: demo")
	shot("m7-tasks")
}
