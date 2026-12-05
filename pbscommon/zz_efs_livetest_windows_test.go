//go:build windows

package pbscommon

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Opt-in (PBS_WINEFS=1) tests of the Windows file details on a real NTFS
// drive: the backup privilege, sparse files, compression and EFS.

func winefsOn(t *testing.T) {
	t.Helper()
	if os.Getenv("PBS_WINEFS") == "" {
		t.Skip("set PBS_WINEFS=1 (needs an NTFS drive, elevated)")
	}
}

func attrsOf(t *testing.T, p string) uint32 {
	t.Helper()
	pp, _ := windows.UTF16PtrFromString(p)
	a, err := windows.GetFileAttributes(pp)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// allocated is the bytes a file takes on disk.
func allocated(t *testing.T, p string) int64 {
	t.Helper()
	pp, _ := windows.UTF16PtrFromString(p)
	var hi uint32
	lo, _, e := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCompressedFileSizeW").Call(uintptr(unsafe.Pointer(pp)), uintptr(unsafe.Pointer(&hi)))
	if uint32(lo) == 0xFFFFFFFF && e != windows.Errno(0) {
		t.Fatal(e)
	}
	return int64(hi)<<32 | int64(uint32(lo))
}

func TestWinEFSBackupPrivilege(t *testing.T) {
	winefsOn(t)
	if BackupPrivilegeActive() {
		t.Skip("the privilege is already on in this process (another test ran first)")
	}
	// A file its own permissions deny everyone is still read with backup rights.
	dir := t.TempDir()
	p := filepath.Join(dir, "locked.txt")
	if err := os.WriteFile(p, []byte("locked content"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{p, "/inheritance:r"},
		{p, "/grant", `NT AUTHORITY\Authenticated Users:(RX)`},
		{p, "/deny", `BUILTIN\Administrators:(F)`},
		{p, "/deny", `NT AUTHORITY\SYSTEM:(F)`},
	} {
		if out, err := exec.Command("icacls", args...).CombinedOutput(); err != nil {
			t.Fatalf("icacls %v: %v %s", args, err, out)
		}
	}
	// Without the privilege the open is refused, as today.
	if _, err := os.ReadFile(p); err == nil {
		t.Skip("the permission denial did not keep this account out")
	}
	if f, err := openPlain(p); err == nil {
		f.Close()
		t.Fatal("openPlain opened a denied file without the privilege")
	}
	if !EnableBackupPrivilege() {
		t.Skip("this account does not hold SeBackupPrivilege (not elevated)")
	}
	if !BackupPrivilegeActive() {
		t.Fatal("enabled, but not reported active")
	}
	f, err := openPlain(p)
	if err != nil {
		t.Fatalf("not read with backup rights: %v", err)
	}
	b := make([]byte, 64)
	n, _ := f.Read(b)
	f.Close()
	if string(b[:n]) != "locked content" {
		t.Fatalf("read %q", b[:n])
	}
	// The folder listing too.
	ents, err := readDirSource(dir)
	if err != nil || len(ents) != 1 || ents[0].Name() != "locked.txt" {
		t.Fatalf("listing: %v %v", ents, err)
	}
}

func extractOne(t *testing.T, arch []byte, meta *BackupFileMeta, dest string, parallel bool) []PXARExtractedFile {
	t.Helper()
	pr := NewPXARReader(arch)
	pr.SetFileMetaInfo(FileMetaInfoFor(meta))
	rw := func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) }
	var files []PXARExtractedFile
	var err error
	if parallel {
		files, err = pr.ExtractWithRewriterParallel(rw, nil, true, 3)
	} else {
		files, err = pr.ExtractWithRewriter(rw, nil, true)
	}
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestWinEFSSparseRestore(t *testing.T) {
	winefsOn(t)
	const size = 8 << 20
	content := make([]byte, size)
	copy(content, "head of the file")
	copy(content[4<<20:], "middle of the file")
	copy(content[size-20:], "tail of the file")
	plain := bytes.Repeat([]byte("p"), 100000)
	arch := makePXAR(t, pxarFile("sparse.bin", content), pxarFile("dense.bin", plain), pxarFile("zeros.bin", make([]byte, size)))
	meta := &BackupFileMeta{Entries: []FileMetaEntry{
		{Path: "sparse.bin", Attrs: attrSparse | 0x20},
		{Path: "zeros.bin", Attrs: attrSparse | 0x20},
		{Path: "dense.bin", Attrs: 0x20}, // not sparse: written in full, not marked
	}}
	for _, parallel := range []bool{false, true} {
		dest := t.TempDir()
		extractOne(t, arch, meta, dest, parallel)
		sp := filepath.Join(dest, "sparse.bin")
		got, err := os.ReadFile(sp)
		if err != nil || !bytes.Equal(got, content) {
			t.Fatalf("parallel=%v: sparse.bin content differs (%v)", parallel, err)
		}
		if attrsOf(t, sp)&attrSparse == 0 {
			t.Errorf("parallel=%v: sparse.bin not marked sparse", parallel)
		}
		if a := allocated(t, sp); a > 1<<20 {
			t.Errorf("parallel=%v: sparse.bin takes %d bytes on disk for %d of content with holes", parallel, a, size)
		} else {
			t.Logf("parallel=%v: sparse.bin %d bytes logical, %d on disk", parallel, size, a)
		}
		zp := filepath.Join(dest, "zeros.bin")
		if fi, _ := os.Stat(zp); fi == nil || fi.Size() != size {
			t.Errorf("parallel=%v: zeros.bin size wrong: %v", parallel, fi)
		}
		if a := allocated(t, zp); a > 64<<10 {
			t.Errorf("parallel=%v: zeros.bin takes %d bytes on disk", parallel, a)
		}
		dp := filepath.Join(dest, "dense.bin")
		if attrsOf(t, dp)&attrSparse != 0 {
			t.Errorf("parallel=%v: a file not recorded as sparse was marked sparse", parallel)
		}
		if b, _ := os.ReadFile(dp); !bytes.Equal(b, plain) {
			t.Errorf("parallel=%v: dense.bin differs", parallel)
		}
	}
}

func TestWinEFSCompressionApply(t *testing.T) {
	winefsOn(t)
	dir := t.TempDir()
	f := filepath.Join(dir, "c.txt")
	if err := os.WriteFile(f, bytes.Repeat([]byte("compress me "), 50000), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "folder")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{f, sub} {
		changed, err := ApplyCompression(p)
		if err != nil || !changed {
			t.Fatalf("%s: changed=%v err=%v", p, changed, err)
		}
		if attrsOf(t, p)&attrCompressed == 0 {
			t.Fatalf("%s not compressed", p)
		}
		if changed, err := ApplyCompression(p); err != nil || changed {
			t.Fatalf("second apply on %s: %v %v", p, changed, err)
		}
	}
	if a := allocated(t, f); a >= 600000 {
		t.Errorf("compressed file still takes %d bytes", a)
	}
	// A read-only file is compressed too, and stays read-only.
	ro := filepath.Join(dir, "ro.txt")
	os.WriteFile(ro, bytes.Repeat([]byte("ro "), 20000), 0o644)
	p, _ := windows.UTF16PtrFromString(ro)
	windows.SetFileAttributes(p, windows.FILE_ATTRIBUTE_READONLY)
	if _, err := ApplyCompression(ro); err != nil {
		t.Fatalf("read-only file: %v", err)
	}
	if a := attrsOf(t, ro); a&attrCompressed == 0 || a&windows.FILE_ATTRIBUTE_READONLY == 0 {
		t.Fatalf("read-only file attrs %#x", a)
	}
	// Through the shared apply, as a restore does it.
	g := filepath.Join(dir, "g.txt")
	os.WriteFile(g, bytes.Repeat([]byte("g"), 100000), 0o644)
	res, err := ApplyFileMetaItems([]FileMetaItem{{Path: g, Entry: FileMetaEntry{Path: "g.txt", Attrs: attrCompressed | 0x20}, File: PXARExtractedFile{Path: g}}},
		FileMetaApplyOptions{Attrs: true})
	if err != nil || res.CompressApplied != 1 || attrsOf(t, g)&attrCompressed == 0 {
		t.Fatalf("apply: %+v %v attrs=%#x", res, err, attrsOf(t, g))
	}
}

func encryptFile(p string) error {
	pp, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return err
	}
	r, _, e := windows.NewLazySystemDLL("advapi32.dll").NewProc("EncryptFileW").Call(uintptr(unsafe.Pointer(pp)))
	if r == 0 {
		return e
	}
	return nil
}

