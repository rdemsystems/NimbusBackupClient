package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// missingParents lists the folders a roll back's restore will make, deepest
// first, looking from the top down: for the web page never below a link, for
// the app through it as the restore goes.
func TestMissingParents(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "there"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, through := range []bool{false, true} {
		if got := missingParents(dir, "there/f.txt", through); got != nil {
			t.Errorf("folder there (%v): %q", through, got)
		}
		if got := missingParents(dir, "f.txt", through); got != nil {
			t.Errorf("file at the top (%v): %q", through, got)
		}
		want := []string{filepath.Join(dir, "there", "a", "b"), filepath.Join(dir, "there", "a")}
		if got := missingParents(dir, "there/a/b/f.txt", through); !reflect.DeepEqual(got, want) {
			t.Errorf("two missing (%v): %q, want %q", through, got, want)
		}
	}
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(outside, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	// The web page: nothing below a link is looked at or listed.
	if got := missingParents(dir, "link/x/y/f.txt", false); got != nil {
		t.Errorf("below a link, web: %q", got)
	}
	// The app: the link is followed; x is there, y is made.
	want := []string{filepath.Join(dir, "link", "x", "y")}
	if got := missingParents(dir, "link/x/y/f.txt", true); !reflect.DeepEqual(got, want) {
		t.Errorf("below a link, app: %q, want %q", got, want)
	}
}
