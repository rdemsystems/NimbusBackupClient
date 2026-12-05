//go:build windows

package main

import (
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

// Opt-in (PBS_WINMETA=1) live test of the NTFS details a Windows backup keeps
// (large alternate data streams, audit lists, short names, case-sensitive
// folders, object IDs, pinned files, encrypted folders, last access times), on
// a folder the setup script made:
//
//	PBS_META_SRC   the prepared folder (holds meta-marker.txt)
//	PBS_META_DEST  an empty folder for the restores
//	PBS_META_CLI   the salvanza-cli.exe that restores "with the command line"
//	PBS_META_TAG   names the backup group (win-meta-<tag>-<mode>-<time>)
//
// It lists every detail of every item (pbscommon.WindowsDetails) before the
// backup, backs the folder up (classic, and metadata change detection twice),
// restores through the app's code, with the command line to another folder and
// in place over a damaged copy, and lists each restore the same way. The
// result is one line per element: items compared and how many differ.
func TestWinMetaLive(t *testing.T) {
	if os.Getenv("PBS_WINMETA") == "" {
		t.Skip("set PBS_WINMETA=1")
	}
	liveServer(t)
	src := os.Getenv("PBS_META_SRC")
	dest := os.Getenv("PBS_META_DEST")
	cli := os.Getenv("PBS_META_CLI")
	tag := os.Getenv("PBS_META_TAG")
	if src == "" || dest == "" || tag == "" {
		t.Skip("set PBS_META_SRC, PBS_META_DEST and PBS_META_TAG")
	}
	os.RemoveAll(dest)
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}

	listing := func(root string) map[string]map[string]string {
		m := map[string]map[string]string{}
		filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
			if err != nil {
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			m[filepath.ToSlash(rel)] = pbscommon.WindowsDetails(p)
			return nil
		})
		return m
	}
	want := listing(src)
	t.Logf("source: %d items listed", len(want))

	stamp := time.Now().Unix()
	backup := func(mode string) (*BackupStatus, string) {
		id := fmt.Sprintf("win-meta-%s-%s-%d", tag, mode, stamp)
		var rs *BackupStatus
		err := RunBackupInline(BackupOptions{
			BaseURL: e2eBaseURL, AuthID: e2eAuthID, Secret: e2eSecret, Datastore: e2eStore, CertFingerprint: e2eFP,
			BackupObjects: []string{src}, BackupID: id, BackupType: "host", Kind: "directory",
			Compression: "fastest", ChangeDetectionMode: mode, UseVSS: os.Getenv("PBS_META_VSS") != "",
			OnResult: func(s *BackupStatus) { rs = s },
		})
		if err != nil || rs == nil || !rs.Success() {
			t.Fatalf("%s backup: %v %+v", mode, err, rs)
		}
		if len(rs.SkippedReadError) != 0 {
			t.Errorf("%s backup: files not read: %+v", mode, rs.SkippedReadError)
		}
		t.Logf("%s backup %s: outcome=%s", mode, id, rs.Outcome)
		time.Sleep(1100 * time.Millisecond)
		return rs, id
	}
	legacy, legacyID := backup("legacy")
	backup("metadata")
	meta2, metaID2 := backup("metadata")

	guiRestore := func(label, id string, snap int64) string {
		out := filepath.Join(dest, label)
		if err := os.MkdirAll(out, 0o755); err != nil {
			t.Fatal(err)
		}
		err := RestoreSnapshotInline(RestoreOptions{
			BaseURL: e2eBaseURL, AuthID: e2eAuthID, Secret: e2eSecret, Datastore: e2eStore, CertFingerprint: e2eFP,
			BackupID: id, SnapshotTime: time.Unix(snap, 0).UTC(), DestPath: out,
			Mode: RestoreModeAlternateAbs, Overwrite: true, RestoreACLs: true,
		})
		if err != nil {
			t.Errorf("%s: restore: %v", label, err)
		}
		return rootWithMarker(out)
	}
	cliRestore := func(label, id string, snap int64, target string, extra ...string) {
		if cli == "" {
			t.Log("PBS_META_CLI not set: command line restore skipped")
			return
		}
		args := []string{"restore", "-baseurl", e2eBaseURL, "-datastore", e2eStore, "-authid", e2eAuthID, "-certfingerprint", e2eFP}
		args = append(args, extra...)
		args = append(args, "host/"+id+"/"+time.Unix(snap, 0).UTC().Format("2006-01-02T15:04:05Z"), archiveNameFor(src), target)
		cmd := exec.Command(cli, args...)
		cmd.Env = append(os.Environ(), "PBS_PASSWORD="+e2eSecret)
		out, err := cmd.CombinedOutput()
		t.Logf("%s: salvanza-cli restore: err=%v\n%s", label, err, strings.TrimSpace(string(out)))
		if err != nil {
			t.Errorf("%s: command line restore failed: %v", label, err)
		}
	}

	// compare lists a restore and checks it against the source listing.
	// elsewhere: the copy sits in another folder, so the inherited entries of
	// its access list come from that folder (the whole descriptor is compared
	// only in place; elsewhere the owner and the audit list are). noAtime: the
	// snapshot was made after another backup had read the files, which moves
	// their access time (updates are on), so it recorded the later time.
	compare := func(label, root string, elsewhere, noAtime bool) {
		t.Helper()
		got := listing(root)
		type tally struct {
			n, bad int
			first  string
		}
		tallies := map[string]*tally{}
		for rel, w := range want {
			g, ok := got[rel]
			if !ok {
				tl := tallies["present"]
				if tl == nil {
					tl = &tally{}
					tallies["present"] = tl
				}
				tl.n++
				tl.bad++
				if tl.first == "" {
					tl.first = rel + " missing"
				}
				continue
			}
			for k, wv := range w {
				if k == "atime" && (noAtime || !strings.HasPrefix(rel, "times/")) {
					// Windows moves a file's or folder's access time when it is
					// read or listed (updates are on here), by the backup and
					// by this check itself: only the files nothing reads count.
					continue
				}
				if k == "sddl" && elsewhere {
					continue // owner and sacl are compared instead
				}
				if rel == "." && (k == "short" || k == "oid") {
					continue // the folder restored into keeps its own name and ID
				}
				tl := tallies[k]
				if tl == nil {
					tl = &tally{}
					tallies[k] = tl
				}
				tl.n++
				if g[k] != wv {
					tl.bad++
					if tl.first == "" {
						tl.first = fmt.Sprintf("%s: restored %q, source %q", rel, g[k], wv)
					}
				}
			}
		}
		keys := make([]string, 0, len(tallies))
		for k := range tallies {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			tl := tallies[k]
			line := fmt.Sprintf("%s: %-9s %d compared, %d differ", label, k, tl.n, tl.bad)
			if tl.bad > 0 {
				line += " (first: " + shorten(tl.first, 300) + ")"
				t.Errorf("%s", line)
			} else {
				t.Log(line)
			}
		}
	}

	// Each copy is removed after its check: an object ID can be on one file of
	// a volume only, so a copy left behind would keep the next one's IDs out.
	r1 := guiRestore("gui-legacy", legacyID, legacy.BackupTime)
	compare("gui-legacy", r1, true, false)
	metaRemoveTree(filepath.Join(dest, "gui-legacy"))
	r2 := guiRestore("gui-metadata", metaID2, meta2.BackupTime)
	compare("gui-metadata", r2, true, true)
	metaRemoveTree(filepath.Join(dest, "gui-metadata"))
	cliDir := filepath.Join(dest, "cli-other")
	cliRestore("cli-other", legacyID, legacy.BackupTime, cliDir)
	compare("cli-other", rootWithMarker(cliDir), true, false)
	metaRemoveTree(cliDir)

	// In place: damage the folder (files and whole folders, among them the
	// case-sensitive and the encrypted one, so they are made again), then
	// restore over it with the command line.
	for _, rel := range []string{
		"audit/audited.txt", "objectids/has id.txt", "objectids/has custom id.txt", "shortnames/A long file name one.txt", "shortnames/custom short name.txt",
		"cloud/pinned.txt", "times/old1.txt", "streams/big streams.dat", "streams/many", "casesensitive", "encrypted folder",
	} {
		metaRemoveTree(filepath.Join(src, filepath.FromSlash(rel)))
	}
	t.Logf("in place: files and folders removed before the restore")
	cliRestore("cli-inplace", legacyID, legacy.BackupTime, src, "-overwrite", "-allow-existing-dirs")
	compare("cli-inplace", src, false, false)
	if err := os.WriteFile(filepath.Join(dest, "snapshot.txt"),
		[]byte(fmt.Sprintf("host/%s/%s\n", legacyID, time.Unix(legacy.BackupTime, 0).UTC().Format("2006-01-02T15:04:05Z"))), 0o644); err != nil {
		t.Error(err)
	}
}

// metaRemoveTree deletes a file or folder, clearing the attributes that would stop it.
func metaRemoveTree(root string) {
	filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err == nil {
			if pp, e := windows.UTF16PtrFromString(p); e == nil {
				_ = windows.SetFileAttributes(pp, windows.FILE_ATTRIBUTE_NORMAL)
			}
		}
		return nil
	})
	os.RemoveAll(root)
}

func shorten(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

// rootWithMarker is the folder a restore made: the one that holds the marker.
func rootWithMarker(out string) string {
	root := out
	filepath.Walk(out, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && info.Name() == "meta-marker.txt" {
			root = filepath.Dir(p)
		}
		return nil
	})
	return root
}

// archiveNameFor is the archive name a backup of dir makes ("c__pbstest_x.pxar"
// for C:\pbstest\x).
func archiveNameFor(dir string) string {
	n := strings.NewReplacer(":", "_", `\`, "_", "/", "_").Replace(dir)
	return strings.ToLower(n) + ".pxar"
}
