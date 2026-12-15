package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/salvanza/salvanza_client/gui/imagefs"
	"pbscommon"
)

type textImageFile struct{ *strings.Reader }

func (textImageFile) Extents() [][2]int64 { return nil }

type unreadableFile struct{}

func (unreadableFile) ReadAt([]byte, int64) (int, error) { return 0, errors.New("not readable") }
func (unreadableFile) Extents() [][2]int64               { return nil }
func (unreadableFile) Size() int64                       { return 5 }

// The Restore page's own writing of files and links from a disk image: names
// that are one name on Windows are each written or reported, a file is replaced
// only with overwrite on, and a link that cannot be made leaves what is there.
func TestImageRestoreNames(t *testing.T) {
	buf := make([]byte, 1<<16)
	probe := t.TempDir()
	if err := os.WriteFile(filepath.Join(probe, "q"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := os.Lstat(filepath.Join(probe, "Q"))
	one := err == nil // a.txt and A.txt are one name here
	for _, overwrite := range []bool{false, true} {
		dest := t.TempDir()
		at := func(n string) string { return filepath.Join(dest, n) }
		for _, n := range []string{"there.txt", "link"} {
			if err := os.WriteFile(at(n), []byte("mine"), 0o444); err != nil {
				t.Fatal(err)
			}
		}
		opts := RestoreOptions{Overwrite: overwrite}
		rs, names := imagefs.NewRestorer(imagefs.MetaChoices{}, nil), imagefs.NewNames()
		reason := map[string]string{}
		for _, n := range []string{"there.txt", "a.txt", "A.txt", "longfilename.txt", "longfi~1.txt"} {
			s := "in " + n
			r := writeImageFile(opts, rs, names, nil, at(n), textImageFile{strings.NewReader(s)}, imagefs.Entry{Path: n, Size: uint64(len(s)), MTime: 132000000000000000}, buf, nil)
			if r.Skipped {
				reason[n] = r.SkipReason()
				if r.Expected != (n == "there.txt") {
					t.Errorf("overwrite=%v: %s expected=%v: %s", overwrite, n, r.Expected, reason[n])
				}
				continue
			}
			if b, err := os.ReadFile(at(n)); err != nil || string(b) != s {
				t.Errorf("overwrite=%v: %s holds %q (%v)", overwrite, n, b, err)
			}
		}
		if (reason["there.txt"] == "") != overwrite {
			t.Errorf("overwrite=%v: there.txt: %q", overwrite, reason["there.txt"])
		}
		if (reason["A.txt"] != "") != one {
			t.Errorf("overwrite=%v: A.txt: %q", overwrite, reason["A.txt"])
		}
		for n, want := range map[string]string{"a.txt": "in a.txt", "longfilename.txt": "in longfilename.txt"} {
			if b, err := os.ReadFile(at(n)); err != nil || string(b) != want {
				t.Errorf("overwrite=%v: %s holds %q (%v) at the end", overwrite, n, b, err)
			}
		}
		r := restoreImageSymlink(opts, names, at("link"), imagefs.Entry{Path: "link", Symlink: true, LinkTarget: "no\x00target"}, "v")
		if b, err := os.ReadFile(at("link")); !r.Skipped || r.Expected == overwrite || err != nil || string(b) != "mine" {
			t.Errorf("overwrite=%v: link %+v, holds %q (%v)", overwrite, r, b, err)
		}
	}
}

// A link that could not be made leaves its name free for a file, a file whose
// place is a folder is reported, and only the chosen kinds replace anything.
func TestImageRestoreKindsAndNames(t *testing.T) {
	buf := make([]byte, 1<<16)
	write := func(opts RestoreOptions, names imagefs.Names, dest, n string) pbscommon.PXARExtractedFile {
		s := "in " + n
		return writeImageFile(opts, imagefs.NewRestorer(imagefs.MetaChoices{}, nil), names, nil, filepath.Join(dest, n), textImageFile{strings.NewReader(s)}, imagefs.Entry{Path: n, Size: uint64(len(s))}, buf, nil)
	}
	dest, names := t.TempDir(), imagefs.NewNames()
	if r := restoreImageSymlink(RestoreOptions{}, names, filepath.Join(dest, "README"), imagefs.Entry{Path: "README", Symlink: true, LinkTarget: "no\x00target"}, "v"); !r.Skipped {
		t.Fatalf("%+v", r)
	}
	if r := write(RestoreOptions{}, names, dest, "readme"); r.Skipped {
		t.Errorf("the file after a link that failed: %s", r.SkipReason())
	}
	// And so does a file that could not be read.
	bad := writeImageFile(RestoreOptions{}, imagefs.NewRestorer(imagefs.MetaChoices{}, nil), names, nil, filepath.Join(dest, "Notes"), unreadableFile{}, imagefs.Entry{Path: "Notes", Size: 5}, buf, nil)
	if !bad.Skipped {
		t.Errorf("a file that could not be read counts as restored: %+v", bad)
	} else if r := write(RestoreOptions{}, names, dest, "notes"); r.Skipped {
		t.Errorf("the file after one that failed: %s", r.SkipReason())
	}
	if err := os.Mkdir(filepath.Join(dest, "build"), 0o755); err != nil {
		t.Fatal(err)
	}
	if r := write(RestoreOptions{}, names, dest, "build"); !r.Skipped || r.Expected {
		t.Errorf("a file whose place is a folder: %+v", r)
	}
	for _, k := range []pbscommon.OverwriteKinds{{Files: true}, {Symlinks: true}, {Hardlinks: true}, pbscommon.OverwriteAll()} {
		opts := RestoreOptions{}
		opts.Choices = &pbscommon.RestoreChoices{Overwrite: k}
		opts.Overwrite = true
		dest := t.TempDir()
		for _, n := range []string{"file", "link"} {
			if err := os.WriteFile(filepath.Join(dest, n), []byte("mine"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		names := imagefs.NewNames()
		write(opts, names, dest, "file")
		if b, err := os.ReadFile(filepath.Join(dest, "file")); err != nil || (string(b) == "in file") != k.AllowFiles() {
			t.Errorf("%+v: the file holds %q (%v)", k, b, err)
		}
		r := restoreImageSymlink(opts, names, filepath.Join(dest, "link"), imagefs.Entry{Path: "link", Symlink: true, LinkTarget: "file"}, "v")
		if r.Skipped && r.SkipReason() != "already exists" {
			t.Logf("no link tried: %s", r.SkipReason())
			continue
		}
		if r.Skipped == k.AllowLinks() {
			t.Errorf("%+v: the link: %+v", k, r)
		}
	}
}
