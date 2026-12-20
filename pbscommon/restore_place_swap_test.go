package pbscommon

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// A place guard as the web page's restores have one (gui
// newServiceFolderGuard), for these tests: nothing in svc, the path followed
// through its links as far as it is there.
func swapTestGuard(t *testing.T, svc string) func(string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(svc)
	if err != nil {
		t.Fatal(err)
	}
	in := func(p, root string) bool {
		p, root = filepath.Clean(p), filepath.Clean(root)
		if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
			p, root = strings.ToLower(p), strings.ToLower(root)
		}
		return p == root || strings.HasPrefix(p, root+string(filepath.Separator))
	}
	return func(p string) string {
		rest := ""
		for cur := filepath.Clean(p); ; {
			if r, err := filepath.EvalSymlinks(cur); err == nil {
				if rest != "" {
					r = filepath.Join(r, rest)
				}
				if in(r, real) || in(p, svc) {
					return "in the service folder"
				}
				return ""
			}
			parent := filepath.Dir(cur)
			if parent == cur {
				return ""
			}
			rest = filepath.Join(filepath.Base(cur), rest)
			cur = parent
		}
	}
}

// swapForLink puts a link to target in the place of the folder dir, as a
// local user could while a restore runs. false: links cannot be made here.
func swapForLink(t *testing.T, dir, target string) bool {
	t.Helper()
	if err := os.Rename(dir, dir+".moved"); err != nil {
		t.Logf("folder not moved away: %v", err)
		return false
	}
	if err := os.Symlink(target, dir); err != nil {
		t.Logf("no symbolic link made: %v", err)
		_ = os.Rename(dir+".moved", dir)
		return false
	}
	return true
}

