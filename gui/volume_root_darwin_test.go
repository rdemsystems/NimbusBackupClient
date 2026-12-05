//go:build darwin

package main

import (
	"os"
	"testing"
)

// On the Mac itself: a folder outside the home folders keeps its roll back
// safety copies on the data volume, which can be written, not on "/", the
// read-only system volume; a folder in /Users keeps them in that home.
func TestRollbackSafetyRootOnMac(t *testing.T) {
	dir := t.TempDir() // /var/folders/..., on the data volume
	root := rollbackVolumeRoot(dir)
	if root == "/" {
		t.Fatalf("rollbackVolumeRoot(%s) = /, the read-only system volume", dir)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("rollbackVolumeRoot(%s) = %s: %v", dir, root, err)
	}
	if home, err := os.UserHomeDir(); err == nil && homesDirectory == "/Users" {
		if h, ok := userHomeOf(home + "/Documents"); ok && h != home {
			t.Errorf("userHomeOf(%s/Documents) = %s, want %s", home, h, home)
		}
	}
}
