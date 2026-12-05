package tui

// Restore ACLs starts ticked. When the snapshot's ACLs name accounts this
// computer does not have (another computer, or this one reinstalled), the
// destination step starts with it unticked and asks once, as the app does:
// such ACLs can leave files only an administrator can open. The check is
// pbscommon.CheckACLAccounts, the same as salvanza-cli's warning and the
// app's.

import (
	"fmt"
	"strings"

	"github.com/rivo/tview"
	"pbscommon"
)

// aclCheckBackend checks a snapshot's ACL accounts. An extra interface
// beside Backend; a backend without it never asks.
type aclCheckBackend interface {
	CheckRestoreACLs(serverID string, s SnapshotInfo, passphrase string) (pbscommon.ACLAccountCheck, error)
}

func (b *serviceBackend) CheckRestoreACLs(serverID string, s SnapshotInfo, passphrase string) (pbscommon.ACLAccountCheck, error) {
	acc, err := b.access(serverID)
	if err != nil {
		return pbscommon.ACLAccountCheck{}, err
	}
	c, err := acc.clientFor(s, passphrase)
	if err != nil {
		return pbscommon.ACLAccountCheck{}, err
	}
	c.Connect(true, s.Type)
	defer c.Close()
	meta, _ := c.DownloadFileMeta() // none: the same system as far as we can tell
	return pbscommon.CheckACLAccounts(meta), nil
}

// startACLCheck runs the check in the background once the snapshot's files
// are listed. A disk image is not checked: its files' permissions come
// from the image itself.
func (r *restoreView) startACLCheck(s SnapshotInfo, passphrase string) {
	be, ok := r.a.be.(aclCheckBackend)
	if !ok || s.isImage() {
		return
	}
	srv := r.serverID()
	go func() {
		c, err := be.CheckRestoreACLs(srv, s, passphrase)
		if err != nil {
			return // cannot tell: ACLs stay on, as the command line
		}
		r.a.app.QueueUpdateDraw(func() {
			r.mu.Lock()
			same := r.snap.Type == s.Type && r.snap.BackupID == s.BackupID && r.snap.Time.Equal(s.Time)
			if same {
				r.aclCheck = &c
			}
			r.mu.Unlock()
			if same && r.step == 3 {
				r.askACLsIfOtherSystem()
			}
		})
	}()
}

// askACLsIfOtherSystem unticks Restore ACLs and asks, once per snapshot,
// when the check found accounts this computer does not have.
func (r *restoreView) askACLsIfOtherSystem() {
	r.mu.Lock()
	c, asked := r.aclCheck, r.aclAsked
	r.mu.Unlock()
	a := r.a
	if c == nil || !c.Different || asked || a.modal {
		return
	}
	r.mu.Lock()
	r.aclAsked = true
	r.mu.Unlock()
	r.opt.acls = false
	r.rebuildDest()
	m := tview.NewModal().SetText(aclQuestion(*c)).AddButtons([]string{"Keep ACLs off", "Restore ACLs"})
	m.SetBackgroundColor(colPanel).SetTextColor(colText)
	m.SetButtonBackgroundColor(colAccent).SetButtonStyle(onColour(colAccent))
	m.SetDoneFunc(func(_ int, label string) {
		a.pages.RemovePage("aclcheck")
		a.modal = false
		if label == "Restore ACLs" {
			r.opt.acls = true
			r.rebuildDest()
		}
		a.app.SetFocus(r.destForm)
	})
	a.modal = true
	a.pages.AddPage("aclcheck", m, true, true)
	a.app.SetFocus(m)
}

// aclQuestion is the question's text.
func aclQuestion(c pbscommon.ACLAccountCheck) string {
	var b strings.Builder
	b.WriteString(c.Reason)
	if len(c.Unknown) > 0 {
		fmt.Fprintf(&b, "\n\nNot found here: %s", strings.Join(c.Unknown, ", "))
		if c.UnknownCount > len(c.Unknown) {
			fmt.Fprintf(&b, " and %d more", c.UnknownCount-len(c.Unknown))
		}
	}
	b.WriteString("\n\nRestore ACLs is unticked, so the files take the permissions of the folder they go into. Keep it off (recommended), or restore the ACLs anyway?")
	return b.String()
}
