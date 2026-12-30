//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// The system's folders are asked of Windows: the Windows folder is there
// even with the environment's names for it pointing elsewhere.
func TestSystemFoldersFromWindows(t *testing.T) {
	fake := t.TempDir()
	for _, k := range []string{"SystemRoot", "windir", "ProgramFiles", "ProgramW6432"} {
		t.Setenv(k, fake)
	}
	win, err := windows.GetWindowsDirectory()
	if err != nil {
		t.Fatal(err)
	}
	sys := systemFolders()
	if len(sys) == 0 || !strings.EqualFold(sys[0], win) {
		t.Fatalf("system folders %q, want the Windows folder %s first", sys, win)
	}
	if strings.EqualFold(win, fake) {
		t.Fatalf("the Windows folder was taken from the environment")
	}
	for _, d := range []string{filepath.Join(win, "System32"), filepath.Join(filepath.VolumeName(win)+`\`, "Program Files", "x")} {
		if classifyFolder(d, systemPlaces{system: sys}) != folderSystem {
			t.Errorf("%s is not a system folder", d)
		}
	}
}

// A folder typed in another form than its own (a short 8.3 name, a stream
// of it) is refused, so it is never classed by a name it does not have.
func TestCheckRunFolderWindowsForms(t *testing.T) {
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	job := ScheduledJob{ID: "m", Name: "PC", BackupType: "machine"}
	long := filepath.Join(base, "A Long Folder Name")
	if err := os.Mkdir(long, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{long + `::$INDEX_ALLOCATION`, long + `:x`, `C:\Windows::$INDEX_ALLOCATION`} {
		if _, err := checkRunFolder(job, p); err == nil || !strings.Contains(err.Error(), "colon after the drive letter") {
			t.Errorf("%s: %v", p, err)
		}
	}
	if _, err := checkRunFolder(job, long+"."); err == nil {
		// filepath.Clean keeps the dot: Windows would open the folder.
		t.Errorf("%s.: accepted", long)
	}
	// Long, and a part that is not there yet (deleted altogether): as given.
	got, err := checkRunFolder(job, filepath.Join(long, "Gone", "Too"))
	if err != nil || got != filepath.Join(long, "Gone", "Too") {
		t.Errorf("long path with a missing part: %q %v", got, err)
	}

	p16, err := windows.UTF16PtrFromString(long)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, windows.MAX_PATH+1)
	n, err := windows.GetShortPathName(p16, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 {
		t.Skipf("no short name here (%v)", err)
	}
	short := windows.UTF16ToString(buf[:n])
	if strings.EqualFold(short, long) {
		t.Skip("short names are off on this volume")
	}
	for _, p := range []string{short, filepath.Join(short, "Sub")} {
		_, err := checkRunFolder(job, p)
		if err == nil || !strings.Contains(err.Error(), "give its full long path") || !strings.Contains(err.Error(), long) {
			t.Errorf("%s: %v", p, err)
		}
	}
}

// The profile of the web page's account is found by its SID only: by a
// name alone it is not known, so every profile counts as someone else's.
func TestAccountHomeNeedsSID(t *testing.T) {
	if h := accountHome(`OFFICE\mick`, ""); h != "" {
		t.Errorf("profile by name: %q", h)
	}
	if h := accountHome("mick", "S-1-5-21-1-2-3-999999"); h != "" {
		t.Errorf("profile of an unknown SID: %q", h)
	}
	if own := ownAccountHome(); own != "" && !filepath.IsAbs(own) {
		t.Errorf("own profile %q", own)
	}
}
