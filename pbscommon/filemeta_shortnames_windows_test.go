//go:build windows

package pbscommon

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// shortNameDirs returns an empty source and destination folder, or skips the
// test where short names are off or this account may not set them.
func shortNameDirs(t *testing.T) (src, dst string) {
	t.Helper()
	root := t.TempDir()
	probe := filepath.Join(root, "a long name to try.txt")
	writeShortTest(t, probe)
	if err := newShortNames(nil, nil).volume(root); err != nil {
		t.Skip(err)
	}
	if shortNameOf(probe) == "" {
		t.Skip("no short names on this volume")
	}
	if err := applyShortName(probe, "TRY~7.TXT"); errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD) {
		t.Skip("this account does not hold the Restore privilege")
	} else if err != nil {
		t.Fatalf("a free short name on a new file: %v", err)
	}
	if got := shortNameOf(probe); got != "TRY~7.TXT" {
		t.Fatalf("short name %q after setting TRY~7.TXT", got)
	}
	src, dst = filepath.Join(root, "src"), filepath.Join(root, "dst")
	for _, d := range []string{src, dst} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return src, dst
}

func writeShortTest(t *testing.T, p string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(filepath.Base(p)), 0o644); err != nil {
		t.Fatal(err)
	}
}

// shortNamesUnder returns the short name of everything in root, by the path
// in it.
func shortNamesUnder(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, _ fs.DirEntry, err error) error {
		if err == nil && p != root {
			rel, _ := filepath.Rel(root, p)
			out[filepath.ToSlash(rel)] = shortNameOf(p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// shortNameItems are the restored files and folders names says, in the order
// of paths, each recorded with its short name.
func shortNameItems(dst string, paths []string, names map[string]string) []FileMetaItem {
	var items []FileMetaItem
	for _, p := range paths {
		full := filepath.Join(dst, filepath.FromSlash(p))
		items = append(items, FileMetaItem{Path: full,
			Entry: FileMetaEntry{Path: p, Attrs: 0x20, ShortName: names[p], SDDLIdx: -1},
			File:  PXARExtractedFile{Path: full, ArchivePath: p}})
	}
	return items
}

func applyShortNameItems(t *testing.T, items []FileMetaItem) FileMetaApplyResult {
	t.Helper()
	res, err := ApplyFileMetaItems(items, FileMetaApplyOptions{Attrs: true})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// A folder backed up and restored, its files made in another order than at
// the source, ends with the short names of the source: files that swapped
// names, a chain of them, read-only and closed ones, folders, and files in
// folders between them. The attributes end as recorded.
func TestShortNamesPutBackLikeTheSource(t *testing.T) {
	src, dst := shortNameDirs(t)
	var rels []string
	for _, d := range []string{"", "a folder with a long name", "a folder with another name", "a folder with another name/inside it a folder"} {
		for i := 1; i <= 9; i++ {
			rels = append(rels, filepath.Join(d, fmt.Sprintf("checklist number %d.txt", i)))
		}
		rels = append(rels, filepath.Join(d, "README.TXT"), filepath.Join(d, "café.txt"))
	}
	make1 := func(root string, rel string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		writeShortTest(t, p)
	}
	for i := len(rels) - 1; i >= 0; i-- { // the last first, so the names are the other way round
		make1(src, rels[i])
	}
	setAttrs := func(rel string, a uint32) {
		t.Helper()
		p, _ := windows.UTF16PtrFromString(filepath.Join(src, rel))
		if err := windows.SetFileAttributes(p, a); err != nil {
			t.Fatal(err)
		}
	}
	setAttrs("checklist number 2.txt", windows.FILE_ATTRIBUTE_READONLY)
	setAttrs("checklist number 3.txt", windows.FILE_ATTRIBUTE_READONLY|windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM)
	setAttrs("a folder with a long name", windows.FILE_ATTRIBUTE_READONLY|windows.FILE_ATTRIBUTE_DIRECTORY)
	closed, err := windows.SecurityDescriptorFromString("D:P")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := closed.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(filepath.Join(src, "checklist number 4.txt"), windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}

	// Not EnableBackupPrivilege: it stays on for the process, and the tests of
	// files that cannot be read come after this one.
	c := NewNTFSMetaCollector(src, "h")
	var files []PXARExtractedFile
	err = filepath.Walk(src, func(p string, fi os.FileInfo, err error) error {
		if err != nil || p == src {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		q := filepath.Join(dst, rel)
		if fi.IsDir() {
			err = os.Mkdir(q, 0o755)
		} else {
			err = os.WriteFile(q, []byte(fi.Name()), 0o644)
		}
		if err != nil {
			return err
		}
		files = append(files, PXARExtractedFile{Path: q, ArchivePath: filepath.ToSlash(rel), IsDir: fi.IsDir()})
		return c.Collect(p, fi, fi.IsDir())
	})
	if err != nil {
		t.Fatal(err)
	}
	meta, err := c.FinalizeRaw()
	if err != nil {
		t.Fatal(err)
	}
	want := shortNamesUnder(t, src)
	if want["café.txt"] == "" {
		t.Log("this Windows keeps letters outside ASCII in short names")
	}
	wrong := func() (n int) {
		for p, s := range shortNamesUnder(t, dst) {
			if want[p] != s {
				n++
			}
		}
		return n
	}
	before := wrong()
	if before < 20 {
		t.Fatalf("only %d short names differ before the apply: the test shows nothing", before)
	}
	res, err := ApplyFileMeta(meta, files, FileMetaApplyOptions{Attrs: true, ACLs: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d of %d short names wrong before, %d after; put back %d, not %d (%s)", before, len(want), wrong(), res.ShortNames, res.ShortNamesFailed, res.ShortNameErr)
	if res.ShortNamesFailed != 0 {
		t.Errorf("%d not put back: %s", res.ShortNamesFailed, res.ShortNameErr)
	}
	got := shortNamesUnder(t, dst)
	for p, s := range want {
		if got[p] != s {
			t.Errorf("%s: short name %q, want %q", p, got[p], s)
		}
		if a, b := attrsOf(t, filepath.Join(src, filepath.FromSlash(p))), attrsOf(t, filepath.Join(dst, filepath.FromSlash(p))); settableAttrs(a) != settableAttrs(b) {
			t.Errorf("%s: attributes %#x, want %#x", p, b, a)
		}
	}
}

// A file that was there and is not part of the restore keeps its short name,
// and the restored file that wanted it says so; a file of the restore whose
// short name the backup does not know gives its own up.
func TestShortNamesOfOtherFilesStay(t *testing.T) {
	_, dst := shortNameDirs(t)
	other := filepath.Join(dst, "checklist not of the restore.txt")
	writeShortTest(t, other) // CHECKL~1.TXT
	plain := filepath.Join(dst, "REPORT~1.TXT")
	writeShortTest(t, plain) // its only name
	for _, n := range []string{"checklist one.txt", "checklist two.txt", "checklist three.txt", "report of the year.txt"} {
		writeShortTest(t, filepath.Join(dst, n))
	}
	items := shortNameItems(dst, []string{"checklist one.txt", "checklist three.txt", "checklist two.txt", "report of the year.txt"}, map[string]string{
		"checklist one.txt":      "CHECKL~1.TXT", // the other file's
		"checklist two.txt":      "CHECKL~4.TXT", // the third's, which has none recorded
		"report of the year.txt": "REPORT~1.TXT", // the other file's own name
	})
	three := filepath.Join(dst, "checklist three.txt")
	if got := shortNameOf(three); got != "CHECKL~4.TXT" {
		t.Skipf("Windows gave the third file %q", got)
	}
	res := applyShortNameItems(t, items)
	if res.ShortNames != 1 || res.ShortNamesFailed != 2 || !strings.Contains(res.ShortNameErr, "checklist not of the restore.txt has it and keeps it") {
		t.Errorf("put back %d, not %d (%s), want 1 and 2", res.ShortNames, res.ShortNamesFailed, res.ShortNameErr)
	}
	for p, want := range map[string]string{other: "CHECKL~1.TXT", plain: "", filepath.Join(dst, "checklist one.txt"): "CHECKL~2.TXT",
		filepath.Join(dst, "checklist two.txt"): "CHECKL~4.TXT", three: "CHECKL~3.TXT", filepath.Join(dst, "report of the year.txt"): "REPORT~2.TXT"} {
		if got := shortNameOf(p); got != want {
			t.Errorf("%s: short name %q, want %q", filepath.Base(p), got, want)
		}
	}
}

// The items come in any order (a parallel extraction lists files as they are
// done), so the pass may leave a folder before it has seen all its files.
func TestShortNamesInAnyOrder(t *testing.T) {
	_, dst := shortNameDirs(t)
	names := map[string]string{}
	var paths []string
	for _, d := range []string{"one", "two"} {
		if err := os.Mkdir(filepath.Join(dst, d), 0o755); err != nil {
			t.Fatal(err)
		}
		for i := 1; i <= 4; i++ {
			p := fmt.Sprintf("%s/checklist number %d.txt", d, i)
			writeShortTest(t, filepath.Join(dst, filepath.FromSlash(p)))
			names[p] = fmt.Sprintf("CHECKL~%d.TXT", i%4+1) // a ring of four
			paths = append(paths, p)
		}
	}
	sort.Slice(paths, func(i, j int) bool { return paths[i][4:] < paths[j][4:] }) // one, two, one, two
	res := applyShortNameItems(t, shortNameItems(dst, paths, names))
	if res.ShortNames != 8 || res.ShortNamesFailed != 0 {
		t.Errorf("put back %d, not %d (%s)", res.ShortNames, res.ShortNamesFailed, res.ShortNameErr)
	}
	for p, s := range shortNamesUnder(t, dst) {
		if strings.Contains(p, "/") && s != names[p] {
			t.Errorf("%s: short name %q, want %q", p, s, names[p])
		}
	}
}

// A restore that stopped in the middle of an exchange leaves a file without a
// short name: the next one puts it right. And a file that cannot be changed
// keeps the name it has, and so does the one that wanted it.
func TestShortNamesAfterAStopAndInUse(t *testing.T) {
	_, dst := shortNameDirs(t)
	one, two := filepath.Join(dst, "checklist one.txt"), filepath.Join(dst, "checklist two.txt")
	writeShortTest(t, one)
	writeShortTest(t, two)
	items := shortNameItems(dst, []string{"checklist one.txt", "checklist two.txt"}, map[string]string{"checklist one.txt": "CHECKL~2.TXT", "checklist two.txt": "CHECKL~1.TXT"})

	p, _ := windows.UTF16PtrFromString(two)
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	res := applyShortNameItems(t, items)
	_ = windows.CloseHandle(h)
	if a, b := shortNameOf(one), shortNameOf(two); res.ShortNamesFailed != 2 || a != "CHECKL~1.TXT" || b != "CHECKL~2.TXT" {
		t.Fatalf("with the second file in use: %q and %q, %d not put back (%s)", a, b, res.ShortNamesFailed, res.ShortNameErr)
	}

	if err := applyShortName(two, ""); err != nil {
		t.Fatal(err)
	}
	res = applyShortNameItems(t, items)
	if a, b := shortNameOf(one), shortNameOf(two); res.ShortNamesFailed != 0 || a != "CHECKL~2.TXT" || b != "CHECKL~1.TXT" {
		t.Errorf("%q and %q, %d not put back (%s)", a, b, res.ShortNamesFailed, res.ShortNameErr)
	}
}

// A restore cancelled while the names of a folder are put right stops there,
// says it was cancelled and calls no name failed. Every file still has one.
func TestShortNamesCancelled(t *testing.T) {
	_, dst := shortNameDirs(t)
	names := map[string]string{}
	var paths []string
	for i := 1; i <= 4; i++ {
		p := fmt.Sprintf("checklist number %d.txt", i)
		writeShortTest(t, filepath.Join(dst, p))
		names[p] = fmt.Sprintf("CHECKL~%d.TXT", i%4+1)
		paths = append(paths, p)
	}
	for _, after := range []int{0, 2} { // names set before the cancel
		var res FileMetaApplyResult
		s := newShortNames(&res, func() bool { return res.ShortNames >= after })
		for _, it := range shortNameItems(dst, paths, names) {
			s.add(&it)
		}
		if s.finish() || res.ShortNames != after || res.ShortNamesFailed != 0 {
			t.Errorf("cancelled after %d: put back %d, not %d (%s)", after, res.ShortNames, res.ShortNamesFailed, res.ShortNameErr)
		}
		for p, short := range shortNamesUnder(t, dst) {
			if short == "" {
				t.Errorf("cancelled after %d: %s is left without a short name", after, p)
			}
		}
	}

	// Through the whole apply, cancelled as its first pass ends.
	for i, p := range paths {
		names[p] = fmt.Sprintf("CHECKX~%d.TXT", i+1)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	seen := 0
	res, err := ApplyFileMetaItems(shortNameItems(dst, paths, names), FileMetaApplyOptions{Attrs: true, Ctx: ctx,
		Progress: func(pass, passes, n, total int) {
			if seen++; seen == len(paths) {
				cancel()
			}
		}})
	if !errors.Is(err, ErrFileMetaCancelled) || res.ShortNames != 0 || res.ShortNamesFailed != 0 {
		t.Errorf("error %v, put back %d, not %d; want cancelled and none", err, res.ShortNames, res.ShortNamesFailed)
	}
}

// On a volume with short names switched off none is set, and one line says so.
// PBS_SHORTNAME_OFF_DIR names a folder on such a volume.
func TestShortNamesSwitchedOff(t *testing.T) {
	base := os.Getenv("PBS_SHORTNAME_OFF_DIR")
	if base == "" {
		t.Skip("set PBS_SHORTNAME_OFF_DIR to a folder on a volume that takes no short names")
	}
	dst, err := os.MkdirTemp(base, "shortname")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dst)
	names := map[string]string{}
	var paths []string
	for i := 1; i <= 5; i++ {
		p := fmt.Sprintf("checklist number %d.txt", i)
		writeShortTest(t, filepath.Join(dst, p))
		names[p] = fmt.Sprintf("CHECKL~%d.ZZZ", i)
		paths = append(paths, p)
	}
	before := shortNamesUnder(t, dst)
	res := applyShortNameItems(t, shortNameItems(dst, paths, names))
	t.Log(res.DetailLines())
	if res.ShortNames != 0 || res.ShortNamesFailed != 5 || len(res.DetailLines()) != 1 || !strings.Contains(res.ShortNameErr, "volume") {
		t.Errorf("put back %d, not %d: %v", res.ShortNames, res.ShortNamesFailed, res.DetailLines())
	}
	for p, s := range shortNamesUnder(t, dst) {
		if s != before[p] {
			t.Errorf("%s was given the short name %q", p, s)
		}
	}
}
