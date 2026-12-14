package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"pbscommon"
)

func TestParseLineMixesOptionsAndArguments(t *testing.T) {
	fs := flag.NewFlagSet("x", flag.ContinueOnError)
	ov := fs.Bool("overwrite", false, "")
	var pats listFlag
	fs.Var(&pats, "pattern", "")
	pos, err := parseLine(fs, []string{"host/a", "--overwrite", "root.pxar", "-pattern", "*.txt", "-", "--", "-odd"})
	if err != nil {
		t.Fatal(err)
	}
	if !*ov || !reflect.DeepEqual([]string(pats), []string{"*.txt"}) {
		t.Fatalf("options not read: %v %v", *ov, pats)
	}
	if want := []string{"host/a", "root.pxar", "-", "-odd"}; !reflect.DeepEqual(pos, want) {
		t.Fatalf("arguments %q, want %q", pos, want)
	}
}

func TestParseSnapshotRef(t *testing.T) {
	g, err := parseSnapshotRef("host/web1", false, false)
	if err != nil || !g.isGroup() || g.String() != "host/web1" {
		t.Fatalf("group: %v %v", g, err)
	}
	s, err := parseSnapshotRef("vm/100/2026-12-05T10:00:00Z", true, false)
	if err != nil || s.Time != time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC) || s.String() != "vm/100/2026-12-05T10:00:00Z" {
		t.Fatalf("snapshot: %v %v", s, err)
	}
	if _, err := parseSnapshotRef("host/web1", true, false); err == nil {
		t.Fatal("a group was taken where a snapshot is needed")
	}
	if _, err := parseSnapshotRef("disk/x", false, false); err == nil {
		t.Fatal("an unknown backup type was taken")
	}
	if _, err := parseSnapshotRef("host/x/yesterday", false, false); err == nil {
		t.Fatal("a bad time was taken")
	}
}

func TestServerArchiveName(t *testing.T) {
	m := &pbscommon.BackupManifest{Files: []pbscommon.File{
		{Filename: "root.pxar.didx"}, {Filename: "data.mpxar.didx"}, {Filename: "data.ppxar.didx"},
		{Filename: "disk.img.fidx"}, {Filename: "qemu-server.conf.blob"}, {Filename: "catalog.pcat1.didx"},
	}}
	cases := []struct{ in, name, payload string }{
		{"root.pxar", "root.pxar.didx", ""},
		{"root.pxar.didx", "root.pxar.didx", ""},
		{"data.pxar", "data.mpxar.didx", "data.ppxar.didx"},
		{"data.mpxar", "data.mpxar.didx", "data.ppxar.didx"},
		{"data.ppxar.didx", "data.mpxar.didx", "data.ppxar.didx"},
		{"disk.img", "disk.img.fidx", ""},
		{"qemu-server.conf", "qemu-server.conf.blob", ""},
		{"catalog.pcat1", "catalog.pcat1.didx", ""},
		{"index.json", "index.json.blob", ""},
	}
	for _, c := range cases {
		n, p, err := serverArchiveName(c.in, m)
		if err != nil || n != c.name || p != c.payload {
			t.Errorf("%s: got %q %q %v, want %q %q", c.in, n, p, err, c.name, c.payload)
		}
	}
	if _, _, err := serverArchiveName("nosuch.pxar", m); err == nil || !strings.Contains(err.Error(), "root.pxar.didx") {
		t.Errorf("a missing archive should name the ones there: %v", err)
	}
}

func TestPatternSelection(t *testing.T) {
	entries := []struct {
		path  string
		isDir bool
	}{
		{"etc", true}, {"etc/hosts", false}, {"etc/app", true}, {"etc/app/a.conf", false}, {"etc/app/b.txt", false},
		{"home", true}, {"home/u", true}, {"home/u/.ssh", true}, {"home/u/.ssh/id", false}, {"home/u/x.conf", false},
		{"cache", true}, {"cache/c1", false},
	}
	cases := []struct {
		pats []string
		want []string
	}{
		{[]string{"*.conf"}, []string{"etc/app/a.conf", "home/u/x.conf"}},
		{[]string{"etc"}, []string{"etc"}},
		{[]string{"/etc/app"}, []string{"etc/app"}},
		{[]string{"home/*/.ssh"}, []string{"home/u/.ssh"}},
		{[]string{"etc/**", "!*.conf"}, []string{"etc/hosts", "etc/app/b.txt"}},
		{[]string{"cache/"}, []string{"cache"}},
		{[]string{"c1/"}, nil},
		{[]string{"**/id"}, []string{"home/u/.ssh/id"}},
	}
	for _, c := range cases {
		got, err := pbscommon.SelectByRestorePatterns(func(add func(string, bool)) error {
			for _, e := range entries {
				add(e.path, e.isDir)
			}
			return nil
		}, pbscommon.ParseRestorePatterns(c.pats))
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: got %q, want %q", c.pats, got, c.want)
		}
	}
	literal := pbscommon.IsLiteralRestorePattern
	if !literal("etc/hosts") || literal("*.conf") || literal("!x") {
		t.Error("IsLiteralRestorePattern")
	}
}

