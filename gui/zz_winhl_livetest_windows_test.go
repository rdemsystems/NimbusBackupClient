//go:build windows && !service

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"pbscommon"
)

// Opt-in (PBS_WINHL=1, as administrator or SYSTEM, with the PBS_LIVE_
// variables): hard links, 100 ns modification times and the hidden, system
// and archive attributes through a real backup and restore, in both archive
// formats, with the app's restore. PBS_WINHL_DIR (default C:\pw-hl) holds the
// test tree and the restores, left in place for checking with fsutil hardlink
// list and attrib. Backup IDs start with pw-hl.
func TestWinHardlinksTimesAttrsLive(t *testing.T) {
	if os.Getenv("PBS_WINHL") == "" {
		t.Skip("set PBS_WINHL=1")
	}
	liveServer(t)
	base := os.Getenv("PBS_WINHL_DIR")
	if base == "" {
		base = `C:\pw-hl`
	}
	removeTree(base)
	src := filepath.Join(base, "src")
	makeHLTree(t, src)
	want := describeHL(t, src)
	for _, p := range sortedKeys(want) {
		t.Logf("source %-28s %s", p, want[p])
	}

	for _, mode := range []string{pbscommon.ChangeDetectionLegacy, pbscommon.ChangeDetectionMetadata} {
		id := fmt.Sprintf("pw-hl-%s-%d", mode, time.Now().Unix())
		bt := liveBackup(t, id, src, mode, false)
		if mode == pbscommon.ChangeDetectionMetadata {
			// A second run of the unchanged tree reuses its files.
			var rs *BackupStatus
			err := RunBackupInline(BackupOptions{
				BaseURL: e2eBaseURL, AuthID: e2eAuthID, Secret: e2eSecret, Datastore: e2eStore, CertFingerprint: e2eFP,
				BackupObjects: []string{src}, BackupID: id, BackupType: "host", Kind: "directory",
				Compression: "fastest", ChangeDetectionMode: mode, OnResult: func(s *BackupStatus) { rs = s },
			})
			if err != nil || rs == nil {
				t.Fatalf("second metadata backup: %v", err)
			}
			t.Logf("second metadata run: %d files reused (%d bytes)", rs.ReusedFiles, rs.ReusedFileBytes)
			if rs.ReusedFiles == 0 {
				t.Errorf("the second metadata run reused no file")
			}
			bt = rs.BackupTime
			time.Sleep(1100 * time.Millisecond)
		}
		for _, parallel := range []bool{false, true} {
			dest := filepath.Join(base, fmt.Sprintf("restore-%s-par%v", mode, parallel))
			liveRestore(t, RestoreOptions{BackupID: id, SnapshotTime: time.Unix(bt, 0).UTC(), DestPath: dest,
				Mode: RestoreModeAlternateAbs, ParallelExtraction: parallel, RestoreACLs: true, VerifyAfterRestore: true})
			got := describeHL(t, folderHolding(t, dest, "single.txt"))
			compareHL(t, fmt.Sprintf("%s parallel=%v", mode, parallel), want, got)
		}

		// A selection holding a further name but not the first name: that
		// name is reported as failed (the first name's folder is not part of
		// it); with the first name selected too, it is made.
		sel := filepath.Join(base, "restore-"+mode+"-selected")
		var ex []pbscommon.PXARExtractedFile
		err := RestoreSnapshotInline(RestoreOptions{
			BaseURL: e2eBaseURL, CertFingerprint: e2eFP, AuthID: e2eAuthID, Secret: e2eSecret, Datastore: e2eStore,
			BackupID: id, SnapshotTime: time.Unix(bt, 0).UTC(), DestPath: sel, Mode: RestoreModeAlternateAbs,
			RestoreACLs: true, IncludePaths: []string{"src/dir2"},
			OnExtracted: func(e []pbscommon.PXARExtractedFile) { ex = append(ex, e...) },
		})
		if err != nil {
			t.Logf("%s selective restore returned: %v", mode, err)
		}
		failed := 0
		for _, f := range ex {
			if f.Skipped && !f.Expected && strings.Contains(f.SkipReason, "hard link not made") {
				failed++
				t.Logf("%s selective: %s: %s", mode, f.Path, f.SkipReason)
			}
		}
		if failed == 0 {
			t.Errorf("%s: no hard link reported as failed for a selection without the first name", mode)
		}
		sel2 := filepath.Join(base, "restore-"+mode+"-selected2")
		liveRestore(t, RestoreOptions{BackupID: id, SnapshotTime: time.Unix(bt, 0).UTC(), DestPath: sel2,
			Mode: RestoreModeAlternateAbs, RestoreACLs: true, IncludePaths: []string{"src/dir1", "src/dir2"}})
		g := describeHL(t, folderHolding(t, sel2, "dir1"))
		if g["dir1/a.txt"] == "" || !strings.Contains(g["dir2/a-other.txt"], "links=4") {
			t.Errorf("%s: selecting both folders: %s | %s", mode, g["dir1/a.txt"], g["dir2/a-other.txt"])
		}
	}
}

