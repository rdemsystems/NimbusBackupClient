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
		got = append(got, it.file.ArchivePath)
	}
	want := []string{".", "old/new", "old/new/f.txt", "sel"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("metadata put back on %q, want %q", got, want)
	}
	if n := len(aclItems(nil, files)); n != 0 {
		t.Errorf("no metadata: %d items, want none", n)
	}
}
