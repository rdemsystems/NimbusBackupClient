//go:build unix

package api

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// An edit keeps the settings file's mode and owner; a new file is 0600.
func TestEditDebugSettingsFileKeepsModeAndOwner(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfg, []byte(`{"x":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(cfg, 0o640); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EditDebugSettingsFile(cfg, func(s *DebugSettings) { s.On = true }); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if after.Mode().Perm() != 0o640 {
		t.Errorf("mode %v", after.Mode().Perm())
	}
	b, a := before.Sys().(*syscall.Stat_t), after.Sys().(*syscall.Stat_t)
	if b.Uid != a.Uid || b.Gid != a.Gid {
		t.Errorf("owner %d:%d, was %d:%d", a.Uid, a.Gid, b.Uid, b.Gid)
	}
	fresh := filepath.Join(dir, "new.json")
	if err := writeFileReplacing(fresh, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(fresh); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("a new file: %v %v", info.Mode().Perm(), err)
	}
}
