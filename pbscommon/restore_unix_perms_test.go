package pbscommon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteUnixPermsScript(t *testing.T) {
	dest := t.TempDir()
	files := []PXARExtractedFile{
		{Path: dest, ArchivePath: ArchiveTopPath, IsDir: true, RawMode: 0o40755, UID: 0, GID: 0},
		{Path: filepath.Join(dest, "home", ".ssh"), IsDir: true, RawMode: 0o40700, UID: 1000, GID: 1000},
		{Path: filepath.Join(dest, "home", ".ssh", "id_ed25519"), RawMode: 0o100600, UID: 1000, GID: 1000},
		{Path: filepath.Join(dest, "bin", "it's"), RawMode: 0o104755, UID: 0, GID: 0},
		{Path: filepath.Join(dest, "link"), Mode: os.ModeSymlink | 0o777, LinkTarget: "home", UID: 1000, GID: 1000},
		{Path: filepath.Join(dest, "skipped"), Skipped: true, RawMode: 0o100644, UID: 5},
		{Path: filepath.Join(t.TempDir(), "elsewhere"), RawMode: 0o100644, UID: 5},
	}
	p, err := WriteUnixPermsScript(dest, "host/web/2026-12-05T10:00:00Z", files)
	if err != nil {
		t.Fatal(err)
	}
	if p != filepath.Join(dest, UnixPermsScriptName) {
		t.Fatalf("script at %s", p)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{
		"#!/bin/sh\n",
		"chown -h 0:0 '.'\nchmod 0755 '.'\n",
		"chown -h 1000:1000 'home/.ssh'\nchmod 0700 'home/.ssh'\n",
		"chmod 0600 'home/.ssh/id_ed25519'\n",
		`chmod 4755 'bin/it'\''s'` + "\n",
		"chown -h 1000:1000 'link'\n",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("script lacks %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "chmod 0777 'link'") || strings.Contains(s, "skipped") || strings.Contains(s, "elsewhere") {
		t.Errorf("script lists what it should not:\n%s", s)
	}

	// An archive without real owners and modes (made on Windows): nothing.
	other := t.TempDir()
	if p, err := WriteUnixPermsScript(other, "", []PXARExtractedFile{{Path: filepath.Join(other, "f"), RawMode: 0o100777, UID: 1000, GID: 1000, FixedPerms: true}}); p != "" || err != nil {
		t.Errorf("Windows archive: %q %v", p, err)
	}
	// A restored file of the script's own name is not overwritten.
	if _, err := WriteUnixPermsScript(other, "", []PXARExtractedFile{{Path: filepath.Join(other, UnixPermsScriptName), RawMode: 0o100644}}); err == nil {
		t.Error("the script replaced a restored file of its name")
	}
}
