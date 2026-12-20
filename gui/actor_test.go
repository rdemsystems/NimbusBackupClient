package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A path from the web page must be a plain full path: nothing relative (it
// would be taken from the service's own folder), no "..", no control
// character, and on Windows no device path or stream.
func TestActorWebPath(t *testing.T) {
	good := []string{"/srv/restore", "/srv/a b/c", "/"}
	bad := []string{"", "restore", "./restore", "/srv/../etc", "/srv/x/..", "/srv/a\x00b", "/srv/a\nb", "..", `/srv/a\..\b`}
	if runtime.GOOS == "windows" {
		good = []string{`D:\Restore`, `C:\`, `D:/Restore`}
		bad = append(bad, `D:Restore`, `\Restore`, `\\?\C:\x`, `\\.\PhysicalDrive0`, `/\?\C:\x`, `\/.\PhysicalDrive0`, `//?/C:/x`,
			`C:\x:stream`, `C:\a\..\Windows`, "/srv/restore",
			// Network shares with no saved login (webShareLogin nil): the
			// service would sign in to that server as the computer.
			`\\nas\share\Restore`, `\\nas\share`, `//nas/share/Restore`, `\/nas\share`, `\\192.168.0.5\c$`)
	}
	for _, p := range good {
		if err := checkWebPath(p); err != nil {
			t.Errorf("%q refused: %v", p, err)
		}
		if err := webActor("admin").mayWrite(p); err != nil {
			t.Errorf("%q: mayWrite %v", p, err)
		}
	}
	for _, p := range bad {
		if err := checkWebPath(p); err == nil {
			t.Errorf("%q accepted", p)
		}
		if err := webActor("admin").mayWrite(p); err == nil {
			t.Errorf("%q: mayWrite accepted", p)
		}
		if err := webActor("admin").mayRead(p); err == nil {
			t.Errorf("%q: mayRead accepted", p)
		}
	}
	// The app's own user: its own rights, nothing more checked here.
	if err := appActor.mayWrite("relative"); err != nil {
		t.Errorf("app: %v", err)
	}
	// An undelete to where the files were: the set's folders, from the
	// settings, not the page.
	if err := webActor("admin").mayWriteSet(ScheduledJob{BackupDirs: []string{"relative"}}, ""); err != nil {
		t.Errorf("set folders: %v", err)
	}
	if err := webActor("admin").mayWriteSet(ScheduledJob{}, "relative"); err == nil {
		t.Error("a relative destination accepted")
	}
}

// The folder browser's New folder: one name, made in an existing folder,
// never over one that exists; a web request's folder must be a full path.
func TestCreateFolder(t *testing.T) {
	a := &App{}
	dir := t.TempDir()
	e, err := a.createFolderFor(webActor("admin"), dir, "Restored files")
	if err != nil {
		t.Fatal(err)
	}
	if e.Path != filepath.Join(dir, "Restored files") || !e.IsDir || e.Name != "Restored files" {
		t.Errorf("entry %+v", e)
	}
	if fi, err := os.Stat(e.Path); err != nil || !fi.IsDir() {
		t.Fatalf("not made: %v", err)
	}
	if _, err := a.CreateFolder(dir, "Restored files"); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("made twice: %v", err)
	}
	for _, name := range []string{"", " ", ".", "..", "a/b", `a\b`, "../x", "x:y", "a*b", "trail.", "trail ", "CON", "nul.txt", "com1", "LPT9.log", "a\x01b", strings.Repeat("x", 256)} {
		if _, err := a.createFolderFor(webActor("admin"), dir, name); err == nil {
			t.Errorf("name %q accepted", name)
		}
	}
	for _, name := range []string{"COM10", "console", "a.b", "Ünïcode", "x y"} {
		if err := checkFolderName(name); err != nil {
			t.Errorf("name %q refused: %v", name, err)
		}
	}
	if _, err := a.createFolderFor(webActor("admin"), "relative", "x"); err == nil {
		t.Error("relative folder accepted")
	}
	if _, err := a.createFolderFor(webActor("admin"), filepath.Join(dir, "missing"), "x"); err == nil {
		t.Error("made in a folder that does not exist")
	}
	file := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.createFolderFor(webActor("admin"), file, "x"); err == nil {
		t.Error("made under a file")
	}
	sep := string(filepath.Separator)
	if _, err := a.createFolderFor(webActor("admin"), dir+sep+"Restored files"+sep+"..", "y"); err == nil {
		t.Error("a folder with .. accepted from the web")
	}
}

// The folder browser lists folders by full path from the web; the places
// start it.
func TestListFolderPlaces(t *testing.T) {
	a := &App{}
	places, err := a.ListFolderPlaces()
	if err != nil || len(places) == 0 {
		t.Fatalf("places %v %v", places, err)
	}
	seen := map[string]bool{}
	for _, p := range places {
		if !p.IsDir || p.Path == "" || seen[p.Path] {
			t.Errorf("place %+v", p)
		}
		seen[p.Path] = true
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	list, err := a.listDirectoryFor(webActor("admin"), dir)
	if err != nil || len(list) != 1 || list[0].Name != "sub" || !list[0].IsDir {
		t.Errorf("listing %v %v", list, err)
	}
	if _, err := a.listDirectoryFor(webActor("admin"), "sub"); err == nil {
		t.Error("relative listing from the web")
	}
	if _, err := a.listDirectoryFor(webActor("admin"), dir+string(filepath.Separator)+"sub"+string(filepath.Separator)+".."); err == nil {
		t.Error("listing with .. from the web")
	}
	if roots, err := a.listDirectoryFor(webActor("admin"), ""); err != nil || len(roots) == 0 {
		t.Errorf("roots %v %v", roots, err)
	}
}
