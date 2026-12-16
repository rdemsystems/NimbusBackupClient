package main

import (
	"reflect"
	"testing"

	"pbscommon"
)

func TestACLItems(t *testing.T) {
	meta := &BackupFileMeta{SDDLs: []string{"D:"}}
	for _, p := range []string{".", "old", "old/new", "old/new/f.txt", "sel", "kept.txt"} {
		meta.Entries = append(meta.Entries, FileMetaEntry{Path: p})
	}
	files := []pbscommon.PXARExtractedFile{
		// An ancestor that was there, then one the restore created.
		{ArchivePath: "old", IsDir: true, Existed: true, KeepOwnTime: true},
		{ArchivePath: "old/new", IsDir: true, KeepOwnTime: true},
		{ArchivePath: "old/new/f.txt"},
		// A selected folder that was there, with overwrite on.
		{ArchivePath: "sel", IsDir: true, Existed: true},
		{ArchivePath: "kept.txt", Skipped: true, Expected: true},
		{ArchivePath: "no-metadata.txt"},
		// The extractors add the top folder last.
		{ArchivePath: pbscommon.ArchiveTopPath, IsDir: true},
	}
	var got []string
	for _, it := range aclItems(meta, files) {
		got = append(got, it.File.ArchivePath)
	}
	want := []string{".", "old/new", "old/new/f.txt", "sel"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("metadata put back on %q, want %q", got, want)
	}
	if n := len(aclItems(nil, files)); n != 0 {
		t.Errorf("no metadata: %d items, want none", n)
	}
}

// With ACLs and the details of created entries off, an archive restored onto
// a Synology volume with ACLs still gets its Synology part, as
// salvanza-cli restore -ignore-acls; any other gets nothing.
func TestRestoreDetailsPassFor(t *testing.T) {
	for _, c := range []struct {
		acls, created, syno bool
		want                detailsPass
	}{
		{true, false, false, detailsAll},
		{false, true, true, detailsAll},
		{true, true, true, detailsAll},
		{false, false, true, detailsSynoOnly},
		{false, false, false, detailsNone},
	} {
		if got := detailsPassFor(c.acls, c.created, c.syno); got != c.want {
			t.Errorf("ACLs %v, created %v, Synology %v: %d, want %d", c.acls, c.created, c.syno, got, c.want)
		}
	}
}
