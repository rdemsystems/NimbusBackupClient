//go:build windows

package pbscommon

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Opt-in (PBS_WINFINAL=1, an NTFS drive, run elevated) checks of the last
// restore fixes: folder times set after everything given to what is inside the
// folder, the in-place top folder's times, a file that must not stay compressed
// in a compressed folder, and verify of an encrypted (EFS) file.

func winfinalOn(t *testing.T) string {
	t.Helper()
	if os.Getenv("PBS_WINFINAL") == "" {
		t.Skip("set PBS_WINFINAL=1 (needs an NTFS drive, elevated)")
	}
	base := os.Getenv("PBS_WINFINAL_DIR")
	if base == "" {
		return t.TempDir()
	}
	dir := filepath.Join(base, t.Name())
	_ = os.RemoveAll(dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// fileTimes returns a folder's creation, access and write times as FILETIMEs.
func fileTimes(t *testing.T, p string) (created, accessed, written int64) {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	d := fi.Sys().(*syscall.Win32FileAttributeData)
	ft := func(f syscall.Filetime) int64 { return int64(f.HighDateTime)<<32 | int64(f.LowDateTime) }
	return ft(d.CreationTime), ft(d.LastAccessTime), ft(d.LastWriteTime)
}

func toFiletime(tm time.Time) int64 {
	ft := syscall.NsecToFiletime(tm.UnixNano())
	return int64(ft.HighDateTime)<<32 | int64(ft.LowDateTime)
}

// A folder whose children get short names, object IDs and streams back ends
// with the times it was given: the last pass sets them after all of it.
func TestWinFinalFolderTimesLast(t *testing.T) {
	root := winfinalOn(t)
	EnableBackupPrivilege()
	dir := filepath.Join(root, "short")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	long := filepath.Join(dir, "A long file name number one.txt")
	if err := os.WriteFile(long, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	mod := time.Date(2020, 5, 6, 7, 8, 9, 123456700, time.UTC)
	created := time.Date(2019, 1, 2, 3, 4, 5, 100, time.UTC)
	accessed := time.Date(2021, 7, 8, 9, 10, 11, 200, time.UTC)
	files := []PXARExtractedFile{
		{Path: dir, ArchivePath: "short", IsDir: true, ModTime: mod.Unix(), ModNanos: uint32(mod.Nanosecond()), ModTimeSet: true},
		{Path: long, ArchivePath: "short/A long file name number one.txt", ModTime: mod.Unix(), ModNanos: uint32(mod.Nanosecond()), ModTimeSet: true},
	}
	meta := &BackupFileMeta{Entries: []FileMetaEntry{
		{Path: "short", IsDir: true, Attrs: 0x10, Created: toFiletime(created), Accessed: toFiletime(accessed), SDDLIdx: -1},
		{Path: "short/A long file name number one.txt", Attrs: 0x20, ShortName: "MYLONG~1.TXT", SDDLIdx: -1},
	}}
	c := RestoreChoices{}
	// The folder's times set early (as the old order did), then the rest of
	// the finish: the short name given to the file moves the folder's times.
	ApplyDirTimes(files)
	res, err := ApplyFileMeta(meta, files, c.MetaApply())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("short names put back %d, failed %d (%s)", res.ShortNames, res.ShortNamesFailed, res.ShortNameErr)
	_, a0, w0 := fileTimes(t, dir)
	t.Logf("after the side-car apply: written %d (want %d), accessed %d (want %d)", w0, toFiletime(mod), a0, toFiletime(accessed))
	if res.ShortNames == 0 {
		t.Skip("this volume takes no short names, so nothing moves the folder's times")
	}
	if n, f := ApplyFolderTimesLast(files, meta, c.MetaApply()); n != 1 || f != 0 {
		t.Fatalf("last pass applied %d, failed %d, want 1 and 0", n, f)
	}
	cr, a, w := fileTimes(t, dir)
	if w != toFiletime(mod) || a != toFiletime(accessed) || cr != toFiletime(created) {
		t.Errorf("folder times created %d accessed %d written %d, want %d %d %d", cr, a, w, toFiletime(created), toFiletime(accessed), toFiletime(mod))
	}
	if sn := shortNameOf(OSPath(long)); sn != "MYLONG~1.TXT" {
		t.Errorf("short name %q, want MYLONG~1.TXT", sn)
	}
}

// The restore's top folder, already there (an in-place restore), gets its
// recorded times back and nothing else: its permissions stay.
func TestWinFinalInPlaceTopFolderTimes(t *testing.T) {
	root := winfinalOn(t)
	top := filepath.Join(root, "top")
	if err := os.Mkdir(top, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(top, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	pr := NewPXARReader(standardPXAR(t))
	rootEnt, ok := pr.rootEntry()
	if !ok {
		t.Fatal("no root entry")
	}
	rec := time.Unix(rootEnt.ModTime, int64(rootEnt.ModNanos))
	c := RestoreChoices{}
	c.Overwrite = OverwriteAll()
	c.PrepareReader(pr, nil, nil)
	rw := func(p string) string { return filepath.Join(top, filepath.FromSlash(p)) }
	files, err := pr.ExtractWithRewriter(rw, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, f := range files {
		if f.ArchivePath == ArchiveTopPath && f.TimesOnly {
			found = true
		}
	}
	if !found {
		t.Fatal("the existing top folder is not listed for its times")
	}
	if _, err := c.FinishRestore(files, nil); err != nil {
		t.Fatal(err)
	}
	_, _, w := fileTimes(t, top)
	if w != toFiletime(rec) {
		t.Errorf("top folder written time %d, want %d", w, toFiletime(rec))
	}
}

// A file made in a compressed folder starts compressed; the restore puts it
// back as it was recorded (not compressed), and leaves a compressed one alone.
func TestWinFinalClearCompression(t *testing.T) {
	root := winfinalOn(t)
	dir := filepath.Join(root, "compdir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyCompression(dir); err != nil {
		t.Skipf("this volume cannot compress: %v", err)
	}
	plain := filepath.Join(dir, "uncompressed.txt")
	packed := filepath.Join(dir, "compressed.txt")
	for _, p := range []string{plain, packed} {
		if err := os.WriteFile(p, []byte("some text some text some text some text"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if attrsOf(t, plain)&windows.FILE_ATTRIBUTE_COMPRESSED == 0 {
		t.Fatal("a file made in a compressed folder is not compressed: the test does not show the problem")
	}
	files := []PXARExtractedFile{
		{Path: dir, ArchivePath: "compdir", IsDir: true},
		{Path: plain, ArchivePath: "compdir/uncompressed.txt"},
		{Path: packed, ArchivePath: "compdir/compressed.txt"},
	}
	meta := &BackupFileMeta{Entries: []FileMetaEntry{
		{Path: "compdir", IsDir: true, Attrs: 0x10 | attrCompressed, SDDLIdx: -1},
		{Path: "compdir/uncompressed.txt", Attrs: 0x20, SDDLIdx: -1},
		{Path: "compdir/compressed.txt", Attrs: 0x20 | attrCompressed, SDDLIdx: -1},
	}}
	res, err := ApplyFileMeta(meta, files, RestoreChoices{}.MetaApply())
	if err != nil {
		t.Fatal(err)
	}
	if res.CompressCleared != 1 {
		t.Errorf("CompressCleared %d, want 1", res.CompressCleared)
	}
	if a := attrsOf(t, plain); a&windows.FILE_ATTRIBUTE_COMPRESSED != 0 {
		t.Errorf("uncompressed.txt attributes %#x: still compressed", a)
	}
	if a := attrsOf(t, packed); a&windows.FILE_ATTRIBUTE_COMPRESSED == 0 {
		t.Errorf("compressed.txt attributes %#x: lost its compression", a)
	}
	if a := attrsOf(t, dir); a&windows.FILE_ATTRIBUTE_COMPRESSED == 0 {
		t.Errorf("compdir attributes %#x: lost its compression", a)
	}
}

// Verify compares an encrypted file as its raw export, the form the snapshot
// holds, so it neither fails on the plain size nor on the account.
func TestWinFinalVerifyEFS(t *testing.T) {
	root := winfinalOn(t)
	p := filepath.Join(root, "secret.txt")
	if err := os.WriteFile(p, []byte("secret secret secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := encryptDir(p); err != nil { // EncryptFileW, which takes a file as well
		t.Skipf("EFS not available here: %v", err)
	}
	size, sum, err := efsRawSum(p)
	if err != nil {
		t.Fatalf("raw export: %v", err)
	}
	f := PXARExtractedFile{Path: p, ArchivePath: "secret.txt", Size: uint64(size), SHA256: sum, EFS: EFSRestored}
	rep, err := VerifyRestored(context.Background(), []PXARExtractedFile{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Verified != 1 || len(rep.Failures) != 0 || rep.EFSNotCompared != 0 {
		t.Errorf("report %+v, want the file verified", rep)
	}
	bad := f
	bad.SHA256 = sha256Of("not the export")
	rep, _ = VerifyRestored(context.Background(), []PXARExtractedFile{bad}, nil)
	if len(rep.Failures) != 1 {
		t.Errorf("a file that differs from the snapshot: report %+v, want one failure", rep)
	}
	// What a plain read gives is a different size from the stored raw export,
	// which is what used to be reported as not matching.
	plain := f
	plain.EFS = ""
	if reason, _ := verifyOneFile(plain); reason == "" {
		t.Logf("the plain read happens to match (size %d)", size)
	} else {
		t.Logf("a plain read, as before: %s", reason)
	}
}

// With attributes and permissions off, the case-sensitive flag still comes
// back (it is the folder's structure).
func TestWinFinalCaseFlagWithPermissionsOff(t *testing.T) {
	root := winfinalOn(t)
	meta := &BackupFileMeta{Entries: []FileMetaEntry{{Path: "cs", IsDir: true, CaseSensitive: true}}}
	pr := NewPXARReader(standardPXAR(t))
	RestoreChoices{IgnorePermissions: true}.PrepareReader(pr, nil, meta)
	if pr.dirInit == nil {
		t.Fatal("no case-sensitive folder handling with permissions off")
	}
	dir := filepath.Join(root, "cs")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if note := pr.dirInit("cs", dir); note != "" {
		t.Skipf("case-sensitive folders unavailable: %s", note)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub.txt"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SUB.txt"), []byte("2"), 0o644); err != nil {
		t.Fatal(err)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 2 {
		t.Errorf("%d files in the folder, want 2 (sub.txt and SUB.txt kept apart)", len(ents))
	}
}
