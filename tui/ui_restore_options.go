package tui

// The Restore screen's options (destination step) and ticking by pattern:
// every choice salvanza-cli restore and the app have. The choices are
// pbscommon.RestoreChoices, decided by the same code as the command line's
// and the app's (pbscommon/restore_finish.go, restore_patterns.go).

import (
	"fmt"
	"runtime"
	"sort"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"pbscommon"
)

// Where the files go (the destination step's first choice).
const (
	whereKeepTree = iota // into a folder, with the folders above the ticked items
	whereFlat            // into a folder, the ticked items only
	whereInPlace         // back to where they were backed up from
)

var restoreWhereChoices = []string{
	"Into a folder, keeping the folder tree",
	"Into a folder, the ticked items without the folders above them",
	"Back where they came from (in place)",
}

// restoreFormState holds the destination step's options while the form is
// built again (it is rebuilt when a choice greys others out).
type restoreFormState struct {
	where   int
	cross   bool // in place: allow another computer's backup
	replace bool // if a file already exists: replace it
	kinds   pbscommon.OverwriteKinds
	more    bool // the finer overwrite choices are shown
	times   bool
	acls    bool
	xattrs  bool
	perms   bool
	owners  bool
	verify  bool
}

// defaultRestoreFormState restores every detail and keeps what is already
// there, as the window always has.
func defaultRestoreFormState() restoreFormState {
	return restoreFormState{
		kinds: pbscommon.OverwriteAll(),
		times: true, acls: true, xattrs: true, perms: true, owners: true,
	}
}

// choices turns the form's options into the shared restore choices.
func (o restoreFormState) choices() pbscommon.RestoreChoices {
	c := pbscommon.RestoreChoices{
		IgnoreACLs: !o.acls, IgnoreXattrs: !o.xattrs, IgnorePermissions: !o.perms,
		IgnoreOwnership: !o.owners, NoTimes: !o.times,
	}
	if o.replace {
		c.Overwrite = o.kinds
	}
	return c
}

// job is the restore the form describes, for the ticked items.
func (r *restoreView) job() RestoreJob {
	o := r.opt
	return RestoreJob{
		Includes:       r.includes(),
		Dest:           strings.TrimSpace(r.dest.GetText()),
		InPlace:        o.where == whereInPlace,
		AllowCrossHost: o.cross,
		Flat:           o.where == whereFlat,
		Verify:         o.verify,
		Choices:        o.choices(),
	}
}

// rebuildDest builds the form again after a choice changed what applies,
// keeping the focus on the same item.
func (r *restoreView) rebuildDest() {
	idx, _ := r.destForm.GetFocusedItemIndex()
	r.buildDestForm()
	if idx >= 0 && idx < r.destForm.GetFormItemCount() {
		r.destForm.SetFocus(idx)
	}
	// The item that had the keyboard is gone with the old items: give it to
	// the new one.
	if r.step == 3 && !r.a.modal {
		r.a.app.SetFocus(r.destForm)
	}
}

// later runs fn on the screen's loop once the current key is handled: a form
// is not rebuilt from inside one of its own items' handlers.
func (r *restoreView) later(fn func()) {
	go r.a.app.QueueUpdateDraw(fn)
}

func (r *restoreView) check(label string, on, disabled bool, set func(bool)) *tview.Checkbox {
	cb := tview.NewCheckbox().SetLabel(label).SetChecked(on)
	cb.SetChangedFunc(set)
	cb.SetDisabled(disabled)
	return cb
}

