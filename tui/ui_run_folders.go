package tui

import (
	"fmt"
	"strings"

	"github.com/rivo/tview"
)

// The folders of one Undelete or Roll back run of a machine Backup Set
// (Folders, the last button of both forms): the set's own, or only the
// folders typed here, for this run only (the set is not changed). They go to
// the service program as -folder; a system folder or the root of a drive
// typed again goes as -confirm-folder, without which the run stops and says
// why (the look and the preview show the warnings first).

// runFolderChoice is the folder choice of one run.
type runFolderChoice struct {
	only    bool
	folders []string
	confirm []string
}

// runFolderOptions are the two choices, as the app's step 1 has them.
var runFolderOptions = []string{"Folders of the Backup Set", "Only these folders"}

// args are the service program's options for the choice.
func (c runFolderChoice) args() []string {
	if !c.only {
		return nil
	}
	var out []string
	for _, f := range c.folders {
		out = append(out, "-folder", f)
	}
	for _, f := range c.confirm {
		out = append(out, "-confirm-folder", f)
	}
	return out
}

// label is the Folders button's text for the choice.
func (c runFolderChoice) label() string {
	if !c.only {
		return "Folders: the set's"
	}
	if len(c.folders) == 1 {
		return "Folders: only 1"
	}
	return fmt.Sprintf("Folders: only %d", len(c.folders))
}

// folderLines are the folders of a text, one per line, blank lines left out:
// each without the line's end and the spaces or tabs before the path, but
// with any space at its end, which on Linux is part of a name (the service
// program refuses one on Windows).
func folderLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}
		out = append(out, strings.TrimLeft(strings.TrimRight(l, "\r"), " \t"))
	}
	return out
}

// addRunFolders adds the Folders button, last, to form of set s: it opens
// runFoldersForm. A folder set keeps its own folders: the button is there,
// disabled, and says why.
func (a *App) addRunFolders(form *tview.Form, s Set, kind string, c *runFolderChoice) {
	if s.Type != "machine" {
		form.AddButton("Folders: the set's (machine sets only)", nil)
		form.GetButton(form.GetButtonCount() - 1).SetDisabled(true)
		return
	}
	form.AddButton(c.label(), nil)
	btn := form.GetButton(form.GetButtonCount() - 1)
	btn.SetSelectedFunc(func() {
		a.runFoldersForm(s, kind, c, func() {
			btn.SetLabel(c.label())
			a.pages.SwitchToPage("recover")
			a.app.SetFocus(form)
		})
	})
}

// runFoldersForm is the folder choice of one run of s, over its form; done
// goes back to it.
func (a *App) runFoldersForm(s Set, kind string, c *runFolderChoice, done func()) {
	which := tview.NewDropDown().SetLabel("Undelete and Roll back in ").SetOptions(runFolderOptions, nil)
	if c.only {
		which.SetCurrentOption(1)
	} else {
		which.SetCurrentOption(0)
	}
	list := tview.NewTextArea().SetLabel("Only these folders, one per line ").SetText(strings.Join(c.folders, "\n"), false).SetSize(5, 56)
	again := tview.NewTextArea().SetLabel("System folders and drive roots typed again ").SetText(strings.Join(c.confirm, "\n"), false).SetSize(3, 56)
	form := styleForm(tview.NewForm()).AddFormItem(which).AddFormItem(list).AddFormItem(again)
	form.SetTitle(" Folders for this run: " + s.Name + " ")
	what, first := "Undelete puts back files in these folders and their subfolders only.", "Look"
	if kind == "rollback" {
		what, first = "Roll back replaces files in these folders and their subfolders only.", "Preview"
	}
	addHint(form, tag(colDim)+what+" For this run only: the set is not changed. Full paths, on a disk the set backs up. A system folder or the root of a drive needs the folder typed again below, exactly as it is; "+first+" shows what the run does there first.", 4)
	back := func() {
		a.pages.RemovePage("recover-folders")
		done()
	}
	form.AddButton("OK", func() {
		i, _ := which.GetCurrentOption()
		folders, confirm := folderLines(list.GetText()), folderLines(again.GetText())
		// Only these folders with none given is refused, never taken as the
		// set's own folders.
		if i == 1 && len(folders) == 0 {
			a.errorBox("Give at least one folder, one per line, or choose Folders of the Backup Set.")
			return
		}
		c.folders, c.confirm = folders, confirm
		c.only = i == 1
		back()
	})
	form.AddButton("Cancel", back)
	a.formModal("recover-folders", form, 110, back)
}
