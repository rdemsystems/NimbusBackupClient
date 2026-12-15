package main

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// TestRestoreTicksLive restores what is ticked on the Restore page, with and
// without the folder tree, from a backup of one folder and one of two that hold
// files of the same name, against a test PBS. Every file must be where it
// belongs with its own content, and nothing else.
//
//	set PBS_LIVE_TEST=1 (and the PBS_LIVE_ variables)
//	go test -run TestRestoreTicksLive -v .
func TestRestoreTicksLive(t *testing.T) {
	if os.Getenv("PBS_LIVE_TEST") == "" {
		t.Skip("set PBS_LIVE_TEST=1 to run this opt-in live integration test")
	}
	liveServer(t)
	root := t.TempDir()
	for _, n := range []string{"Docs/a.txt", "Docs/sub/a.txt", "Docs/sub/b.txt", "Docs/other/c.txt", "Music/a.txt"} {
		p := filepath.Join(root, filepath.FromSlash(n))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("in "+n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const all = "Docs/a.txt Docs/other/c.txt Docs/sub/a.txt Docs/sub/b.txt"
	for _, b := range []struct {
		id      string
		folders []string
		cases   []ticksCase
	}{
		{"restore-ticks-one", []string{"Docs"}, []ticksCase{
			{RestoreModeAlternateAbs, nil, all},
			{RestoreModeAlternateAbs, []string{"Docs"}, all},
			{RestoreModeAlternateAbs, []string{"Docs", "Docs/sub"}, all},
			{RestoreModeAlternateAbs, []string{"Docs/sub/a.txt"}, "Docs/sub/a.txt"},
			{RestoreModeAlternateAbs, []string{"Docs/none"}, ""},
			{RestoreModeAlternateFlat, nil, "a.txt=Docs/a.txt other/c.txt=Docs/other/c.txt sub/a.txt=Docs/sub/a.txt sub/b.txt=Docs/sub/b.txt"},
			{RestoreModeAlternateFlat, []string{"Docs"}, "a.txt=Docs/a.txt other/c.txt=Docs/other/c.txt sub/a.txt=Docs/sub/a.txt sub/b.txt=Docs/sub/b.txt"},
			{RestoreModeAlternateFlat, []string{"Docs", "Docs/sub"}, "a.txt=Docs/a.txt other/c.txt=Docs/other/c.txt sub/a.txt=Docs/sub/a.txt sub/b.txt=Docs/sub/b.txt"},
			{RestoreModeAlternateFlat, []string{"Docs/sub/a.txt"}, "a.txt=Docs/sub/a.txt"},
			{RestoreModeAlternateFlat, []string{"Docs/sub"}, "sub/a.txt=Docs/sub/a.txt sub/b.txt=Docs/sub/b.txt"},
			{RestoreModeAlternateFlat, []string{"Docs/sub/b.txt", "Docs/other/c.txt"}, "other/c.txt=Docs/other/c.txt sub/b.txt=Docs/sub/b.txt"},
			{RestoreModeAlternateFlat, []string{"Docs/none"}, ""},
		}},
		{"restore-ticks-two", []string{"Docs", "Music"}, []ticksCase{
			{RestoreModeAlternateAbs, nil, all + " Music/a.txt"},
			{RestoreModeAlternateAbs, []string{"Docs", "Docs/a.txt", "Music/a.txt"}, all + " Music/a.txt"},
			{RestoreModeAlternateAbs, []string{"Music"}, "Music/a.txt"},
			{RestoreModeAlternateFlat, nil, all + " Music/a.txt"},
			{RestoreModeAlternateFlat, []string{"Docs", "Music"}, all + " Music/a.txt"},
			{RestoreModeAlternateFlat, []string{"Docs/a.txt", "Music/a.txt"}, "Docs/a.txt Music/a.txt"},
			{RestoreModeAlternateFlat, []string{"Docs/sub/a.txt"}, "a.txt=Docs/sub/a.txt"},
		}},
	} {
		opts := RestoreOptions{
			Ctx: context.Background(), BaseURL: e2eBaseURL, AuthID: e2eAuthID, Secret: e2eSecret,
			Datastore: e2eStore, CertFingerprint: e2eFP, BackupID: b.id, RestoreACLs: true,
		}
		var objects []string
		for _, f := range b.folders {
			objects = append(objects, filepath.Join(root, f))
		}
		var status *BackupStatus
		if err := RunBackupInline(BackupOptions{
			Ctx: context.Background(), BaseURL: e2eBaseURL, AuthID: e2eAuthID, Secret: e2eSecret,
			Datastore: e2eStore, CertFingerprint: e2eFP, BackupObjects: objects, BackupID: b.id,
			BackupType: "host", Kind: "directory", Compression: "fastest",
			OnResult: func(s *BackupStatus) { status = s },
		}); err != nil || status == nil || !status.Success() {
			t.Fatalf("%s: backup: %v, %+v", b.id, err, status)
		}
		opts.SnapshotTime = time.Unix(status.BackupTime, 0)
		for _, c := range b.cases {
			opts := opts
			opts.Mode, opts.IncludePaths, opts.DestPath = c.mode, c.ticked, t.TempDir()
			for _, run := range []string{"first", "again, not overwriting", "again, overwriting"} {
				opts.Overwrite = run == "again, overwriting"
				err := RestoreSnapshotInline(opts)
				if (err != nil) != (c.want == "") {
					t.Errorf("%s, %s, ticked %q, %s: %v", b.id, c.mode, c.ticked, run, err)
				}
				if got := ticksRestored(t, opts.DestPath); got != c.want {
					t.Errorf("%s, %s, ticked %q, %s:\n got %s\nwant %s", b.id, c.mode, c.ticked, run, got, c.want)
				}
			}
		}

		// A link at the destination called as the folder but for the case:
		// nothing goes through it, and the other folder is still restored, in
		// its own folder.
		for _, mode := range []RestoreMode{RestoreModeAlternateAbs, RestoreModeAlternateFlat} {
			dest, outside := t.TempDir(), t.TempDir()
			if err := os.Symlink(outside, filepath.Join(dest, "docs")); err != nil {
				t.Logf("no link tried: %v", err)
				break
			}
			_, err := os.Lstat(filepath.Join(dest, "Docs"))
			one := err == nil
			if mode == RestoreModeAlternateFlat && len(b.folders) < 2 {
				continue // one folder restored flat has no folder of its own
			}
			opts.Mode, opts.DestPath = mode, dest
			err = RestoreSnapshotInline(opts)
			if l, _ := os.ReadDir(outside); len(l) != 0 || (err != nil) != one {
				t.Errorf("%s, %s, through a link: %v, %d behind it", b.id, mode, err, len(l))
			}
			want := ""
			if len(b.folders) > 1 {
				want = "Music/a.txt"
			}
			if one {
				if got := ticksRestored(t, dest); got != want {
					t.Errorf("%s, %s, through a link: restored %q, want %q", b.id, mode, got, want)
				}
			}
		}
	}
}

// ticksCase: want lists the files below the destination, each with the file of
// the backup whose content it must have when that has another path; "" = the
// restore must say that nothing matched.
type ticksCase struct {
	mode   RestoreMode
	ticked []string
	want   string
}

func ticksRestored(t *testing.T, dest string) string {
	t.Helper()
	var got []string
	if err := filepath.Walk(dest, func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() || filepath.Ext(p) != ".txt" {
			return err
		}
		rel, _ := filepath.Rel(dest, p)
		rel = filepath.ToSlash(rel)
		b, err := os.ReadFile(p)
		if from := strings.TrimPrefix(string(b), "in "); from != rel {
			rel += "=" + from
		}
		got = append(got, rel)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	sort.Strings(got)
	return strings.Join(got, " ")
}
