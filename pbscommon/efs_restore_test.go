package pbscommon

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFileMetaEntryEFSField(t *testing.T) {
	b, err := json.Marshal(FileMetaEntry{Path: "a", Attrs: attrEncrypted, EFS: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"efs":true`) {
		t.Fatalf("the EFS mark is not recorded: %s", b)
	}
	b, _ = json.Marshal(FileMetaEntry{Path: "a", Attrs: 0x20})
	if strings.Contains(string(b), "efs") {
		t.Fatalf("an ordinary entry records an EFS field: %s", b)
	}
	var back FileMetaEntry
	if err := json.Unmarshal([]byte(`{"p":"x","s":0,"a":16384,"efs":true}`), &back); err != nil || !back.EFS {
		t.Fatalf("EFS mark not read back: %+v %v", back, err)
	}
}

func TestFileMetaInfoFor(t *testing.T) {
	if FileMetaInfoFor(nil) != nil {
		t.Fatal("a missing record must give no lookup")
	}
	meta := &BackupFileMeta{Entries: []FileMetaEntry{
		{Path: "plain.txt", Attrs: 0x20},
		{Path: "enc.txt", Attrs: attrEncrypted, EFS: true},
		{Path: "sparse.bin", Attrs: attrSparse | 0x20},
		{Path: "oldenc.txt", Attrs: attrEncrypted}, // an older backup: plain content
		{Path: "dir", IsDir: true, Attrs: attrSparse},
	}}
	fn := FileMetaInfoFor(meta)
	if fn == nil {
		t.Fatal("no lookup")
	}
	if e := fn("enc.txt"); e == nil || !e.EFS {
		t.Errorf("enc.txt: %+v", e)
	}
	if e := fn("sparse.bin"); e == nil || e.EFS {
		t.Errorf("sparse.bin: %+v", e)
	}
	for _, p := range []string{"plain.txt", "oldenc.txt", "dir", "missing"} {
		if fn(p) != nil {
			t.Errorf("%s must not be in the lookup", p)
		}
	}
	if FileMetaInfoFor(&BackupFileMeta{Entries: []FileMetaEntry{{Path: "p"}}}) != nil {
		t.Error("nothing special: no lookup")
	}
}

// A raw EFS export must never be written under the file's own name as if it
// were the plain content. Away from Windows it becomes "<name>.efs".
func TestRawEFSIsNeverWrittenAsPlainContent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("on Windows the export is imported (live test)")
	}
	raw := append(append([]byte{}, efsExportHeader...), bytes.Repeat([]byte("RAW-EFS-EXPORT\x00\x01\x02"), 60)...)
	arch := makePXAR(t,
		pxarFile("plain.txt", []byte("plain\n")),
		pxarFile("secret.txt", raw),
		pxarFile("sub/deep.txt", raw),
	)
	meta := &BackupFileMeta{Entries: []FileMetaEntry{
		{Path: "secret.txt", Attrs: attrEncrypted, EFS: true},
		{Path: "sub/deep.txt", Attrs: attrEncrypted, EFS: true},
	}}
	for _, parallel := range []bool{false, true} {
		dest := t.TempDir()
		rw := func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) }
		pr := NewPXARReader(arch)
		pr.SetFileMetaInfo(FileMetaInfoFor(meta))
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
		if _, err := os.Stat(filepath.Join(dest, "secret.txt")); err == nil {
			t.Fatalf("parallel=%v: the raw export was written as secret.txt, as if it were the content", parallel)
		}
		got, err := os.ReadFile(filepath.Join(dest, "secret.txt.efs"))
		if err != nil || string(got) != string(raw) {
			t.Fatalf("parallel=%v: secret.txt.efs: %q %v", parallel, got, err)
		}
		if _, err := os.Stat(filepath.Join(dest, "sub", "deep.txt.efs")); err != nil {
			t.Fatalf("parallel=%v: sub/deep.txt.efs missing: %v", parallel, err)
		}
		if b, _ := os.ReadFile(filepath.Join(dest, "plain.txt")); string(b) != "plain\n" {
			t.Fatalf("parallel=%v: plain.txt: %q", parallel, b)
		}
		saved := 0
		for _, f := range files {
			if f.EFS == EFSSaved {
				saved++
				if !strings.HasSuffix(f.Path, ".efs") || f.ArchivePath != "" || f.EFSNote == "" {
					t.Errorf("saved result: %+v", f)
				}
			}
		}
		if saved != 2 {
			t.Fatalf("parallel=%v: %d saved results, want 2", parallel, saved)
		}
		s := SummarizeEFS(files, meta)
		if s.Saved != 2 || s.Restored != 0 || len(s.Lines) != 1 || !strings.Contains(s.Lines[0], ".efs") {
			t.Fatalf("summary: %+v", s)
		}
	}
}

// With no metadata record at all (it could not be downloaded) a raw export is
// still recognised by its header and never written as the plain file.
func TestRawEFSRecognisedWithoutMetadataRecord(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("on Windows the export is imported (live test)")
	}
	raw := append(append([]byte{}, efsExportHeader...), bytes.Repeat([]byte("x"), 700)...)
	short := append([]byte{}, efsExportHeader...) // too short to be an export
	arch := makePXAR(t, pxarFile("a.txt", raw), pxarFile("b.txt", short), pxarFile("c.txt", bytes.Repeat([]byte("plain "), 200)))
	dest := t.TempDir()
	pr := NewPXARReader(arch) // no SetFileMetaInfo
	files, err := pr.ExtractWithRewriter(func(p string) string { return filepath.Join(dest, p) }, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "a.txt")); err == nil {
		t.Fatal("a raw export was written as a.txt")
	}
	if _, err := os.Stat(filepath.Join(dest, "a.txt.efs")); err != nil {
		t.Fatalf("a.txt.efs missing: %v", err)
	}
	for _, n := range []string{"b.txt", "c.txt"} {
		if _, err := os.Stat(filepath.Join(dest, n)); err != nil {
			t.Errorf("%s was not written under its own name: %v", n, err)
		}
	}
	if s := SummarizeEFS(files, nil); s.Saved != 1 {
		t.Fatalf("summary %+v", s)
	}
}

func TestSummarizeEFSOlderBackupsRestoredAsPlain(t *testing.T) {
	meta := &BackupFileMeta{Entries: []FileMetaEntry{
		{Path: "old1.txt", Attrs: attrEncrypted},
		{Path: "old2.txt", Attrs: attrEncrypted | 0x20},
		{Path: "new.txt", Attrs: attrEncrypted, EFS: true},
		{Path: "notrestored.txt", Attrs: attrEncrypted},
	}}
	files := []PXARExtractedFile{
		{Path: "/r/old1.txt", ArchivePath: "old1.txt"},
		{Path: "/r/old2.txt", ArchivePath: "old2.txt"},
		{Path: "/r/new.txt.efs", EFS: EFSSaved, EFSNote: "x"},
		{Path: "/r/notrestored.txt", Skipped: true},
	}
	s := SummarizeEFS(files, meta)
	if s.Plain != 2 {
		t.Fatalf("plain count %d, want 2", s.Plain)
	}
	found := false
	for _, l := range s.Lines {
		if strings.Contains(l, "older version") && strings.Contains(l, "encrypt them again") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no line suggesting re-encryption: %v", s.Lines)
	}
}

func TestSummarizeEFSCertificateWarning(t *testing.T) {
	files := []PXARExtractedFile{
		{Path: `C:\r\a.txt`, ArchivePath: "a.txt", EFS: EFSRestored},
		{Path: `C:\r\b.txt`, ArchivePath: "b.txt", EFS: EFSRestored, EFSNote: "does not hold the EFS certificate"},
	}
	s := SummarizeEFS(files, nil)
	if s.Restored != 2 || s.NoCert != 1 {
		t.Fatalf("%+v", s)
	}
	if len(s.Lines) != 2 || !strings.HasPrefix(s.Lines[1], "Warning: ") || !strings.Contains(s.Lines[1], "b.txt") {
		t.Fatalf("lines: %v", s.Lines)
	}
}

func TestEFSBackupWarning(t *testing.T) {
	if EFSBackupWarning(0) != "" {
		t.Fatal("no warning for no files")
	}
	one, many := EFSBackupWarning(1), EFSBackupWarning(7)
	for _, w := range []string{one, many} {
		for _, want := range []string{"encrypted form", "EFS certificate", "Manage file encryption certificates", "reinstalled Windows"} {
			if !strings.Contains(w, want) {
				t.Errorf("%q lacks %q", w, want)
			}
		}
		if strings.ContainsAny(w, "\u2013\u2014") {
			t.Errorf("dash in %q", w)
		}
	}
	if !strings.HasPrefix(one, "1 encrypted (EFS) file was") || !strings.HasPrefix(many, "7 encrypted (EFS) files were") {
		t.Errorf("wording: %q / %q", one, many)
	}
}

func TestStorageBitsAreNotSetThroughAttributes(t *testing.T) {
	// Compressed, sparse, encrypted and reparse are put back by their own
	// calls; the plain attributes survive the mask.
	if attrStorageBits&(0x1|0x2|0x4|0x20) != 0 {
		t.Fatal("the mask would drop read-only, hidden, system or archive")
	}
	for _, b := range []uint32{attrSparse, attrReparse, attrCompressed, attrEncrypted} {
		if attrStorageBits&b == 0 {
			t.Fatalf("bit %#x not masked", b)
		}
	}
}
