//go:build windows && !service

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"pbscommon"
)

// Opt-in (PBS_WINLINKS=1, as administrator or SYSTEM, with the PBS_LIVE_
// variables): Windows symbolic links and junctions through a real backup and
// restore. PBS_WINLINKS_DIR (default C:\pw-links) holds the test tree, left
// in place with the restores for checking with dir /AL /S, fsutil, icacls
// and attrib; PBS_WINLINKS_PROFILE names a real profile folder to back up
// and restore too (C:\Users\Default has Windows' own junctions). Backup IDs
// start with pw-.
func TestWinLinksLive(t *testing.T) {
	if os.Getenv("PBS_WINLINKS") == "" {
		t.Skip("set PBS_WINLINKS=1")
	}
	liveServer(t)
	base := os.Getenv("PBS_WINLINKS_DIR")
	if base == "" {
		base = `C:\pw-links`
	}
	removeTree(base)
	src := filepath.Join(base, "src")
	makeLiveLinkTree(t, base, src)
	want := linksUnder(t, src)
	t.Logf("source: %d links", len(want))
	for _, p := range sortedKeys(want) {
		t.Logf("  %s: %s", p, want[p])
	}

	for _, mode := range []string{pbscommon.ChangeDetectionLegacy, pbscommon.ChangeDetectionMetadata} {
		id := fmt.Sprintf("pw-links-%s-%d", mode, time.Now().Unix())
		t.Logf("backup id %s", id)
		bt := liveBackup(t, id, src, mode, true)
		for _, parallel := range []bool{false, true} {
			dest := filepath.Join(base, fmt.Sprintf("restore-%s-par%v", mode, parallel))
			liveRestore(t, RestoreOptions{BackupID: id, SnapshotTime: time.Unix(bt, 0).UTC(), DestPath: dest,
				Mode: RestoreModeAlternateAbs, ParallelExtraction: parallel, RestoreACLs: true, VerifyAfterRestore: true})
			compareLinks(t, fmt.Sprintf("%s parallel=%v", mode, parallel), want, linksUnder(t, folderHolding(t, dest, "keep.txt")))
		}

		// Selective: a folder holding a link, and a link chosen by itself.
		sel := filepath.Join(base, "restore-"+mode+"-selected")
		liveRestore(t, RestoreOptions{BackupID: id, SnapshotTime: time.Unix(bt, 0).UTC(), DestPath: sel,
			Mode: RestoreModeAlternateAbs, RestoreACLs: true, IncludePaths: []string{"src/sub", "src/junction"}})
		got := linksUnder(t, folderHolding(t, sel, "junction"))
		if len(got) != 2 || got["junction"] == "" || got["sub/file link rel.txt"] == "" {
			t.Errorf("%s selective restore: links %v, want junction and sub/file link rel.txt", mode, sortedKeys(got))
		}

		if mode == pbscommon.ChangeDetectionMetadata {
			// Metadata change detection notices a changed link target.
			dl := filepath.Join(src, "dir link")
			must(t, os.Remove(dl))
			mklink(t, "/D", dl, filepath.Join(base, "target2"))
			bt2 := liveBackup(t, id, src, mode, true)
			d2 := filepath.Join(base, "restore-metadata-changed")
			liveRestore(t, RestoreOptions{BackupID: id, SnapshotTime: time.Unix(bt2, 0).UTC(), DestPath: d2,
				Mode: RestoreModeAlternateAbs, RestoreACLs: true, IncludePaths: []string{"src/dir link"}})
			lm, _, err := pbscommon.ReadWindowsLink(filepath.Join(folderHolding(t, d2, "dir link"), "dir link"))
			if err != nil || lm.Print != filepath.Join(base, "target2") {
				t.Errorf("metadata run did not record the new target: %+v %v", lm, err)
			} else {
				t.Logf("metadata run recorded the new target %s", lm.Print)
			}
			want = linksUnder(t, src)

			// In place: links taken away are made again, the others replaced.
			for _, p := range []string{"junction", "sub/file link rel.txt", "My Music"} {
				must(t, os.Remove(filepath.Join(src, filepath.FromSlash(p))))
			}
			liveRestore(t, RestoreOptions{BackupID: id, SnapshotTime: time.Unix(bt2, 0).UTC(),
				Mode: RestoreModeOriginal, RestoreACLs: true})
			compareLinks(t, "original place", want, linksUnder(t, src))
			undeleteRollbackLinks(t, id, src, base)
		}
	}

	if prof := os.Getenv("PBS_WINLINKS_PROFILE"); prof != "" {
		wantP := linksUnder(t, prof)
		t.Logf("profile %s: %d links", prof, len(wantP))
		id := fmt.Sprintf("pw-links-profile-%d", time.Now().Unix())
		bt := liveBackup(t, id, prof, pbscommon.ChangeDetectionMetadata, false)
		dest := filepath.Join(base, "restore-profile")
		liveRestore(t, RestoreOptions{BackupID: id, SnapshotTime: time.Unix(bt, 0).UTC(), DestPath: dest,
			Mode: RestoreModeAlternateAbs, RestoreACLs: true})
		compareLinks(t, "profile", wantP, linksUnder(t, folderHolding(t, dest, "NTUSER.DAT")))
	}
}