// An export that cannot be imported (damaged, so the import fails) is kept as
// "<name>.efs" with the reason, never written as the file itself, and nothing
// is left half made.
func TestWinEFSImportFailureFallsBack(t *testing.T) {
	winefsOn(t)
	bad := append(append([]byte{}, efsExportHeader...), bytes.Repeat([]byte{0xAB}, 900)...)
	arch := makePXAR(t, pxarFile("broken.txt", bad), pxarFile("fine.txt", []byte("fine\n")))
	meta := &BackupFileMeta{Entries: []FileMetaEntry{{Path: "broken.txt", Attrs: attrEncrypted, EFS: true}}}
	for _, parallel := range []bool{false, true} {
		dest := t.TempDir()
		files := extractOne(t, arch, meta, dest, parallel)
		if _, err := os.Stat(filepath.Join(dest, "broken.txt")); err == nil {
			t.Fatalf("parallel=%v: the damaged export was written as broken.txt", parallel)
		}
		if b, err := os.ReadFile(filepath.Join(dest, "broken.txt.efs")); err != nil || !bytes.Equal(b, bad) {
			t.Fatalf("parallel=%v: broken.txt.efs: %v", parallel, err)
		}
		left, _ := filepath.Glob(filepath.Join(dest, "*"))
		if len(left) != 2 {
			t.Errorf("parallel=%v: files left in the folder: %v", parallel, left)
		}
		var saved *PXARExtractedFile
		for i := range files {
			if files[i].EFS == EFSSaved {
				saved = &files[i]
			}
		}
		if saved == nil || saved.EFSNote == "" {
			t.Fatalf("parallel=%v: no saved result with a reason: %+v", parallel, files)
		}
		t.Logf("parallel=%v: %s: %s", parallel, saved.Path, saved.EFSNote)
	}
}