// buildDestForm fills the destination step: where the files go, what
// happens to files already there, and which recorded details come back. An
// option that does not apply here is greyed, with the reason in the hint.
func (r *restoreView) buildDestForm() {
	o := &r.opt
	f := r.destForm
	f.Clear(true)
	inPlace := o.where == whereInPlace
	windows := runtime.GOOS == "windows"
	canOwners := pbscommon.CanSetOwners()

	where := tview.NewDropDown().SetLabel("Put the files ").SetOptions(restoreWhereChoices, nil).SetCurrentOption(o.where)
	where.SetSelectedFunc(func(_ string, i int) {
		if i != o.where {
			o.where = i
			r.later(r.rebuildDest)
		}
	})
	f.AddFormItem(where)
	r.dest.SetDisabled(inPlace)
	f.AddFormItem(r.dest)
	f.AddFormItem(r.check("Allow another computer's backup ", o.cross && inPlace, !inPlace, func(v bool) { o.cross = v }))

	exists := tview.NewDropDown().SetLabel("If a file already exists ").
		SetOptions([]string{"Keep it (the restored copy is left out)", "Replace it with the copy from the backup"}, nil)
	if o.replace || inPlace {
		exists.SetCurrentOption(1)
	} else {
		exists.SetCurrentOption(0)
	}
	exists.SetSelectedFunc(func(_ string, i int) {
		if (i == 1) != o.replace {
			o.replace = i == 1
			r.later(r.rebuildDest)
		}
	})
	exists.SetDisabled(inPlace)
	f.AddFormItem(exists)
	f.AddFormItem(r.check("More overwrite options ", o.more, false, func(v bool) {
		o.more = v
		r.later(r.rebuildDest)
	}))
	if o.more {
		kindsOff := !o.replace || inPlace
		f.AddFormItem(r.check("  Replace a file ", o.kinds.Files || inPlace, kindsOff, func(v bool) { o.kinds.Files = v }))
		f.AddFormItem(r.check("  Replace a symbolic link ", o.kinds.Symlinks || inPlace, kindsOff, func(v bool) { o.kinds.Symlinks = v }))
		f.AddFormItem(r.check("  Replace a hard link ", o.kinds.Hardlinks || inPlace, kindsOff, func(v bool) { o.kinds.Hardlinks = v }))
	}

	f.AddFormItem(r.check("Restore modification times ", o.times, false, func(v bool) { o.times = v }))
	f.AddFormItem(r.check("Restore ACLs ", o.acls, false, func(v bool) { o.acls = v }))
	xattrs, perms := "Restore extended attributes ", "Restore permissions "
	if windows {
		xattrs, perms = "Restore streams and extended attributes ", "Restore file attributes "
	}
	f.AddFormItem(r.check(xattrs, o.xattrs, false, func(v bool) { o.xattrs = v }))
	f.AddFormItem(r.check(perms, o.perms, false, func(v bool) { o.perms = v }))
	f.AddFormItem(r.check("Restore owners ", o.owners && canOwners, !canOwners, func(v bool) { o.owners = v }))
	f.AddFormItem(r.check("Verify after restore ", o.verify, false, func(v bool) { o.verify = v }))

	var hint []string
	if r.snapIsImage() {
		hint = append(hint, "Files from a disk image go into a folder, never back over the disk.")
	}
	if inPlace {
		hint = append(hint, "In place replaces what is there; the folder each backed-up folder came from is in the backup.")
	} else if o.more && !o.replace {
		hint = append(hint, "The kinds to replace apply once \"Replace it\" is chosen.")
	}
	switch {
	case windows:
		hint = append(hint, "Owners: on Windows the owner comes back with the ACLs.")
	case !canOwners:
		hint = append(hint, "Owners: only put back when the window runs as root.")
	}
	if len(hint) > 0 {
		addHint(f, tag(colDim)+strings.Join(hint, " "), 2)
	}
	if restoreOwnerOpen != nil { // root on Unix only, ui_restore_owner.go
		f.AddButton("Owners", restoreOwnerOpen)
	}
	f.AddButton("Restore", r.start).AddButton("Back", func() { r.show(2) })
}