// Opt-in (PBS_WINLINKS_LINUXID = the backup ID of a folder snapshot the
// official client made on Linux holding rel-file -> data.txt, rel-dir -> dir
// and abs -> /etc/hostname): restored on Windows, the relative links are made
// as a file and a folder link, the absolute one is left out with a reason,
// and the restore succeeds.
func TestLinuxLinksOnWindowsLive(t *testing.T) {
	id := os.Getenv("PBS_WINLINKS_LINUXID")
	if id == "" {
		t.Skip("set PBS_WINLINKS_LINUXID")
	}
	liveServer(t)
	snaps, err := ListSnapshotsInline(e2eBaseURL, e2eAuthID, e2eSecret, "", "", e2eStore, "", e2eFP, id)
	if err != nil {
		t.Fatal(err)
	}
	var newest time.Time
	for _, s := range snaps {
		if s.BackupID == id && s.BackupTime.After(newest) {
			newest = s.BackupTime
		}
	}
	if newest.IsZero() {
		t.Fatalf("no snapshot for %s", id)
	}
	dest := `C:\pw-links\from-linux`
	removeTree(dest)
	var ex []pbscommon.PXARExtractedFile
	err = RestoreSnapshotInline(RestoreOptions{
		BaseURL: e2eBaseURL, CertFingerprint: e2eFP, AuthID: e2eAuthID, Secret: e2eSecret, Datastore: e2eStore,
		BackupID: id, SnapshotTime: newest, DestPath: dest, Mode: RestoreModeAlternateAbs, RestoreACLs: true,
		AllowCrossHost: true,
		OnExtracted:    func(e []pbscommon.PXARExtractedFile) { ex = append(ex, e...) },
	})
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	absSkipped := false
	for _, f := range ex {
		if f.Skipped {
			t.Logf("left out (expected %v): %s: %s", f.Expected, f.Path, f.SkipReason())
			if strings.HasSuffix(f.Path, `\abs`) && f.Expected {
				absSkipped = true
			}
		}
	}
	if !absSkipped {
		t.Errorf("the link to /etc/hostname was not left out with a reason")
	}
	root := folderHolding(t, dest, "data.txt")
	got := linksUnder(t, root)
	for _, p := range sortedKeys(got) {
		t.Logf("link %s: %s", p, got[p])
	}
	if !strings.HasPrefix(got["rel-file"], "file rel=true") || !strings.HasPrefix(got["rel-dir"], "dir rel=true") {
		t.Errorf("relative links not made as a file and a folder link: %v", got)
	}
	if b, err := os.ReadFile(filepath.Join(root, "rel-file")); err != nil || len(b) == 0 {
		t.Errorf("rel-file does not reach data.txt: %v", err)
	}
	if _, err := os.ReadDir(filepath.Join(root, "rel-dir")); err != nil {
		t.Errorf("rel-dir does not reach dir: %v", err)
	}
}

