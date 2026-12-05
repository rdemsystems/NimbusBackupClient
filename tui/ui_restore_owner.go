package tui

import (
	"os"
	"runtime"
	"strings"
	"sync/atomic"

	"github.com/rivo/tview"

	"pbscommon"
)

// Owner mapping in the Restore screen (GAP-1 of the restore matrix): give
// every restored file one owner, or restore some recorded uids and gids as
// others, for a restore onto a computer where the same people have other
// numbers. It changes anything only in a restore run as root on Unix, so the
// fields are shown there only. The official client has no such option.

// restoreOwnerFields are the screen's owner fields (nil where not shown).
var restoreOwnerFields struct {
	owner, mapUID, mapGID *tview.InputField
}

// restoreOwnerMap is the map the next restore uses (restoreFiles reads it);
// nil restores the recorded owners.
var restoreOwnerMap atomic.Pointer[pbscommon.OwnerMap]

// ownerFieldsShown: only a root restore on Unix puts owners back.
func ownerFieldsShown() bool {
	return runtime.GOOS != "windows" && os.Geteuid() == 0
}

// addOwnerFields adds the owner fields to the destination form.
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
	r.destForm.AddFormItem(f.owner).AddFormItem(f.mapUID).AddFormItem(f.mapGID)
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
