package pbscommon

import (
	"strings"
	"testing"
)

// A system that can put back only some flags (Windows: hidden, system and
// archive) applies those and says once, not per entry, how many entries had
// others it cannot.
func TestApplyEntryFlagsOneSummaryNote(t *testing.T) {
	savedF, savedS := applyFlagsOS, applyFlagsSupported
	defer func() { applyFlagsOS, applyFlagsSupported = savedF, savedS }()
	applied := map[string]uint64{}
	applyFlagsOS = func(path string, flags uint64) error { applied[path] = flags; return nil }
	applyFlagsSupported = FlagHidden | FlagSystem | FlagArchive

	o := EntryMetaOptions{Attributes: true}
	var files []PXARExtractedFile
	for _, n := range []string{"a", "b", "c"} {
		files = append(files, PXARExtractedFile{Path: n, Meta: &EntryMeta{Flags: FlagImmutable | FlagNoDump}, MetaOpts: o})
	}
	files = append(files,
		PXARExtractedFile{Path: "hid", Meta: &EntryMeta{Flags: FlagHidden | FlagArchive}, MetaOpts: o},
		PXARExtractedFile{Path: "mix", Meta: &EntryMeta{Flags: FlagSystem | FlagAppend}, MetaOpts: o})
	notes := ApplyEntryFlags(files)
	if len(notes) != 1 {
		t.Fatalf("%d notes, want one summary: %v", len(notes), notes)
	}
	if !strings.Contains(notes[0], "4 files and folders") || !strings.Contains(notes[0], "immutable") {
		t.Errorf("summary note: %q", notes[0])
	}
	if applied["hid"] != FlagHidden|FlagArchive || applied["mix"] != FlagSystem {
		t.Errorf("applied %v", applied)
	}
	if _, ok := applied["a"]; ok {
		t.Errorf("an entry with nothing supported was handed to the system: %v", applied)
	}

	// Nothing unsupported: no note at all.
	if n := ApplyEntryFlags(files[3:4]); len(n) != 0 {
		t.Errorf("notes %v", n)
	}
}
