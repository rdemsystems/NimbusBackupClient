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
	c := runFolderChoice{only: true, folders: folderLines(" /data/a \r\n\n/etc\n"), confirm: folderLines("/etc\n")}
	want := []string{"-folder", "/data/a", "-folder", "/etc", "-confirm-folder", "/etc"}
	if got := c.args(); !reflect.DeepEqual(got, want) {
		t.Errorf("args %q, want %q", got, want)
	}
	if c.label() != "Folders: only 2" || (runFolderChoice{}).label() != "Folders: the set's" {
		t.Errorf("labels %q %q", c.label(), (runFolderChoice{}).label())
	}
}
