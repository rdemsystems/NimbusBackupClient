package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"pbscommon"
)

// otherSystemBackend is the demo backend whose snapshots come from a
// computer with other accounts.
type otherSystemBackend struct {
	*recordingBackend
	check pbscommon.ACLAccountCheck
}

func (b *otherSystemBackend) CheckRestoreACLs(string, SnapshotInfo, string) (pbscommon.ACLAccountCheck, error) {
	return b.check, nil
}

// From another system the destination step starts with Restore ACLs
// unticked and asks; "Restore ACLs" ticks it again.
func TestRestoreAsksACLsFromAnotherSystem(t *testing.T) {
	be := &otherSystemBackend{
		recordingBackend: &recordingBackend{demoBackend: newDemoBackend(), jobs: make(chan RestoreJob, 1)},
		check: pbscommon.ACLAccountCheck{Different: true, UnknownCount: 2,
			Unknown: []string{"S-1-5-21-1-2-3-1001", "S-1-5-21-1-2-3-1002"},
			Reason:  "2 accounts named in these files' permissions do not exist on this computer."},
	}
	h := newHarnessWith(t, be, 140, 46)
	openDemoFiles(h)
	time.Sleep(300 * time.Millisecond) // the check runs once the file list is read
	h.typ('a')
	h.key(tcell.KeyPgDn, 0)
	h.waitFor("Keep ACLs off")
	h.waitFor("S-1-5-21-1-2-3-1001")
	var acls bool
	h.onUI(func() { acls = h.a.rs.opt.acls })
	if acls {
		t.Fatal("Restore ACLs is still ticked while asking")
	}
	h.key(tcell.KeyTab, 0) // to "Restore ACLs"
	h.key(tcell.KeyEnter, 0)
	h.waitFor("Put the files")
	h.onUI(func() { acls = h.a.rs.opt.acls })
	if !acls {
		t.Fatal("Restore ACLs was not ticked again")
	}
	// Asked once per snapshot: back and forward again does not ask again.
	h.key(tcell.KeyEscape, 0)
	h.waitFor("todo.txt")
	h.key(tcell.KeyPgDn, 0)
	h.waitFor("Put the files")
	time.Sleep(300 * time.Millisecond)
	if s := h.screen(); strings.Contains(s, "Keep ACLs off") {
		t.Fatal("asked a second time")
	}
}

// From the same system nothing is asked and ACLs stay ticked.
func TestRestoreNoACLQuestionSameSystem(t *testing.T) {
	be := &otherSystemBackend{recordingBackend: &recordingBackend{demoBackend: newDemoBackend(), jobs: make(chan RestoreJob, 1)}}
	h := newHarnessWith(t, be, 140, 46)
	openDemoFiles(h)
	time.Sleep(300 * time.Millisecond)
	h.typ('a')
	h.key(tcell.KeyPgDn, 0)
	h.waitFor("Put the files")
	time.Sleep(300 * time.Millisecond)
	if s := h.screen(); strings.Contains(s, "Keep ACLs off") {
		t.Fatal("asked on the same system")
	}
	var acls bool
	h.onUI(func() { acls = h.a.rs.opt.acls })
	if !acls {
		t.Fatal("Restore ACLs unticked on the same system")
	}
}
