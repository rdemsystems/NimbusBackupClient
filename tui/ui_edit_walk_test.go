package tui

import (
	"runtime"
	"strings"
	"testing"
)

// folderEditor builds the set editor for the demo's first folder set, with
// doc's fields put over the set's own.
func folderEditor(t *testing.T, doc map[string]interface{}) *editor {
	t.Helper()
	be := newDemoBackend()
	a := NewApp(be, "test")
	sets, err := be.Sets()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sets {
		if s.Type == "machine" {
			continue
		}
		orig := copyMap(s.Raw)
		for k, v := range doc {
			orig[k] = v
		}
		s.Raw = orig
		e := &editor{a: a, set: s, orig: copyMap(orig)}
		e.build()
		return e
	}
	t.Fatal("the demo has no folder set")
	return nil
}

// The Options page carries every walk choice of the command line and saves
// them under the app's names; a set is marked as chosen once saved.
func TestEditorWalkChoices(t *testing.T) {
	e := folderEditor(t, map[string]interface{}{"walkChosen": true, "officialPatterns": true, "skipLostAndFound": true, "skipNoDump": true, "includeDev": []interface{}{"/home"}})
	if !e.officialPat.IsChecked() || !e.skipLost.IsChecked() {
		t.Fatalf("the form did not show the set's choices")
	}
	doc, err := e.document()
	if err != nil {
		t.Fatal(err)
	}
	if doc["officialPatterns"] != true || doc["skipLostAndFound"] != true || doc["walkChosen"] != true {
		t.Errorf("saved %v", doc)
	}
	if runtime.GOOS != "linux" {
		if e.oneFS != nil {
			t.Errorf("file system choices shown off Linux")
		}
		return
	}
	if !e.oneFS.IsChecked() || doc["allFileSystems"] != false || doc["skipNoDump"] != true {
		t.Errorf("Linux choices saved as %v", doc)
	}
	if inc, _ := doc["includeDev"].([]interface{}); len(inc) != 1 || inc[0] != "/home" {
		t.Errorf("includeDev saved as %v", doc["includeDev"])
	}
	e.oneFS.SetChecked(false)
	doc, _ = e.document()
	if doc["allFileSystems"] != true || len(doc["includeDev"].([]interface{})) != 0 {
		t.Errorf("all file systems saved as %v", doc)
	}
}

// A Linux set saved before 2.1 shows every file system, and keeps it when
// saved unchanged, marked as kept.
func TestEditorWalkOldSet(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("file system choices are Linux ones")
	}
	e := folderEditor(t, map[string]interface{}{"walkChosen": nil})
	delete(e.orig, "walkChosen")
	if e.oneFS.IsChecked() {
		t.Fatalf("an old set shows one file system")
	}
	doc, err := e.document()
	if err != nil {
		t.Fatal(err)
	}
	if doc["allFileSystems"] != true || doc["walkKeptAll"] != true || doc["walkChosen"] != true {
		t.Errorf("old set saved as %v", doc)
	}
}

func TestDryRunText(t *testing.T) {
	be := newDemoBackend()
	res, err := be.DryRunSet(map[string]interface{}{"backupDirs": []interface{}{"/srv"}})
	if err != nil {
		t.Fatal(err)
	}
	text := dryRunText(append(res, DryRunFolder{Folder: "/gone", Error: "no such folder"}))
	for _, want := range []string{"/srv: 12 files, 3 folders, 4.2 MB", "Not backed up: Mount point", "/gone: no such folder", "nothing was uploaded"} {
		if !strings.Contains(text, want) {
			t.Errorf("dry run text lacks %q:\n%s", want, text)
		}
	}
}