// restoreSummary is the text shown when a restore has finished.
func restoreSummary(res RestoreResult, job RestoreJob) string {
	var b strings.Builder
	fmt.Fprintf(&b, " %sRestore finished.[-]\n\n %d file(s) restored, %d folder(s), into\n", tag(colOK), res.Files, res.Folders)
	for i, t := range res.Targets {
		if i >= 4 {
			fmt.Fprintf(&b, " ...\n")
			break
		}
		fmt.Fprintf(&b, " %s\n", tview.Escape(t))
	}
	if res.Kept > 0 {
		fmt.Fprintf(&b, "\n %s%d already there and kept[-] (choose \"Replace it\" to replace them)\n", tag(colWarn), res.Kept)
	}
	if job.Verify {
		fmt.Fprintf(&b, "\n %sAll %d restored files match the backup.[-]\n", tag(colOK), res.Verified)
	}
	if res.Note != "" {
		fmt.Fprintf(&b, "\n %sNot put back:[-] %s\n", tag(colWarn), tview.Escape(res.Note))
	}
	fmt.Fprintf(&b, "\n %sEsc[-] for a new restore", tag(colKey))
	return b.String()
}

// eachItem hands every item of a snapshot's file list (folder to what is
// directly in it; catalog paths, the archive's name first) to add, each folder
// followed by what is in it (pbscommon.SelectInArchives). A list of them all
// for the selection took gigabytes more (issue #180).
func eachItem(children map[string][]CatalogItem, add func(path string, isDir bool)) {
	var walk func(dir string)
	walk = func(dir string) {
		items := children[dir]
		for i := range items {
			add(items[i].Path, items[i].Dir)
			if items[i].Dir {
				walk(items[i].Path)
			}
		}
	}
	walk("")
}

// tickByPatterns replaces the ticks with what the patterns match, each
// backed-up folder (archive) matched from its own root. It returns how many
// items were ticked.
func (r *restoreView) tickByPatterns(patterns []string) int {
	r.mu.Lock()
	paths := pbscommon.SelectInArchives(func(add func(string, bool)) { eachItem(r.children, add) }, patterns)
	r.selected = map[string]bool{}
	for _, p := range paths {
		r.selected[p] = true
	}
	r.mu.Unlock()
	r.refreshLabels()
	r.refreshInfo()
	return len(paths)
}

// askPatterns asks for restore patterns and ticks what they match.
func (r *restoreView) askPatterns() {
	a := r.a
	field := tview.NewInputField().SetLabel("Patterns ").SetFieldWidth(50)
	form := styleForm(tview.NewForm()).AddFormItem(field)
	addHint(form, tag(colDim)+"Separate patterns with a comma. As the command line's restore -pattern: *.conf anywhere; "+
		"etc/hosts from the folder's top; var/log/** everything below; cache/ folders only; !*.tmp leaves out again. "+
		"The last pattern that matches decides. The ticks you have are replaced.", 5)
	form.SetTitle(" Tick by pattern ")
	closeAsk := func() {
		a.pages.RemovePage("patterns")
		a.modal = false
		a.app.SetFocus(r.tree)
	}
	apply := func() {
		var pats []string
		for _, p := range strings.Split(field.GetText(), ",") {
			if p = strings.TrimSpace(p); p != "" {
				pats = append(pats, p)
			}
		}
		closeAsk()
		if len(pats) == 0 {
			return
		}
		if n := r.tickByPatterns(pats); n == 0 {
			a.setFlash("nothing matches " + strings.Join(pats, ", "))
		} else {
			a.setFlash(fmt.Sprintf("ticked by pattern: %d", n))
		}
	}
	form.AddButton("Tick", apply)
	form.AddButton("Cancel", closeAsk)
	field.SetDoneFunc(func(k tcell.Key) {
		if k == tcell.KeyEnter {
			// After the form has handled Enter itself (it moves its
			// focus), so the focus goes back to the tree for good.
			r.later(apply)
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
		AddItem(tview.NewFlex().SetDirection(tview.FlexRow).AddItem(nil, 0, 1, false).AddItem(form, 13, 0, true).AddItem(nil, 0, 1, false), 76, 0, true).
		AddItem(nil, 0, 1, false)
	a.modal = true
	a.pages.AddPage("patterns", box, true, true)
	a.app.SetFocus(form)
}

// tickedPaths lists the ticked items, sorted.
func (r *restoreView) tickedPaths() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for p, on := range r.selected {
		if on {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}
