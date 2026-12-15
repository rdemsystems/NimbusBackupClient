//go:build windows

package pbscommon

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// A rename onto a file that a share holds for a moment is tried again, there
// only: on a local disk the refusal comes back at once, and a refusal that
// lasts ends the tries.
func TestRenameWhileHeld(t *testing.T) {
	defer func(r func(string, string) error, s func(string) bool) { placeRename, placeOnAShare = r, s }(placeRename, placeOnAShare)
	for _, c := range []struct {
		name      string
		share     bool
		refusals  int // how often the rename is refused before it works
		wantErr   bool
		wantCalls int
	}{
		{"share, held a moment", true, 3, false, 4},
		{"share, held for good", true, 1000, true, 1 + 2*busyTries},
		{"local disk, held", false, 3, true, 1},
		{"share, nothing in the way", true, 0, false, 1},
	} {
		dir := t.TempDir()
		tmp, dst := filepath.Join(dir, "a.part"), filepath.Join(dir, "a.txt")
		for _, p := range []string{tmp, dst} {
			if err := os.WriteFile(p, []byte(p), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		calls := 0
		placeOnAShare = func(string) bool { return c.share }
		placeRename = func(a, b string) error {
			calls++
			if calls <= c.refusals {
				return &os.LinkError{Op: "rename", Old: a, New: b, Err: windows.ERROR_ACCESS_DENIED}
			}
			return os.Rename(a, b)
		}
		before := renameRetried.Load()
		err := renameWhileHeld(tmp, dst)
		if (err != nil) != c.wantErr || calls != c.wantCalls {
			t.Errorf("%s: err %v, %d tries, want error %v and %d tries", c.name, err, calls, c.wantErr, c.wantCalls)
		}
		want := int64(0)
		if !c.wantErr && c.refusals > 0 {
			want = 1
		}
		if retried := renameRetried.Load() - before; retried != want {
			t.Errorf("%s: counted %d retried renames, want %d", c.name, retried, want)
		}
		b, _ := os.ReadFile(dst)
		if placed := string(b) == tmp; placed == c.wantErr {
			t.Errorf("%s: placed %v, error %v", c.name, placed, err)
		}
	}
}
