package tui

import (
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"pbscommon"
)

// recordingBackend is the demo backend that keeps the last restore job.
type recordingBackend struct {
	*demoBackend
	jobs chan RestoreJob
}

func (b *recordingBackend) RestoreFilesWith(serverID string, s SnapshotInfo, job RestoreJob, progress func(string)) (RestoreResult, error) {
	b.jobs <- job
	return b.demoBackend.RestoreFilesWith(serverID, s, job, progress)
}

// openDemoFiles goes to the file step of the demo's first backup.
func openDemoFiles(h *harness) {
	h.typ('6')
	h.waitFor("host/DESKTOP-01")
	h.key(tcell.KeyEnter, 0)
	h.waitFor("Taken")
	time.Sleep(300 * time.Millisecond)
	h.key(tcell.KeyEnter, 0)
	h.waitFor("todo.txt")
}

// Ticking by pattern, then the options of the destination step reach the
// restore as the shared choices.
func TestRestorePatternsAndOptions(t *testing.T) {
	be := &recordingBackend{demoBackend: newDemoBackend(), jobs: make(chan RestoreJob, 1)}
	h := newHarnessWith(t, be, 140, 46)
	openDemoFiles(h)

	h.typ('p')
	h.waitFor("Tick by pattern")
	h.typeText("*.pdf, !*-09.pdf")
	h.key(tcell.KeyEnter, 0)
	h.waitFor("1 item(s) ticked")
	if got, want := h.a.rs.tickedPaths(), []string{"backup.pxar.didx/Documents/Finance/invoice-2026-10.pdf"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ticked %q, want %q", got, want)
	}

	h.key(tcell.KeyPgDn, 0)
	h.waitFor("Put the files")
	s := h.screen()
	for _, want := range []string{"If a file already exists", "Restore ACLs", "Restore owners", "Verify after restore", "More overwrite options"} {
		if !strings.Contains(s, want) {
			t.Errorf("the destination step lacks %q:\n%s", want, s)
		}
	}
	// Defaults: every detail, keep what is there.
	var job RestoreJob
	h.onUI(func() { job = h.a.rs.job() })
	if job.InPlace || job.Flat || job.Choices.Overwrite.Any() || job.Choices.IgnoreACLs || job.Choices.NoTimes || job.Choices.IgnoreXattrs || job.Choices.IgnorePermissions {
		t.Fatalf("defaults %+v", job)
	}

	// Leave ACLs and times out, replace symbolic links only, flat.
	h.onUI(func() {
		o := &h.a.rs.opt
		o.acls, o.times, o.replace, o.more, o.where = false, false, true, true, whereFlat
		o.kinds = pbscommon.OverwriteKinds{Symlinks: true}
		h.a.rs.rebuildDest()
	})
	h.waitFor("Replace a symbolic link")
	h.onUI(func() { h.a.rs.dest.SetText(t.TempDir()) })
	h.onUI(h.a.rs.start)
	select {
	case job = <-be.jobs:
	case <-time.After(5 * time.Second):
		t.Fatal("no restore started")
	}
	c := job.Choices
	if !job.Flat || !c.IgnoreACLs || !c.NoTimes || c.IgnoreXattrs || c.Overwrite != (pbscommon.OverwriteKinds{Symlinks: true}) {
		t.Fatalf("job %+v", job)
	}
	if !reflect.DeepEqual(job.Includes, []string{"backup.pxar.didx/Documents/Finance/invoice-2026-10.pdf"}) {
		t.Fatalf("includes %q", job.Includes)
	}
	h.waitFor("Restore finished")
}

// In place greys out the folder and the overwrite choice, and asks first.
func TestRestoreInPlaceForm(t *testing.T) {
	be := &recordingBackend{demoBackend: newDemoBackend(), jobs: make(chan RestoreJob, 1)}
	h := newHarnessWith(t, be, 140, 46)
	openDemoFiles(h)
	h.typ('a')
	h.key(tcell.KeyPgDn, 0)
	h.waitFor("Put the files")
	h.onUI(func() {
		h.a.rs.opt.where = whereInPlace
		h.a.rs.rebuildDest()
	})
	h.waitFor("In place replaces what is there")
	h.onUI(h.a.rs.start)
	h.waitFor("Restore over the original files?")
	h.key(tcell.KeyEnter, 0) // Yes
	job := <-be.jobs
	if !job.InPlace {
		t.Fatalf("job %+v", job)
	}
	h.waitFor(`C:\Users\demo\Documents`)
}

func TestRestoreFormStateChoices(t *testing.T) {
	o := defaultRestoreFormState()
	if c := o.choices(); c != (pbscommon.RestoreChoices{}) {
		t.Fatalf("defaults %+v", c)
	}
	o.replace = true
	if c := o.choices(); c.Overwrite != pbscommon.OverwriteAll() {
		t.Fatalf("replace %+v", c)
	}
	o.owners, o.perms, o.xattrs = false, false, false
	if c := o.choices(); !c.IgnoreOwnership || !c.IgnorePermissions || !c.IgnoreXattrs {
		t.Fatalf("off %+v", c)
	}
}

func TestFlatRewriterAndIncludes(t *testing.T) {
	sep := "/"
	if runtime.GOOS == "windows" {
		sep = `\`
	}
	rw := flatRewriter("D", []string{"a/b/one.txt", "a/b/c"})
	if got := rw("a/b/one.txt"); got != "D"+sep+"one.txt" {
		t.Errorf("file: %q", got)
	}
	if got := rw("a/b/c/x"); got != "D"+sep+"c"+sep+"x" {
		t.Errorf("below: %q", got)
	}
	if rw("a") != "" || rw("a/b") != "" || rw("") != "" {
		t.Error("folders above the ticked items are written")
	}
	mine, use := archiveIncludes("x.pxar.didx", []string{"x.pxar.didx/a", "y.pxar.didx/b"})
	if !use || !reflect.DeepEqual(mine, []string{"a"}) {
		t.Errorf("%q %v", mine, use)
	}
	if mine, use := archiveIncludes("x.pxar.didx", []string{"x.pxar.didx"}); !use || mine != nil {
		t.Errorf("whole: %q %v", mine, use)
	}
	if _, use := archiveIncludes("z.pxar.didx", []string{"x.pxar.didx/a"}); use {
		t.Error("an archive with nothing ticked is used")
	}
}

func TestInPlaceRoot(t *testing.T) {
	host := "SOME-OTHER-HOST-XYZ"
	m := &pbscommon.BackupMeta{OriginalPath: "/data/x", Hostname: host, OS: runtime.GOOS}
	if _, err := inPlaceRoot(m, false); err == nil || !strings.Contains(err.Error(), host) {
		t.Fatalf("another computer's backup: %v", err)
	}
	if root, err := inPlaceRoot(m, true); err != nil || root == "" {
		t.Fatalf("allowed: %q %v", root, err)
	}
	m.OS = "plan9"
	if _, err := inPlaceRoot(m, true); err == nil {
		t.Fatal("another system's backup was taken")
	}
	if _, err := inPlaceRoot(nil, true); err == nil {
		t.Fatal("no meta was taken")
	}
	if !sameHost("WIN-A", "win-a.local") || sameHost("a", "b") {
		t.Fatal("sameHost")
	}
}