func TestWinEFSRoundTrip(t *testing.T) {
	winefsOn(t)
	EnableBackupPrivilege()
	dir := t.TempDir()
	src := filepath.Join(dir, "enc.txt")
	content := bytes.Repeat([]byte("EFS secret content "), 5000)
	if err := os.WriteFile(src, content, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := encryptFile(src); err != nil {
		t.Skipf("EFS not available here: %v", err)
	}
	fi, _ := os.Stat(src)
	if !isEFSInfo(fi) {
		t.Fatalf("the encrypted file is not recognised as EFS (%+v)", fi.Sys())
	}
	// Archive it through the real walk: the export, never the plain content.
	var out bytes.Buffer
	a := &PXARArchive{ArchiveName: "test.pxar.didx"}
	a.WriteCB = func(b []byte) error { out.Write(b); return nil }
	a.CatalogWriteCB = func(b []byte) error { return nil }
	col := NewNTFSMetaCollector(dir, "test")
	a.MetaCollector = col
	a.Create()
	if _, err := a.WriteDir(dir, "", true); err != nil {
		t.Fatal(err)
	}
	if a.EFSFiles != 1 || col.EFSFiles() != 1 {
		t.Fatalf("EFS files counted: archive %d, collector %d", a.EFSFiles, col.EFSFiles())
	}
	if bytes.Contains(out.Bytes(), []byte("EFS secret content")) {
		t.Fatal("the archive holds the file decrypted")
	}
	meta, _ := col.FinalizeRaw()
	var ent *FileMetaEntry
	for i := range meta.Entries {
		if meta.Entries[i].Path == "enc.txt" {
			ent = &meta.Entries[i]
		}
	}
	if ent == nil || !ent.EFS || ent.Attrs&attrEncrypted == 0 || len(ent.Streams) != 0 {
		t.Fatalf("details entry: %+v", ent)
	}
	for _, parallel := range []bool{false, true} {
		dest := t.TempDir()
		files := extractOne(t, out.Bytes(), meta, dest, parallel)
		var got *PXARExtractedFile
		for i := range files {
			if files[i].ArchivePath == "enc.txt" {
				got = &files[i]
			}
		}
		if got == nil || got.EFS != EFSRestored {
			t.Fatalf("parallel=%v: result %+v", parallel, files)
		}
		dp := filepath.Join(dest, "enc.txt")
		if attrsOf(t, dp)&attrEncrypted == 0 {
			t.Errorf("parallel=%v: restored file is not encrypted", parallel)
		}
		b, err := os.ReadFile(dp)
		if err != nil || !bytes.Equal(b, content) {
			t.Errorf("parallel=%v: the restored file does not open as the same content (%v)", parallel, err)
		}
		if got.EFSNote != "" {
			t.Logf("certificate note: %s", got.EFSNote)
		}
		if _, err := os.Stat(dp + ".efs"); err == nil {
			t.Errorf("parallel=%v: a .efs copy was left behind", parallel)
		}
	}
}
