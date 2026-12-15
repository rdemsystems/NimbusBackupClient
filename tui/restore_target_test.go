package tui

import (
	"path/filepath"
	"testing"
)

// Which folder one archive's files go to: equal names out of two archives never
// meet.
func TestArchiveTarget(t *testing.T) {
	for _, c := range []struct {
		flat             bool
		archives, ticked int
		own              bool
	}{
		{false, 1, 1, false},
		{false, 2, 1, true},
		{false, 2, 2, true},
		{true, 1, 1, false},
		{true, 2, 1, false},
		{true, 2, 2, true},
	} {
		want := "dest"
		if c.own {
			want = filepath.Join("dest", "docs")
		}
		if got := archiveTarget("dest", "docs.pxar.didx", c.flat, c.archives, c.ticked); got != want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}
