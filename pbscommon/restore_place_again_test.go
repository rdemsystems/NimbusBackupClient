package pbscommon

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// The place guard is asked about a file when the entry is first looked at,
// again right before the file is created and again before it is moved into
// place (placeAgain), in the walk and in the parallel workers. A guard that
// refuses on a later ask (a folder swapped for a link meanwhile) leaves the
// file out with its reason, and nothing of it, not even the part file, is
// left behind.
func TestPlaceGuardAskedAgainBeforeWrite(t *testing.T) {
	archive := caseArchive(t, []caseEntry{{name: "folder/first"}, {name: "folder/second"}})
	for _, parallel := range []bool{false, true} {
		for refuseAt := 0; refuseAt <= 3; refuseAt++ { // 0: never
			dest := t.TempDir()
			var mu sync.Mutex
			asks := map[string]int{}
			pr := NewPXARReader(archive)
			pr.SetPlaceGuard(func(fullPath string) string {
				mu.Lock()
				defer mu.Unlock()
				if filepath.Base(fullPath) != "second" {
					return ""
				}
				asks[fullPath]++
				if refuseAt != 0 && asks[fullPath] >= refuseAt {
					return "refused on ask " + string(rune('0'+asks[fullPath]))
				}
				return ""
			})
			files, err := extractSome(t, pr, nil, dest, parallel, OverwriteAll())
			if err != nil {
				t.Fatal(err)
			}
			second := filepath.Join(dest, "folder", "second")
			n := asks[second]
			if refuseAt == 0 && n != 3 {
				t.Errorf("parallel %v: asked %d times about a file written, want 3", parallel, n)
			}
			if refuseAt != 0 && n != refuseAt {
				t.Errorf("parallel %v refuse at %d: asked %d times", parallel, refuseAt, n)
			}
			_, statErr := os.Stat(second)
			if (refuseAt == 0) != (statErr == nil) {
				t.Errorf("parallel %v refuse at %d: written %v", parallel, refuseAt, statErr == nil)
			}
			if _, err := os.Stat(filepath.Join(dest, "folder", "first")); err != nil {
				t.Errorf("parallel %v refuse at %d: the other file: %v", parallel, refuseAt, err)
			}
			entries, _ := os.ReadDir(filepath.Join(dest, "folder"))
			for _, e := range entries {
				if e.Name() != "first" && e.Name() != "second" {
					t.Errorf("parallel %v refuse at %d: left behind %s", parallel, refuseAt, e.Name())
				}
			}
			if refuseAt != 0 {
				found := false
				for _, f := range files {
					if f.Skipped && f.Ext != nil && strings.HasPrefix(f.Ext.SkipReason, "refused on ask") {
						found = true
					}
				}
				if !found {
					t.Errorf("parallel %v refuse at %d: no entry left out with the reason", parallel, refuseAt)
				}
			}
		}
	}
}
