package pbscommon

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// countedItems counts how often the apply reads the list of items.
type countedItems struct {
	itemSlice
	reads int
}

func (c *countedItems) each(fn func(n int, it FileMetaItem) bool) error {
	c.reads++
	return c.itemSlice.each(fn)
}

// The apply reads every item's details at most twice (the first pass and the
// permissions), however many kinds of details it counts: what only macOS or
// another system puts back is counted in the first pass, as before, with the
// same lines (issue #180: each further pass was a lookup of every item).
func TestApplyFileMetaReadsItemsTwice(t *testing.T) {
	dir := t.TempDir()
	mac, sol := filepath.Join(dir, "mac.txt"), filepath.Join(dir, "sol.txt")
	for _, p := range []string{mac, sol} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	items := &countedItems{itemSlice: itemSlice{
		{Path: dir, Entry: FileMetaEntry{Path: "", IsDir: true, SDDLIdx: -1}},
		{Path: mac, Entry: FileMetaEntry{Path: "mac.txt", SDDLIdx: -1, MacXattrs: map[string][]byte{"com.apple.test": {1}}}},
		{Path: sol, Entry: FileMetaEntry{Path: "sol.txt", SDDLIdx: -1, FlagsOS: FlagsOSSolaris, SolAttrs: []string{"hidden"}}},
	}}
	var log []string
	opt := FileMetaApplyOptions{ACLs: true, Attrs: true, Log: func(s string) { log = append(log, s) }}
	res, err := applyFileMeta(items, opt)
	if err != nil {
		t.Fatal(err)
	}
	if items.reads > 2 {
		t.Fatalf("the items were read %d times", items.reads)
	}
	all := strings.Join(log, "\n")
	if runtime.GOOS != "darwin" && (res.MacOnly != 1 || !strings.Contains(all, "macOS only")) {
		t.Errorf("macOS only: %d, log:\n%s", res.MacOnly, all)
	}
	if runtime.GOOS != "solaris" && (res.OtherSystemOnly != 1 || !strings.Contains(all, "Solaris only")) {
		t.Errorf("other system only: %d, log:\n%s", res.OtherSystemOnly, all)
	}
}