// makeHLTree: two groups of hard links (one of four names across folders, one
// of two names holding a hidden file), single files with 100 ns times, files
// and folders with each attribute combination, and a read-only file.
func makeHLTree(t *testing.T, src string) {
	for _, d := range []string{"dir1", "dir2/deep", "times", "attrs", "attrs/hiddendir", "attrs/sysdir", "attrs/plain"} {
		must(t, os.MkdirAll(filepath.Join(src, filepath.FromSlash(d)), 0o755))
	}
	w := func(rel, content string) string {
		p := filepath.Join(src, filepath.FromSlash(rel))
		e2eWriteBytes(t, p, []byte(content))
		return p
	}
	a := w("dir1/a.txt", "group a: four names")
	for _, n := range []string{"dir1/a-link.txt", "dir2/a-other.txt", "dir2/deep/a-deep.txt"} {
		must(t, os.Link(a, filepath.Join(src, filepath.FromSlash(n))))
	}
	b := w("dir1/b.bin", strings.Repeat("0123456789abcdef", 70000))
	must(t, os.Link(b, filepath.Join(src, "dir2", "b2.bin")))
	setWinAttrs(t, b, windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_ARCHIVE)
	w("single.txt", "one name")
	// A file whose only other name is a name of its own folder tree is rarer;
	// this one has two names in the same folder.
	c := w("dir1/c.txt", "group c")
	must(t, os.Link(c, filepath.Join(src, "dir1", "c2.txt")))

	for i, ns := range []int{123456700, 987654300, 500000000, 100, 9999900} {
		p := w(fmt.Sprintf("times/t%d.txt", i), fmt.Sprintf("time %d", i))
		mt := time.Unix(1700000000+int64(i)*86400, int64(ns))
		must(t, os.Chtimes(p, mt, mt))
	}
	flagsets := map[string]uint32{
		"hidden.txt":    windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_ARCHIVE,
		"system.txt":    windows.FILE_ATTRIBUTE_SYSTEM | windows.FILE_ATTRIBUTE_ARCHIVE,
		"hs.txt":        windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_SYSTEM,
		"noarchive.txt": windows.FILE_ATTRIBUTE_NORMAL,
		"readonly.txt":  windows.FILE_ATTRIBUTE_READONLY | windows.FILE_ATTRIBUTE_ARCHIVE,
		"all.txt":       windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_SYSTEM | windows.FILE_ATTRIBUTE_ARCHIVE | windows.FILE_ATTRIBUTE_READONLY,
	}
	for n, a := range flagsets {
		setWinAttrs(t, w("attrs/"+n, n), a)
	}
	setWinAttrs(t, filepath.Join(src, "attrs", "hiddendir"), windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_DIRECTORY)
	setWinAttrs(t, filepath.Join(src, "attrs", "sysdir"), windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM|windows.FILE_ATTRIBUTE_DIRECTORY)
	w("attrs/hiddendir/inside.txt", "in a hidden folder")
	// Folder times last: writing into a folder changes its time.
	for _, d := range []string{"times", "attrs/plain"} {
		mt := time.Unix(1690000000, 246813500)
		must(t, os.Chtimes(filepath.Join(src, filepath.FromSlash(d)), mt, mt))
	}
}

