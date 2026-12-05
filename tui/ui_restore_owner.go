package tui

import (
	"os"
	"runtime"
	"strings"
	"sync/atomic"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"pbscommon"
)

// Owner mapping in the Restore screen (GAP-1 of the restore matrix): give
// every restored file one owner, or restore some recorded uids and gids as
// others, for a restore onto a computer where the same people have other
// numbers. It changes anything only in a restore run as root on Unix, so the
// Owners button, before Restore and Back on the destination step, is shown
// there only; it opens a small form of its own, so the destination step's
// fields and keys stay as they are. The official client has no such option.

// restoreOwnerFields are the Owners form's fields (nil where not shown).
var restoreOwnerFields struct {
	owner, mapUID, mapGID *tview.InputField
}

// restoreOwnerMap is the map the next restore uses (restoreFiles reads it);
// nil restores the recorded owners.
var restoreOwnerMap atomic.Pointer[pbscommon.OwnerMap]

const ownerPage = "owners"

// ownerFieldsShown: only a root restore on Unix puts owners back.
func ownerFieldsShown() bool {
	return runtime.GOOS != "windows" && os.Geteuid() == 0
}

// addOwnerFields adds the Owners button to the destination form (after its
// other buttons) and the Owners form as a page of the restore screen.
func (r *restoreView) addOwnerFields() {
	if !ownerFieldsShown() {
		return
	}
	f := &restoreOwnerFields
	f.owner = tview.NewInputField().SetLabel("Owner of every file ").SetFieldWidth(24).
		SetPlaceholder("as recorded; or user:group")
	f.mapUID = tview.NewInputField().SetLabel("Restore uids as ").SetFieldWidth(24).
		SetPlaceholder("e.g. 1000:1512")
	f.mapGID = tview.NewInputField().SetLabel("Restore gids as ").SetFieldWidth(24).
		SetPlaceholder("e.g. 1000:1512")
	form := styleForm(tview.NewForm()).AddFormItem(f.owner).AddFormItem(f.mapUID).AddFormItem(f.mapGID)
	back := func() {
		r.pages.SwitchToPage("3")
		r.a.app.SetFocus(r.destForm)
	}
	form.AddButton("OK", func() {
		if err := r.takeOwnerMap(); err != nil {
			r.a.errorBox("Owners: " + err.Error())
			return
		}
		r.showOwnerSummary()
		back()
	})
	form.AddButton("As recorded", func() {
		f.owner.SetText("")
		f.mapUID.SetText("")
		f.mapGID.SetText("")
		restoreOwnerMap.Store(nil)
		r.showOwnerSummary()
		back()
	})
	form.SetTitle(" Owners of the restored files (empty: as the backup recorded) ")
	form.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev.Key() == tcell.KeyEscape {
			back()
			return nil
		}
		return ev
	})
	r.pages.AddPage(ownerPage, form, true, false)
	restoreOwnerOpen = func() {
		r.pages.SwitchToPage(ownerPage)
		r.a.app.SetFocus(form)
	}
	// The destination form is built again whenever a choice changes it, so
	// buildDestForm adds the Owners button itself (before Restore and Back).
	r.buildDestForm()
}

// restoreOwnerOpen opens the Owners form; nil where the form is not shown.
var restoreOwnerOpen func()

// showOwnerSummary puts the chosen owners in the destination step's title.
func (r *restoreView) showOwnerSummary() {
	title := " Where to put the files "
	if m := restoreOwnerMap.Load(); m != nil {
		title = " Where to put the files (owners: " + tview.Escape(m.String()) + ") "
	}
	r.destForm.SetTitle(title)
}

// takeOwnerMap reads the owner fields into the map the restore uses, and says
// what is wrong with them.
func (r *restoreView) takeOwnerMap() error {
	restoreOwnerMap.Store(nil)
	f := &restoreOwnerFields
	if f.owner == nil {
		return nil
	}
	list := func(in *tview.InputField) []string {
		if s := strings.TrimSpace(in.GetText()); s != "" {
			return []string{s}
		}
		return nil
	}
	m, err := pbscommon.ParseOwnerMap(f.owner.GetText(), list(f.mapUID), list(f.mapGID))
	if err != nil {
		return err
	}
	restoreOwnerMap.Store(m)
	return nil
}
