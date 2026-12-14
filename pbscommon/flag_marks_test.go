package pbscommon

import (
	"fmt"
	"slices"
	"testing"
)

// flagCalls runs ApplyEntryFlagsOf with the system's call replaced, and
// returns the paths it was made for.
func flagCalls(t *testing.T, files RestoredFiles) []string {
	t.Helper()
	savedF, savedS := applyFlagsOS, applyFlagsSupported
	defer func() { applyFlagsOS, applyFlagsSupported = savedF, savedS }()
	var got []string
	applyFlagsOS = func(path string, _ uint64) error { got = append(got, path); return nil }
	applyFlagsSupported = FlagHidden | FlagSystem | FlagArchive
	if _, err := ApplyEntryFlagsOf(files); err != nil {
		t.Fatal(err)
	}
	return got
}

func flaggedFile(path string, flags uint64) PXARExtractedFile {
	return PXARExtractedFile{Path: path, ArchivePath: path, Meta: &EntryMeta{Flags: flags}, MetaOpts: EntryMetaOptions{Attributes: true}}
}

// The last pass leaves out the marked files and no others, in one list and in
// several read as one, in memory and on disk.
func TestFlagMarksSkipOnlyMarkedFiles(t *testing.T) {
	saved := ExtractedSpillAt
	defer func() { ExtractedSpillAt = saved }()
	for _, spill := range []int{1000, 10} {
		ExtractedSpillAt = spill
		var want []string
		var set RestoredSet
		for l := 0; l < 3; l++ {
			list := NewExtractedList()
			defer func() { _ = list.Close() }()
			for i := 0; i < 130+l; i++ {
				p := fmt.Sprintf("%d/%d", l, i)
				list.Append(flaggedFile(p, FlagArchive))
				switch {
				case i%7 == 0:
					list.flags.never(i)
					list.flags.mark(i)
					want = append(want, p)
				case i%3 == 0:
					want = append(want, p)
				default:
					list.flags.mark(i)
				}
			}
			set = append(set, list)
			if l == 0 {
				want = append(want, "slice")
				set = append(set, nil, FileSlice{flaggedFile("slice", FlagHidden)})
			}
			if l == 0 && spill == 1000 {
				if got := flagCalls(t, list); !slices.Equal(got, want[:len(want)-1]) {
					t.Errorf("one list: flags set on %v, want %v", got, want[:len(want)-1])
				}
			}
		}
		if got := flagCalls(t, set); !slices.Equal(got, want) {
			t.Errorf("spill at %d: flags set on %v, want %v", spill, got, want)
		}
		list := set[0].(*ExtractedList)
		list.Reset()
		list.Append(flaggedFile("again", FlagArchive))
		list.Append(flaggedFile("again1", FlagArchive))
		if got := flagCalls(t, list); len(got) != 2 {
			t.Errorf("a list started over kept its marks: flags set on %v", got)
		}
	}
}

// Which files the details pass marks.
func TestNoteFlagsSet(t *testing.T) {
	savedS := applyFlagsSupported
	defer func() { applyFlagsSupported = savedS }()
	applyFlagsSupported = FlagHidden | FlagSystem | FlagArchive
	note := func(lists []*ExtractedList, l *ExtractedList, i int, flags uint64, now *applyNotes) []*ExtractedList {
		return noteFlagsSet(lists, &FileMetaItem{Path: "f", File: flaggedFile("f", flags)}, recordPlace{l, i}, now)
	}
	known := func(a uint32) *applyNotes { return &applyNotes{attrsNow: a, attrsKnown: true} }
	for _, c := range []struct {
		name  string
		flags uint64
		now   *applyNotes
		want  bool
	}{
		{"archive", FlagArchive, known(0x20), true},
		{"archive and read-only", FlagArchive, known(0x21), true},
		{"hidden and system", FlagHidden | FlagSystem, known(0x6), true},
		{"a flag this system lacks next to it", FlagArchive | FlagImmutable, known(0x20), true},
		{"another attribute than recorded", FlagArchive, known(0x2), false},
		{"one more than recorded", FlagArchive, known(0x22), false},
		{"one less than recorded", FlagArchive | FlagHidden, known(0x20), false},
		{"attributes not known", FlagArchive, &applyNotes{attrsNow: 0x20}, false},
		{"nothing recorded", 0, known(0), false},
	} {
		l := NewExtractedList()
		note(nil, l, 70, c.flags, c.now)
		if got := hasMark(l.flags.done, 70); got != c.want {
			t.Errorf("%s: marked %v, want %v", c.name, got, c.want)
		}
	}
	// No list to mark in: nothing happens.
	note(nil, nil, 0, FlagArchive, known(0x20))

	// Permissions set on a folder that was there void the marks so far, of
	// every list; on a new folder, or with nothing set, they stay.
	for _, existed := range []bool{false, true} {
		for _, set := range []bool{false, true} {
			a, b := NewExtractedList(), NewExtractedList()
			marked := note(nil, a, 1, FlagArchive, known(0x20))
			marked = note(marked, a, 2, FlagArchive, known(0x20))
			marked = note(marked, b, 3, FlagArchive, known(0x20))
			if len(marked) != 2 {
				t.Fatalf("%d lists with marks, want 2", len(marked))
			}
			dir := &FileMetaItem{File: PXARExtractedFile{IsDir: true, Existed: existed}}
			marked = noteFlagsSet(marked, dir, recordPlace{b, 4}, &applyNotes{securitySet: set})
			kept := hasMark(a.flags.done, 1) && hasMark(a.flags.done, 2) && hasMark(b.flags.done, 3)
			gone := !hasMark(a.flags.done, 1) && !hasMark(a.flags.done, 2) && !hasMark(b.flags.done, 3)
			if void := existed && set; void && !gone || !void && !kept {
				t.Errorf("folder existed %v, permissions set %v: kept %v, gone %v", existed, set, kept, gone)
			}
			note(marked, b, 5, FlagArchive, known(0x20))
			if !hasMark(b.flags.done, 5) {
				t.Error("a file after the folder is not marked")
			}
		}
	}
}
