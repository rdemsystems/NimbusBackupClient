package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// missingParents lists the folders a roll back's restore will make, deepest
// first, looking from the top down and never below a link.
func TestMissingParents(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "there"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := missingParents(dir, "there/f.txt"); got != nil {
		t.Errorf("folder there: %q", got)
	}
	if got := missingParents(dir, "f.txt"); got != nil {
		t.Errorf("file at the top: %q", got)
	}
	want := []string{filepath.Join(dir, "there", "a", "b"), filepath.Join(dir, "there", "a")}
	if got := missingParents(dir, "there/a/b/f.txt"); !reflect.DeepEqual(got, want) {
		t.Errorf("two missing: %q, want %q", got, want)
	}
	// A link in the way: nothing below it is looked at or listed.
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	if got := missingParents(dir, "link/x/y/f.txt"); got != nil {
		t.Errorf("below a link: %q", got)
	}
}
