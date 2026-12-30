package tui

import (
	"reflect"
	"testing"
)

// The folder choice goes to the service program as -folder and
// -confirm-folder, and only when Only these folders is chosen.
func TestRunFolderChoiceArgs(t *testing.T) {
	if got := (runFolderChoice{folders: []string{"/data"}}).args(); got != nil {
		t.Errorf("the set's folders: %q", got)
	}
	c := runFolderChoice{only: true, folders: folderLines(" /data/a\r\n\n  \n\t/my data \n"), confirm: folderLines("/my data \n")}
	// A space at the end is part of the name; the line's end and the spaces
	// before the path are not.
	want := []string{"-folder", "/data/a", "-folder", "/my data ", "-confirm-folder", "/my data "}
	if got := c.args(); !reflect.DeepEqual(got, want) {
		t.Errorf("args %q, want %q", got, want)
	}
	if c.label() != "Folders: only 2" || (runFolderChoice{}).label() != "Folders: the set's" {
		t.Errorf("labels %q %q", c.label(), (runFolderChoice{}).label())
	}
}
