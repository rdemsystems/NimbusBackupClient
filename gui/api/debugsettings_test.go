package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseDebugFor(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"": DefaultDebugFor, "1d": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30D": 30 * 24 * time.Hour,
		"forever": 0, "0": 0, "90m": 90 * time.Minute, "2h": 2 * time.Hour,
	} {
		got, err := ParseDebugFor(in)
		if err != nil || got != want {
			t.Errorf("ParseDebugFor(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"0d", "x", "10s", "-1h", "5000d"} {
		if _, err := ParseDebugFor(bad); err == nil {
			t.Errorf("ParseDebugFor(%q) took it", bad)
		}
	}
}

func TestDebugSettingsActive(t *testing.T) {
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	week := NewDebugSettings(true, 7*24*time.Hour, now)
	if !week.ActiveAt(now) || !week.ActiveAt(now.Add(6*24*time.Hour)) || week.ActiveAt(now.Add(7*24*time.Hour)) {
		t.Errorf("seven days: %+v", week)
	}
	ever := NewDebugSettings(true, 0, now)
	if ever.Until != "" || !ever.ActiveAt(now.AddDate(5, 0, 0)) {
		t.Errorf("until turned off: %+v", ever)
	}
	if off := NewDebugSettings(false, time.Hour, now); off.On || off.ActiveAt(now) {
		t.Errorf("off: %+v", off)
	}
	// A time that cannot be read counts as passed.
	if (DebugSettings{On: true, Until: "next week"}).ActiveAt(now) {
		t.Error("an unreadable time kept it on")
	}
	for _, v := range []string{"1", "true", "ON", " yes "} {
		if !DebugFromEnv(v) {
			t.Errorf("DebugFromEnv(%q) false", v)
		}
	}
	for _, v := range []string{"", "0", "false", "off", "2"} {
		if DebugFromEnv(v) {
			t.Errorf("DebugFromEnv(%q) true", v)
		}
	}
}

// The file is changed with every other setting kept; off takes the key away.
func TestEditDebugSettingsFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte("\xef\xbb\xbf{\"theme\": null, \"pbs_servers\": {\"a\": {\"secret\": \"keep-me\"}}, \"usevss\": true}"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	d, err := EditDebugSettingsFile(path, func(d *DebugSettings) { *d = NewDebugSettings(true, time.Hour, now) })
	if err != nil || !d.On {
		t.Fatalf("on: %+v %v", d, err)
	}
	got, err := ReadDebugSettingsFile(path)
	if err != nil || !got.ActiveAt(now) || got.ActiveAt(now.Add(2*time.Hour)) {
		t.Fatalf("read back: %+v %v", got, err)
	}
	var doc map[string]interface{}
	data, _ := os.ReadFile(path)
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["usevss"] != true || doc["pbs_servers"].(map[string]interface{})["a"].(map[string]interface{})["secret"] != "keep-me" {
		t.Errorf("other settings lost: %s", data)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("mode %v", fi.Mode())
	}
	if _, err := EditDebugSettingsFile(path, func(d *DebugSettings) { *d = DebugSettings{} }); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	doc = nil
	_ = json.Unmarshal(data, &doc)
	if _, ok := doc["debug"]; ok || doc["usevss"] != true {
		t.Errorf("off: %s", data)
	}
	// No file yet: made, in a folder that is there; no folder: an error.
	if _, err := EditDebugSettingsFile(filepath.Join(dir, "new.json"), func(d *DebugSettings) { d.On = true }); err != nil {
		t.Errorf("new file: %v", err)
	}
	if _, err := EditDebugSettingsFile(filepath.Join(dir, "nope", "config.json"), func(d *DebugSettings) { d.On = true }); err == nil {
		t.Error("no folder: no error")
	}
}
