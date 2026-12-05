package tui

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/rivo/tview"
)

// What a folder set walks, on the Options page, as on the app's Exclusions
// tab (gui/walk_job.go, pbscommon/pxar_walk.go): the official client's
// pattern rules and lost+found everywhere; on Linux one file system (with
// the paths whose file systems are backed up all the same) and chattr +d. A
// Linux set saved before 2.1 (no walkChosen) backs up every file system, as
// it did then; the service writes that into the set when it starts.

// setWalkKeptAll reports whether a set's document is a Linux folder set that
// keeps every file system because it was saved before 2.1.
func setWalkKeptAll(doc map[string]interface{}) bool {
	return !boolean(doc, "walkChosen") || (boolean(doc, "walkKeptAll") && boolean(doc, "allFileSystems"))
}

func (e *editor) buildWalk(f *tview.Form) {
	e.officialPat = tview.NewCheckbox().SetLabel("Read the patterns as the official client does (case sensitive) ").
		SetChecked(boolean(e.orig, "officialPatterns"))
	e.skipLost = tview.NewCheckbox().SetLabel("Leave out lost+found folders ").SetChecked(boolean(e.orig, "skipLostAndFound"))
	f.AddFormItem(e.officialPat).AddFormItem(e.skipLost)
	if runtime.GOOS == "linux" {
		all := boolean(e.orig, "allFileSystems") || !boolean(e.orig, "walkChosen")
		e.oneFS = tview.NewCheckbox().SetLabel("Stay on the file system of each folder ").SetChecked(!all)
		e.includeDev = tview.NewTextArea().SetLabel("  Also the file systems of ").
			SetText(strings.Join(strList(e.orig, "includeDev"), "\n"), false).SetSize(2, 40)
		e.includeDev.SetBorder(false)
		e.skipNoDump = tview.NewCheckbox().SetLabel("Leave out files marked no dump (chattr +d) ").SetChecked(boolean(e.orig, "skipNoDump"))
		f.AddFormItem(e.oneFS).AddFormItem(e.includeDev).AddFormItem(e.skipNoDump)
		hint := "Another file system mounted inside a folder is kept empty unless it is included;\n" +
			"/proc, /sys and other virtual file systems never are. .pxarexclude files are followed."
		if all && setWalkKeptAll(e.orig) && !e.isNew {
			hint = "Saved before 2.1, when every file system was backed up: it still backs them all up.\n" + hint
		}
		addHint(f, tag(colDim)+hint, 3)
	}
	f.AddButton("Dry run", e.dryRun)
}

// applyWalk puts the form's walk settings in doc.
func (e *editor) applyWalk(doc map[string]interface{}) {
	doc["officialPatterns"] = e.officialPat.IsChecked()
	doc["skipLostAndFound"] = e.skipLost.IsChecked()
	doc["walkChosen"] = true
	if e.oneFS == nil {
		return
	}
	all := !e.oneFS.IsChecked()
	doc["allFileSystems"] = all
	doc["walkKeptAll"] = all && setWalkKeptAll(e.orig) && !e.isNew
	if all {
		doc["includeDev"] = []interface{}{}
	} else {
		doc["includeDev"] = splitLines(e.includeDev.GetText())
	}
	doc["skipNoDump"] = e.skipNoDump.IsChecked()
}

// dryRun has the service walk the folders as on screen and shows the result.
func (e *editor) dryRun() {
	doc, err := e.document()
	if err != nil {
		e.a.errorBox(err.Error())
		return
	}
	e.a.setFlash("walking the folders (dry run)...")
	go func() {
		res, err := e.a.be.DryRunSet(doc)
		e.a.app.QueueUpdateDraw(func() {
			if err != nil {
				e.a.errorBox(fmt.Sprintf("The dry run did not work: %s", describeErr(err)))
				return
			}
			e.a.setFlash("dry run done")
			e.a.infoBox(dryRunText(res))
		})
	}()
}