// undeleteRollbackLinks: Undelete finds deleted links and puts them back;
// an exact Roll back sets a link added since aside, and Undo returns it.
func undeleteRollbackLinks(t *testing.T, id, src, base string) {
	job := ScheduledJob{ID: "pw-links", Name: "pw links", BackupDirs: []string{src}, BackupID: id, BackupType: "directory"}
	cfg := &Config{BaseURL: e2eBaseURL, AuthID: e2eAuthID, Secret: e2eSecret, Datastore: e2eStore, CertFingerprint: e2eFP}
	deployTestDir(t)
	jobsPath, err := getScheduledJobsPath()
	must(t, err)
	jobsJSON, _ := json.Marshal([]ScheduledJob{job})
	must(t, os.WriteFile(jobsPath, jobsJSON, 0o600))
	want := linksUnder(t, src)
	a := &App{}
	snaps, err := listSetSnapshots(cfg, job)
	if err != nil || len(snaps) == 0 {
		t.Fatalf("set snapshots: %v %v", snaps, err)
	}
	gone := []string{"junction", "file link abs.txt", "hidden system link"}
	for _, p := range gone {
		must(t, os.Remove(filepath.Join(src, filepath.FromSlash(p))))
	}
	scan, err := a.scanUndelete(cfg, job, snaps[:1], nil)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	bySnap := map[int64]map[string][]string{}
	for _, f := range scan.Files {
		found = append(found, f.Path)
		if bySnap[f.SnapshotUnix] == nil {
			bySnap[f.SnapshotUnix] = map[string][]string{}
		}
		bySnap[f.SnapshotUnix][f.Archive] = append(bySnap[f.SnapshotUnix][f.Archive], f.Path)
	}
	sort.Strings(found)
	if strings.Join(found, ",") != "file link abs.txt,hidden system link,junction" {
		t.Errorf("undelete scan found %v, want the three deleted links", found)
	}
	runRestores(t, "undelete links", undeleteRuns(cfg, job, bySnap, []int64{snaps[0].Unix}, "", true, false))
	compareLinks(t, "undelete", want, linksUnder(t, src))

	// A link added since the snapshot: an exact roll back sets it aside.
	added := filepath.Join(src, "added junction")
	mklink(t, "/J", added, filepath.Join(base, "target"))
	oldRoot := rollbackSafetyRoot
	rollbackSafetyRoot = func(string) string { return filepath.Join(base, pbscommon.RollbackSafetyFolder) }
	defer func() { rollbackSafetyRoot = oldRoot }()
	plan, err := a.planRollbackFor(cfg, job, snaps[0].Unix, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("roll back preview: unchanged %d, missing %d, changed %d, new %d", plan.preview.Unchanged, plan.preview.MissingCount, plan.preview.ChangedCount, plan.preview.NewCount)
	if plan.preview.NewCount != 1 || plan.preview.MissingCount != 0 || plan.preview.ChangedCount != 0 {
		t.Errorf("roll back preview: want only the added junction as new")
	}
	m, mp, runs, err := a.applyRollbackMoves(context.Background(), plan, rollbackExact, false, func(float64, string) {}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	runRestores(t, "roll back", runs)
	m.Status = "done"
	must(t, writeRollbackManifest(mp, m))
	if _, err := os.Lstat(added); err == nil {
		t.Errorf("roll back left the added junction in place")
	}
	compareLinks(t, "roll back", want, linksUnder(t, src))
	if _, err := a.UndoRollback(mp); err != nil {
		t.Fatal(err)
	}
	if lm, _, err := pbscommon.ReadWindowsLink(added); err != nil || lm.Kind != pbscommon.LinkKindJunction {
		t.Errorf("undo did not put the added junction back: %+v %v", lm, err)
	}
	must(t, os.Remove(added))
}

func liveBackup(t *testing.T, id, src, mode string, vss bool) int64 {
	t.Helper()
	var rs *BackupStatus
	err := RunBackupInline(BackupOptions{
		BaseURL: e2eBaseURL, AuthID: e2eAuthID, Secret: e2eSecret, Datastore: e2eStore, CertFingerprint: e2eFP,
		BackupObjects: []string{src}, BackupID: id, BackupType: "host", Kind: "directory",
		Compression: "fastest", UseVSS: vss, ChangeDetectionMode: mode,
		OnResult: func(s *BackupStatus) { rs = s },
	})
	if err != nil || rs == nil {
		t.Fatalf("backup %s: %v %+v", id, err, rs)
	}
	t.Logf("backup %s (%s): outcome %s, read errors %d, message %s", id, mode, rs.Outcome, len(rs.SkippedReadError), rs.Message)
	for _, s := range rs.SkippedReadError {
		t.Logf("  read error: %+v", s)
	}
	if !rs.Success() && src != "" && strings.HasSuffix(src, "src") {
		t.Errorf("backup %s of the test tree did not succeed", id)
	}
	time.Sleep(1100 * time.Millisecond)
	return rs.BackupTime
}

func liveRestore(t *testing.T, o RestoreOptions) {
	t.Helper()
	o.BaseURL, o.AuthID, o.Secret, o.Datastore, o.CertFingerprint = e2eBaseURL, e2eAuthID, e2eSecret, e2eStore, e2eFP
	var extracted []pbscommon.PXARExtractedFile
	o.OnExtracted = func(e []pbscommon.PXARExtractedFile) { extracted = append(extracted, e...) }
	if err := RestoreSnapshotInline(o); err != nil {
		t.Errorf("restore to %q (%s): %v", o.DestPath, o.Mode, err)
	}
	for _, f := range extracted {
		if f.Skipped && !f.Expected {
			t.Errorf("restore skipped %s: %s", f.Path, f.SkipReason())
		}
	}
}

// makeLiveLinkTree makes every kind of link the brief names under src.
func makeLiveLinkTree(t *testing.T, base, src string) {
	target := filepath.Join(base, "target")
	for _, d := range []string{target, filepath.Join(base, "target2"), filepath.Join(src, "sub", "deeper")} {
		must(t, os.MkdirAll(d, 0o755))
	}
	e2eWriteBytes(t, filepath.Join(target, "t.txt"), []byte("target file"))
	e2eWriteBytes(t, filepath.Join(src, "keep.txt"), []byte("kept"))
	e2eWriteBytes(t, filepath.Join(src, "sub", "deeper", "d.txt"), []byte("deep"))
	mklink(t, "/J", filepath.Join(src, "junction"), target)
	mklink(t, "/J", filepath.Join(src, "My Music"), target)
	mklink(t, "/D", filepath.Join(src, "dir link"), target)
	mklink(t, "/D", filepath.Join(src, "dir link rel"), `sub\deeper`)
	mklink(t, "", filepath.Join(src, "file link abs.txt"), filepath.Join(target, "t.txt"))
	mklink(t, "", filepath.Join(src, "sub", "file link rel.txt"), `..\keep.txt`)
	mklink(t, "", filepath.Join(src, "dangling.txt"), `nowhere\gone.txt`)
	mklink(t, "", filepath.Join(src, "hidden system link"), `keep.txt`)
	other := otherVolume()
	mklink(t, "/D", filepath.Join(src, "other volume"), other)
	mklink(t, "/J", filepath.Join(src, "junction other volume"), other)
	// As Windows makes Documents\My Music: everyone denied listing it, hidden
	// and system. And a link with an access list of its own.
	run(t, "icacls", filepath.Join(src, "My Music"), "/deny", "*S-1-1-0:(RD)", "/L")
	run(t, "attrib", "+H", "+S", filepath.Join(src, "My Music"), "/L")
	run(t, "attrib", "+H", "+S", filepath.Join(src, "hidden system link"), "/L")
	run(t, "icacls", filepath.Join(src, "file link abs.txt"), "/inheritance:r", "/grant:r", "*S-1-5-32-544:(F)", "*S-1-5-18:(F)", "/L")
	run(t, "icacls", filepath.Join(src, "junction"), "/deny", "*S-1-5-32-545:(WD)", "/L")
}

// otherVolume is a folder on another drive than C: (G:\pw-links-target on
// the test VMs), or a drive that does not exist when there is none.
func otherVolume() string {
	for _, d := range []string{`G:\`, `D:\`, `E:\`, `F:\`} {
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			p := filepath.Join(d, "pw-links-target")
			if os.MkdirAll(p, 0o755) == nil {
				return p
			}
		}
	}
	return `Z:\pw-links-target`
}

func mklink(t *testing.T, flag, link, target string) {
	t.Helper()
	args := []string{"/c", "mklink"}
	if flag != "" {
		args = append(args, flag)
	}
	run(t, "cmd", append(args, link, target)...)
}

func run(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v: %s", name, args, err, out)
	}
}

// removeTree removes a test tree left by an earlier run, links and all,
// without following any link.
func removeTree(root string) {
	if _, err := os.Lstat(root); err != nil {
		return // icacls /T on a missing path ran for minutes on Windows 11
	}
	_ = exec.Command("icacls", root, "/reset", "/T", "/C", "/L", "/Q").Run()
	_ = exec.Command("attrib", "-H", "-S", "-R", filepath.Join(root, "*"), "/S", "/D", "/L").Run()
	_ = os.RemoveAll(root)
}

// linksUnder describes every link under root (never followed) by relative
// path: kind, names, relative flag, attributes and the explicit entries of
// its own access list.
func linksUnder(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	var walk func(dir, rel string)
	walk = func(dir, rel string) {
		items, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, it := range items {
			p := filepath.Join(dir, it.Name())
			r := it.Name()
			if rel != "" {
				r = rel + "/" + r
			}
			info, err := os.Lstat(p)
			if err != nil {
				continue
			}
			if pbscommon.IsLinkEntry(p, info) {
				lm, _, err := pbscommon.ReadWindowsLink(p)
				if err != nil {
					out[r] = "unreadable: " + err.Error()
					continue
				}
				out[r] = fmt.Sprintf("%s rel=%v sub=%q print=%q attrs=%s acl=%s", lm.Kind, lm.Relative, lm.Sub, lm.Print, attrLetters(p), explicitACL(p))
				continue
			}
			if it.IsDir() && !strings.EqualFold(it.Name(), pbscommon.RollbackSafetyFolder) {
				walk(p, r)
			}
		}
	}
	walk(root, "")
	return out
}

func attrLetters(p string) string {
	h, err := pbscommon.OpenLinkHandle(p, windows.FILE_READ_ATTRIBUTES)
	if err != nil {
		return "?"
	}
	defer windows.CloseHandle(h)
	var bi windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &bi) != nil {
		return "?"
	}
	s := ""
	for _, a := range []struct {
		bit uint32
		c   string
	}{{windows.FILE_ATTRIBUTE_READONLY, "R"}, {windows.FILE_ATTRIBUTE_HIDDEN, "H"}, {windows.FILE_ATTRIBUTE_SYSTEM, "S"}, {windows.FILE_ATTRIBUTE_NOT_CONTENT_INDEXED, "I"}} {
		if bi.FileAttributes&a.bit != 0 {
			s += a.c
		}
	}
	return s
}

func explicitACL(p string) string {
	h, err := pbscommon.OpenLinkHandle(p, windows.READ_CONTROL)
	if err != nil {
		return "?"
	}
	defer windows.CloseHandle(h)
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return "?"
	}
	s := sd.String()
	prot := strings.Contains(s, "D:P")
	var keep []string
	for _, ace := range strings.Split(s, "(")[1:] {
		if !strings.Contains(ace, "ID;") {
			keep = append(keep, "("+ace)
		}
	}
	return fmt.Sprintf("protected=%v %s", prot, strings.Join(keep, ""))
}

func compareLinks(t *testing.T, label string, want, got map[string]string) {
	t.Helper()
	bad := 0
	for _, p := range sortedKeys(want) {
		if got[p] != want[p] {
			t.Errorf("%s: %s\n  got  %s\n  want %s", label, p, got[p], want[p])
			bad++
		}
	}
	for p := range got {
		if _, ok := want[p]; !ok {
			t.Errorf("%s: extra link %s", label, p)
			bad++
		}
	}
	t.Logf("%s: %d links compared, %d differ", label, len(want), bad)
}

// folderHolding finds, under dest, the first folder (breadth first, links
// never followed) that holds an entry called name.
func folderHolding(t *testing.T, dest, name string) string {
	t.Helper()
	queue := []string{dest}
	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]
		items, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		for _, it := range items {
			if strings.EqualFold(it.Name(), name) {
				return d
			}
		}
		for _, it := range items {
			p := filepath.Join(d, it.Name())
			if info, err := os.Lstat(p); err == nil && it.IsDir() && !pbscommon.IsLinkEntry(p, info) {
				queue = append(queue, p)
			}
		}
	}
	t.Fatalf("no folder holding %s under %s", name, dest)
	return ""
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