// The folder a file goes into is swapped for a link to the service's folder
// between the first check of the file and its write: the write is refused
// and nothing is written there.
func TestPlaceGuardSwapBetweenCheckAndWrite(t *testing.T) {
	archive := caseArchive(t, []caseEntry{{name: "folder/first"}, {name: "folder/second"}})
	for _, parallel := range []bool{false, true} {
		root := t.TempDir()
		svc := filepath.Join(root, "svc")
		dest := filepath.Join(root, "dest")
		for _, d := range []string{svc, dest} {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		guard := swapTestGuard(t, svc)
		var mu sync.Mutex
		swapped, linksMade := false, true
		pr := NewPXARReader(archive)
		pr.SetPlaceGuard(func(fullPath string) string {
			mu.Lock()
			defer mu.Unlock()
			why := guard(fullPath)
			if filepath.Base(fullPath) == "second" && !swapped {
				// The first ask is answered as things were; the folder is
				// swapped right after it.
				swapped = true
				linksMade = swapForLink(t, filepath.Dir(fullPath), svc)
			}
			return why
		})
		files, err := extractSome(t, pr, nil, dest, parallel, OverwriteAll())
		if err != nil {
			t.Fatal(err)
		}
		if !linksMade {
			t.Skip("symbolic links cannot be made here")
		}
		if _, err := os.Lstat(filepath.Join(svc, "second")); err == nil {
			t.Errorf("parallel %v: the file was written through the swapped folder", parallel)
		}
		entries, _ := os.ReadDir(svc)
		for _, e := range entries {
			if e.Name() != "first" { // a worker may have been past its last ask
				t.Errorf("parallel %v: %s left in the service folder", parallel, e.Name())
			}
		}
		refused := false
		for _, f := range files {
			if f.Skipped && filepath.Base(f.Path) == "second" && f.Ext != nil && strings.Contains(f.Ext.SkipReason, "service folder") {
				refused = true
			}
		}
		if !refused {
			t.Errorf("parallel %v: the file is not reported refused", parallel)
		}
	}
}

// The passes after the extraction (folder times and modes, the recorded
// details, file attributes, folders opened to write into) ask the restore's
// place guard right before they change a folder: one swapped for a link to
// the service's folder after it was written is not changed through it.
func TestFinishPassesAskThePlaceGuard(t *testing.T) {
	root := t.TempDir()
	svc := filepath.Join(root, "svc")
	sub := filepath.Join(root, "dest", "sub")
	for _, d := range []string{svc, sub} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Unix(1_000_000_000, 0)
	// An attribute this system can set, so the attributes pass has one to set.
	flag := uint64(1)
	if applyFlagsOS != nil && applyFlagsSupported != 0 {
		flag = applyFlagsSupported & -applyFlagsSupported
	}
	files := FileSlice{
		{Path: sub, ArchivePath: "sub", IsDir: true, RawMode: 0o40700, Mode: os.ModeDir | 0o700,
			ModTime: old.Unix(), ModTimeSet: true, Unlocked: true, PrevMode: 0o500,
			Meta: &EntryMeta{Flags: flag}, MetaOpts: EntryMetaOptions{Attributes: true}},
	}
	asked := map[string]int{}
	guard := swapTestGuard(t, svc)
	list := WithPlaceGuard(files, func(p string) string {
		asked[p]++
		return guard(p)
	})
	if !swapForLink(t, sub, svc) {
		t.Skip("symbolic links cannot be made here")
	}
	before, err := os.Stat(svc)
	if err != nil {
		t.Fatal(err)
	}

	if a, f, err := ApplyDirTimesOf(list); err != nil || a != 0 || f != 1 {
		t.Errorf("folder times: applied %d, failed %d, %v", a, f, err)
	}
	notes, err := FinishDirsOf(list, false)
	if err != nil || len(notes) != 1 || !strings.Contains(notes[0], "service folder") {
		t.Errorf("folder details: %q, %v", notes, err)
	}
	if notes, _ := ApplyEntryFlagsOf(list); applyFlagsOS != nil && flag&applyFlagsSupported != 0 && !strings.Contains(strings.Join(notes, "\n"), "service folder") {
		t.Errorf("attributes: %q", notes)
	}
	if err := RelockDirsOf(list); err != nil {
		t.Error(err)
	}
	if _, _, err := ApplyFolderTimesLastOf(list, nil, FileMetaApplyOptions{}); err != nil {
		t.Error(err)
	}
	meta := &BackupFileMeta{Entries: []FileMetaEntry{{Path: "sub", IsDir: true, Created: 132000000000000000, Attrs: 0x1}}}
	var log []string
	res, err := ApplyFileMetaOf(meta, list, FileMetaApplyOptions{ACLs: true, Attrs: true, Created: true, Log: func(s string) { log = append(log, s) }})
	if err != nil || res.Refused != 2 {
		t.Errorf("recorded details: refused %d (want once in each pass), %v", res.Refused, err)
	}
	if !strings.Contains(strings.Join(log, "\n"), "Details not put back on "+sub) {
		t.Errorf("recorded details log: %q", log)
	}

	after, err := os.Stat(svc)
	if err != nil {
		t.Fatal(err)
	}
	if after.Mode() != before.Mode() || !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("the service folder was changed: mode %v to %v, time %v to %v", before.Mode(), after.Mode(), before.ModTime(), after.ModTime())
	}
	if asked[sub] < 6 {
		t.Errorf("the guard was asked %d times about the folder", asked[sub])
	}
}

// A link the restore would make that leads into the service's folder is not
// made, as a file there would not be: a later write, or a pass of this
// restore, could otherwise reach that folder through it.
func TestLinkTargetRefused(t *testing.T) {
	root := t.TempDir()
	svc := filepath.Join(root, "svc")
	if err := os.MkdirAll(filepath.Join(svc, "keys"), 0o755); err != nil {
		t.Fatal(err)
	}
	guard := swapTestGuard(t, svc)
	link := filepath.Join(root, "dest", "evil")
	for target, refused := range map[string]bool{
		svc:                               true,
		filepath.Join(svc, "keys"):        true,
		filepath.Join("..", "svc"):        true,
		filepath.Join("..", "svc", "x"):   true,
		filepath.Join("..", "elsewhere"):  false,
		root:                              false,
		filepath.Join(root, "dest", "ok"): false,
	} {
		why := LinkTargetRefused(guard, link, target)
		if (why != "") != refused {
			t.Errorf("link to %s: %q, refused want %v", target, why, refused)
		}
	}
	if LinkTargetRefused(nil, link, svc) != "" {
		t.Error("refused without a guard")
	}
}