// A plain path that is not in the backup is said so: an error when nothing of
// what was asked for is there, a warning when some of it is.
func TestPlainPathNotInTheBackup(t *testing.T) {
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "docs", "old"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"top.txt", "docs/a.txt", "docs/old/b.txt"} {
		if err := os.WriteFile(filepath.Join(src, filepath.FromSlash(f)), []byte(f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var archive bytes.Buffer
	a := &pbscommon.PXARArchive{ArchiveName: "test.pxar.didx"}
	a.WriteCB = func(b []byte) error { archive.Write(b); return nil }
	if _, err := a.WriteDir(src, "", true); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		patterns   []string
		files      int
		warn, fail string // part of the text, "" for none
	}{
		{nil, 3, "", ""},
		{[]string{"top.txt"}, 1, "", ""},
		{[]string{"/docs/"}, 2, "", ""},
		{[]string{`docs\old`, "docs/a.txt"}, 2, "", ""},
		{[]string{"docs", "docs/old/b.txt"}, 2, "", ""},
		{[]string{"a.txt"}, 0, "", "matches a.txt ("},
		{[]string{"docs/no.txt", "no/such"}, 0, "", "matches docs/no.txt, no/such ("},
		{[]string{"top.txt", "a.txt", "a.txt"}, 1, "not restored: a.txt (", ""},
		{[]string{"a.txt", "*.none"}, 0, "", ""}, // matched before the restore, not here
	}
	for _, c := range cases {
		dst := t.TempDir()
		asked := newPlainPaths(c.patterns)
		reader := pbscommon.NewPXARReaderAt(bytes.NewReader(archive.Bytes()), int64(archive.Len()))
		list, err := reader.ExtractList(func(p string) string {
			asked.met(p)
			return filepath.Join(dst, filepath.FromSlash(p))
		}, c.patterns, false)
		if err != nil {
			t.Fatal(err)
		}
		files := 0
		if err := list.Each(func(_ int, f *pbscommon.PXARExtractedFile) bool {
			if !f.IsDir {
				files++
			}
			return true
		}); err != nil {
			t.Fatal(err)
		}
		_ = list.Close()
		if files != c.files {
			t.Errorf("%q: %d files restored, want %d", c.patterns, files, c.files)
		}
		warning, err := asked.report("test.pxar.didx")
		failure := ""
		if err != nil {
			failure = err.Error()
		}
		if (warning == "") != (c.warn == "") || !strings.Contains(warning, c.warn) {
			t.Errorf("%q: warning %q, want %q", c.patterns, warning, c.warn)
		}
		if (failure == "") != (c.fail == "") || !strings.Contains(failure, c.fail) {
			t.Errorf("%q: error %q, want %q", c.patterns, failure, c.fail)
		}
	}

	many := []string{"top.txt"}
	for i := range 12 {
		many = append(many, fmt.Sprintf("no%02d", i))
	}
	asked := newPlainPaths(many)
	asked.met("top.txt")
	if w, err := asked.report("x"); err != nil || !strings.Contains(w, "no09 and 2 more") || strings.Contains(w, "no10") {
		t.Errorf("a long list: %q %v", w, err)
	}
}

func TestTableAndFileList(t *testing.T) {
	var b bytes.Buffer
	tb := table{headers: []string{"group", "n"}}
	tb.add("host/a", "1")
	tb.add("host/bbb", "22")
	tb.write(&b)
	want := "┌──────────┬────┐\n│ group    │ n  │\n╞══════════╪════╡\n│ host/a   │ 1  │\n├──────────┼────┤\n│ host/bbb │ 22 │\n└──────────┴────┘\n"
	if b.String() != want {
		t.Fatalf("table:\n%s\nwant:\n%s", b.String(), want)
	}
	if got := fileList([]string{"index.json.blob", "root.pxar.didx", "disk.img.fidx"}); got != "disk.img index.json root.pxar" {
		t.Fatalf("fileList %q", got)
	}
	if humanBytes(1536) != "1.500 KiB" || humanBytes(12) != "12 B" {
		t.Fatal(humanBytes(1536))
	}
}

func TestCheckManifestKey(t *testing.T) {
	key := make([]byte, 32)
	c, _ := pbscommon.NewCryptConfig(key)
	fp := c.Fingerprint()
	m := &pbscommon.BackupManifest{}
	m.Unprotected.KeyFingerprint = &fp
	if err := checkManifestKey(m, c); err != nil {
		t.Fatal(err)
	}
	key[0] = 1
	other, _ := pbscommon.NewCryptConfig(key)
	if err := checkManifestKey(m, other); err == nil {
		t.Fatal("a wrong key was taken")
	}
}
