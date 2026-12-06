package pbscommon

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func sha256Of(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}

// The last pass lists the folders deepest first, leaves out those that keep
// their own time, and takes the creation and access times from the side-car
// only when they are to be put back.
func TestFolderTimeJobs(t *testing.T) {
	files := []PXARExtractedFile{
		{Path: "/r", ArchivePath: ArchiveTopPath, IsDir: true, ModTime: 100, ModTimeSet: true},
		{Path: "/r/a", ArchivePath: "a", IsDir: true, ModTime: 200, ModNanos: 5, ModTimeSet: true},
		{Path: "/r/a/b", ArchivePath: "a/b", IsDir: true, ModTime: 300, ModTimeSet: true},
		{Path: "/r/keep", ArchivePath: "keep", IsDir: true, ModTime: 400, ModTimeSet: true, KeepOwnTime: true},
		{Path: "/r/file", ArchivePath: "file", ModTime: 500, ModTimeSet: true},
		{Path: "/r/skipped", ArchivePath: "skipped", IsDir: true, ModTime: 600, ModTimeSet: true, Skipped: true},
		{Path: "/r/notime", ArchivePath: "notime", IsDir: true},
	}
	meta := &BackupFileMeta{Entries: []FileMetaEntry{
		{Path: "a", IsDir: true, Created: 11, Accessed: 12},
		{Path: ".", IsDir: true, Created: 21, Accessed: 22},
	}}

	got := folderTimeJobs(files, meta, FileMetaApplyOptions{Created: true})
	if len(got) != 3 {
		t.Fatalf("%d jobs, want 3 (a/b, a, the top folder): %+v", len(got), got)
	}
	if got[0].path != "/r/a/b" || got[1].path != "/r/a" || got[2].path != "/r" {
		t.Errorf("order %s, %s, %s: want deepest first", got[0].path, got[1].path, got[2].path)
	}
	if got[1].created != 11 || got[1].accessed != 12 || got[2].created != 21 || got[2].accessed != 22 {
		t.Errorf("creation and access times not taken from the side-car: %+v", got)
	}
	if !got[1].mod.Equal(time.Unix(200, 5)) {
		t.Errorf("modification time %v, want 200s 5ns", got[1].mod)
	}

	// Without Created only the modification time is put back.
	for _, j := range folderTimeJobs(files, meta, FileMetaApplyOptions{}) {
		if j.created != 0 || j.accessed != 0 {
			t.Errorf("%s: creation or access time set without Created", j.path)
		}
	}
	// Times not asked for: nothing to do.
	if got := folderTimeJobs(files, meta, FileMetaApplyOptions{Created: true, KeepNewTimes: true}); len(got) != 0 {
		t.Errorf("%d jobs with KeepNewTimes, want none", len(got))
	}
	// No side-car: still the modification time.
	if got := folderTimeJobs(files, nil, FileMetaApplyOptions{Created: true}); len(got) != 3 || got[1].created != 0 {
		t.Errorf("without a side-car: %+v", got)
	}
}

// The top folder of an in-place restore (already there, may be overwritten)
// comes back as a times-only entry; one that keeps its time, or that the
// restore made, is as before.
func TestTopFolderExistingOverwritten(t *testing.T) {
	for _, parallel := range []bool{false, true} {
		for _, overwrite := range []bool{false, true} {
			top := filepath.Join(t.TempDir(), "top")
			if err := os.Mkdir(top, 0o755); err != nil {
				t.Fatal(err)
			}
			rewriter := func(p string) string { return filepath.Join(top, filepath.FromSlash(p)) }
			pr := NewPXARReader(standardPXAR(t))
			var files []PXARExtractedFile
			var err error
			if parallel {
				files, err = pr.ExtractWithRewriterParallel(rewriter, nil, overwrite, 4)
			} else {
				files, err = pr.ExtractWithRewriter(rewriter, nil, overwrite)
			}
			if err != nil {
				t.Fatal(err)
			}
			var tops []PXARExtractedFile
			for _, f := range files {
				if f.ArchivePath == ArchiveTopPath {
					tops = append(tops, f)
				}
			}
			if !overwrite || runtime.GOOS != "windows" {
				// Left as it is (on Windows only an overwriting restore puts its times back).
				if len(tops) != 0 {
					t.Errorf("parallel=%v overwrite=%v: top folder listed", parallel, overwrite)
				}
				continue
			}
			if len(tops) != 1 {
				t.Fatalf("parallel=%v: %d top folders listed with overwrite, want 1", parallel, len(tops))
			}
			f := tops[0]
			if !f.TimesOnly || !f.Existed || f.KeepOwnTime || !f.FixedPerms || f.Path != top || !f.IsDir {
				t.Errorf("parallel=%v: top folder %+v, want a times-only entry for %s", parallel, f, top)
			}
			if f.Meta != nil {
				t.Errorf("parallel=%v: a times-only top folder carries recorded details", parallel)
			}
		}
	}
}

// A times-only folder is given no permissions, owner or side-car details, but
// its times go back with the others.
func TestTimesOnlyFolderLeftAlone(t *testing.T) {
	dir := t.TempDir()
	f := PXARExtractedFile{Path: dir, ArchivePath: ArchiveTopPath, IsDir: true, Existed: true, TimesOnly: true, FixedPerms: true,
		Mode: 0o700, RawMode: 0o40700, ModTime: 1000000000, ModTimeSet: true}
	meta := &BackupFileMeta{Entries: []FileMetaEntry{{Path: ArchiveTopPath, IsDir: true, Attrs: 0x10}}}
	if items := FileMetaItems(meta, []PXARExtractedFile{f}); len(items) != 0 {
		t.Errorf("%d side-car items for a times-only folder, want none", len(items))
	}
	if notes := FinishDirs([]PXARExtractedFile{f}, true); len(notes) != 0 {
		t.Errorf("notes %v from FinishDirs", notes)
	}
	if n, _ := ApplyDirTimes([]PXARExtractedFile{f}); n != 1 {
		t.Errorf("ApplyDirTimes applied %d, want 1", n)
	}
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if fi.ModTime().Unix() != 1000000000 {
		t.Errorf("modification time %v, want 1000000000", fi.ModTime().Unix())
	}
}

// An encrypted file whose raw form cannot be read here is not a failure: it is
// counted once, and the note says so. Plain files are compared as before.
func TestVerifyRestoredEFSNotCompared(t *testing.T) {
	dir := t.TempDir()
	ok := filepath.Join(dir, "ok.txt")
	if err := os.WriteFile(ok, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	enc := filepath.Join(dir, "enc.bin")
	if err := os.WriteFile(enc, []byte("not really encrypted"), 0o644); err != nil {
		t.Fatal(err)
	}
	files := []PXARExtractedFile{
		{Path: ok, Size: 5, SHA256: sha256Of("hello")},
		{Path: enc, Size: 999, SHA256: sha256Of("raw export"), EFS: EFSRestored},
	}
	if _, err := os.Stat(enc); err != nil {
		t.Fatal(err)
	}
	rep, err := VerifyRestored(context.Background(), files, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Verified != 1 || len(rep.Failures) != 0 {
		t.Errorf("verified %d, failures %v: want 1 and none", rep.Verified, rep.Failures)
	}
	if rep.EFSNotCompared != 1 || rep.Note() == "" {
		t.Errorf("EFSNotCompared %d, note %q", rep.EFSNotCompared, rep.Note())
	}
	if (VerifyReport{}).Note() != "" {
		t.Error("a note for a restore without encrypted files")
	}
}
