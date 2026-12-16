package pbscommon

import (
	"io"
	"reflect"
	"testing"
)

// referenceFileMetaItems is FileMetaItems as it was before FileMetaList: a map
// of every entry and a copy of each file and entry.
func referenceFileMetaItems(meta *BackupFileMeta, files []PXARExtractedFile) []FileMetaItem {
	if meta == nil {
		return nil
	}
	idx := make(map[string]FileMetaEntry, len(meta.Entries))
	for _, e := range meta.Entries {
		idx[e.Path] = e
	}
	var top, rest []FileMetaItem
	for _, f := range files {
		if f.Skipped || f.ArchivePath == "" || f.TimesOnly || (f.IsDir && f.Existed && f.KeepOwnTime) {
			continue
		}
		entry, ok := idx[f.ArchivePath]
		if !ok {
			continue
		}
		if f.Meta != nil && len(entry.Xattrs) > 0 {
			kept := make(map[string][]byte, len(entry.Xattrs))
			for name, v := range entry.Xattrs {
				if !XattrInArchive(name) {
					kept[name] = v
				}
			}
			entry.Xattrs = kept
		}
		it := FileMetaItem{Path: f.Path, Entry: entry, SDDLs: meta.SDDLs, File: f, OpenStore: meta.OpenStore}
		if f.ArchivePath == ArchiveTopPath {
			top = append(top, it)
		} else {
			rest = append(rest, it)
		}
	}
	return append(top, rest...)
}

// sameItems compares two lists of items; OpenStore, a function, only by
// whether it is set, and the Synology note (synoRec, which got has and the
// reference does not make) not at all.
func sameItems(t *testing.T, name string, got, want []FileMetaItem) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d items, want %d", name, len(got), len(want))
	}
	for i := range got {
		g, w := got[i], want[i]
		if (g.OpenStore == nil) != (w.OpenStore == nil) {
			t.Errorf("%s: item %d: OpenStore set %v, want %v", name, i, g.OpenStore != nil, w.OpenStore != nil)
		}
		g.OpenStore, w.OpenStore = nil, nil
		g.synoRec, w.synoRec = nil, nil
		if !reflect.DeepEqual(g, w) {
			t.Errorf("%s: item %d:\n%+v\nwant\n%+v", name, i, g, w)
		}
	}
}

func listFixture() (*BackupFileMeta, []PXARExtractedFile) {
	meta := &BackupFileMeta{
		SDDLs: []string{"D:(A;;FA;;;WD)"},
		Entries: []FileMetaEntry{
			{Path: "a.txt", Attrs: 0x20},
			{Path: ".", IsDir: true, Attrs: 0x10},
			{Path: "d", IsDir: true, Attrs: 0x10, Created: 5},
			{Path: "d/x", Xattrs: map[string][]byte{"user.kept": {1}, "security.selinux": {2}, "system.posix_acl_access": {3}}},
			{Path: "dup", Attrs: 1},
			{Path: "dup", Attrs: 2},
			{Path: "skipped"},
			{Path: "times-only", IsDir: true},
			{Path: "kept-dir", IsDir: true},
			{Path: "not-restored"},
		},
		OpenStore: func(string) (io.ReaderAt, error) { return nil, nil },
	}
	files := []PXARExtractedFile{
		{Path: "/r/a.txt", ArchivePath: "a.txt"},
		{Path: "/r/d", ArchivePath: "d", IsDir: true},
		{Path: "/r/d/x", ArchivePath: "d/x", Meta: &EntryMeta{}},
		{Path: "/r", ArchivePath: ".", IsDir: true},
		{Path: "/r/dup", ArchivePath: "dup"},
		{Path: "/r/skipped", ArchivePath: "skipped", Skipped: true},
		{Path: "/r/times-only", ArchivePath: "times-only", IsDir: true, TimesOnly: true},
		{Path: "/r/kept-dir", ArchivePath: "kept-dir", IsDir: true, Existed: true, KeepOwnTime: true},
		{Path: "/r/no-entry", ArchivePath: "no-entry"},
		{Path: "/r/no-archive-path"},
		{Path: "/r/a-again", ArchivePath: "a.txt"},
	}
	return meta, files
}

// FileMetaItems, now made from a FileMetaList, lists what it listed before.
func TestFileMetaListMatchesReference(t *testing.T) {
	meta, files := listFixture()
	sameItems(t, "FileMetaItems", FileMetaItems(meta, files), referenceFileMetaItems(meta, files))
	if got := FileMetaItems(nil, files); got != nil {
		t.Errorf("no details: %v", got)
	}
	if got := FileMetaItems(&BackupFileMeta{}, files); got != nil {
		t.Errorf("no entries: %v", got)
	}
	if got := FileMetaItems(meta, nil); got != nil {
		t.Errorf("no files: %v", got)
	}
}

// A list of several archives holds their items one archive after the other,
// as the app's restore appended them.
func TestFileMetaListOfSeveralArchives(t *testing.T) {
	meta, files := listFixture()
	other := &BackupFileMeta{SDDLs: []string{"D:"}, Entries: []FileMetaEntry{{Path: "b"}, {Path: "."}}}
	otherFiles := []PXARExtractedFile{{Path: "/o/b", ArchivePath: "b"}, {Path: "/o", ArchivePath: "."}}
	var l FileMetaList
	l.Add(meta, files)
	l.Add(nil, files)
	l.Add(other, otherFiles)
	want := append(referenceFileMetaItems(meta, files), referenceFileMetaItems(other, otherFiles)...)
	got := make([]FileMetaItem, l.Len())
	for i := range got {
		got[i] = l.Item(i)
	}
	sameItems(t, "list", got, want)
}

// A list item's extended attributes are its own copy: the details keep
// theirs.
func TestFileMetaListItemLeavesDetailsAlone(t *testing.T) {
	meta, files := listFixture()
	var l FileMetaList
	l.Add(meta, files)
	for i := 0; i < l.Len(); i++ {
		_ = l.Item(i)
	}
	if len(meta.Entries[3].Xattrs) != 3 {
		t.Errorf("the details' extended attributes changed: %v", meta.Entries[3].Xattrs)
	}
}