func setWinAttrs(t *testing.T, p string, a uint32) {
	t.Helper()
	w, err := windows.UTF16PtrFromString(p)
	must(t, err)
	must(t, windows.SetFileAttributes(w, a))
}

// hlInfo is a file's volume, index and link count.
func hlInfo(p string) (vol, idx uint64, links uint32, attrs uint32, err error) {
	w, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return
	}
	h, err := windows.CreateFile(w, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	var fi windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(h, &fi); err != nil {
		return
	}
	return uint64(fi.VolumeSerialNumber), uint64(fi.FileIndexHigh)<<32 | uint64(fi.FileIndexLow), fi.NumberOfLinks, fi.FileAttributes, nil
}

// describeHL describes every file and folder under root by relative path: the
// size, the modification time to 100 ns, the hidden, system, archive and
// read-only attributes (folders: hidden and system), the link count and the
// group the file shares names with (the sorted names of the group).
func describeHL(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	groups := map[string][]string{}
	type item struct{ rel, key string }
	var files []item
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || p == root {
			return nil
		}
		rel := filepath.ToSlash(strings.TrimPrefix(p, root+`\`))
		vol, idx, links, attrs, err := hlInfo(p)
		if err != nil {
			out[rel] = "unreadable: " + err.Error()
			return nil
		}
		mask := uint32(windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_SYSTEM | windows.FILE_ATTRIBUTE_ARCHIVE | windows.FILE_ATTRIBUTE_READONLY)
		if info.IsDir() {
			mask = windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_SYSTEM
		}
		s := fmt.Sprintf("time=%d attrs=%s", info.ModTime().UnixNano(), attrNames(attrs&mask))
		if !info.IsDir() {
			s += fmt.Sprintf(" size=%d links=%d", info.Size(), links)
			if links > 1 {
				k := fmt.Sprintf("%d:%d", vol, idx)
				groups[k] = append(groups[k], rel)
				files = append(files, item{rel, k})
			}
		}
		out[rel] = s
		return nil
	})
	for _, it := range files {
		g := append([]string(nil), groups[it.key]...)
		sort.Strings(g)
		out[it.rel] += " group=" + strings.Join(g, "+")
	}
	return out
}

func attrNames(a uint32) string {
	var n []string
	for _, x := range []struct {
		bit  uint32
		name string
	}{{windows.FILE_ATTRIBUTE_READONLY, "R"}, {windows.FILE_ATTRIBUTE_HIDDEN, "H"}, {windows.FILE_ATTRIBUTE_SYSTEM, "S"}, {windows.FILE_ATTRIBUTE_ARCHIVE, "A"}} {
		if a&x.bit != 0 {
			n = append(n, x.name)
		}
	}
	return strings.Join(n, "")
}

// compareHL reports every difference between the source and a restore. Folder
// times are compared too: the restore sets them last.
func compareHL(t *testing.T, label string, want, got map[string]string) {
	t.Helper()
	bad := 0
	for p, w := range want {
		g, ok := got[p]
		switch {
		case !ok:
			t.Errorf("%s: %s missing (source: %s)", label, p, w)
			bad++
		case g != w:
			t.Errorf("%s: %s\n   source  %s\n   restore %s", label, p, w, g)
			bad++
		}
	}
	for p := range got {
		if _, ok := want[p]; !ok {
			t.Errorf("%s: %s is not in the source", label, p)
			bad++
		}
	}
	t.Logf("%s: %d paths compared, %d differences", label, len(want), bad)
}
