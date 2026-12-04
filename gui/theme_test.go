package main

import (
	"path/filepath"
	"testing"
)

// Each user has their own theme; a user who has not chosen one gets the
// machine-wide theme earlier versions saved, and with none of either the
// frontend uses the brand's colours.
func TestThemeIsPerUser(t *testing.T) {
	dir := t.TempDir()
	user := "alice"
	old := themeFilePath
	themeFilePath = func() (string, error) { return filepath.Join(dir, user, "theme.json"), nil }
	t.Cleanup(func() { themeFilePath = old })

	a := &App{config: &Config{}}
	if got := a.GetTheme(); got.Preset != "" {
		t.Fatalf("nothing saved: preset %q, want none", got.Preset)
	}

	a.config.Theme = &ThemeSettings{Preset: "red"} // saved by an earlier version
	if got := a.GetTheme(); got.Preset != "red" {
		t.Errorf("before choosing: preset %q, want the earlier machine-wide red", got.Preset)
	}

	if err := a.SaveTheme(ThemeSettings{Preset: "blue"}); err != nil {
		t.Fatal(err)
	}
	if got := a.GetTheme(); got.Preset != "blue" {
		t.Errorf("alice: preset %q, want her blue", got.Preset)
	}
	if a.config.Theme.Preset != "red" {
		t.Errorf("saving changed the machine-wide theme to %q", a.config.Theme.Preset)
	}

	user = "bob"
	if got := a.GetTheme(); got.Preset != "red" {
		t.Errorf("bob: preset %q, want the machine-wide red, not alice's choice", got.Preset)
	}
}

// The size is Normal until a user chooses Compact, each user has their own,
// and a size the app does not know is refused, not saved.
func TestUISizeIsPerUserAndNormalByDefault(t *testing.T) {
	dir := t.TempDir()
	user := "alice"
	old := uiSizeFilePath
	uiSizeFilePath = func() (string, error) { return filepath.Join(dir, user, "ui-size.json"), nil }
	t.Cleanup(func() { uiSizeFilePath = old })

	a := &App{config: &Config{}}
	if got := a.GetUISize(); got != "normal" {
		t.Fatalf("nothing saved: size %q, want normal", got)
	}
	if err := a.SaveUISize("compact"); err != nil {
		t.Fatal(err)
	}
	if got := a.GetUISize(); got != "compact" {
		t.Errorf("alice: size %q, want compact", got)
	}
	if err := a.SaveUISize("huge"); err == nil {
		t.Error("an unknown size was accepted")
	}
	if got := a.GetUISize(); got != "compact" {
		t.Errorf("after a refused size: %q, want compact kept", got)
	}
	user = "bob"
	if got := a.GetUISize(); got != "normal" {
		t.Errorf("bob: size %q, want normal, not alice's choice", got)
	}
	user = "alice"
	if err := a.SaveUISize("normal"); err != nil {
		t.Fatal(err)
	}
	if got := a.GetUISize(); got != "normal" {
		t.Errorf("back to normal: %q", got)
	}
}
