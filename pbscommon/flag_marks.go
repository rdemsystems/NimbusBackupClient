package pbscommon

// Which files already have the attributes the archive records when the last
// pass (ApplyEntryFlags) comes to them.
//
// On Windows the details pass (applyFileMeta) puts a file's attributes back
// from the details file, hidden, system and archive among them, and reads them
// once more after everything else it does to the file. The last pass then
// opened each file again only to find that nothing was left to do: 29 minutes
// for 5 million files (issue #180). So the details pass marks those files, one
// bit each, and the last pass goes by the marks. It still sets every file
// without one: those with no recorded details, links, and any whose attributes
// are not certain to have stayed as they were read.

// flagMarks are the marks of one list, by the position of the record.
type flagMarks struct {
	done  []uint64
	other []uint64 // never marked: files with more than one name
}

// recordPlace is where a file's record is: a list that can keep marks and the
// position in it, or no list.
type recordPlace struct {
	list  *ExtractedList
	index int
}

func setMark(bits []uint64, i int) []uint64 {
	for len(bits) <= i/64 {
		bits = append(bits, 0)
	}
	bits[i/64] |= 1 << (i % 64)
	return bits
}

func hasMark(bits []uint64, i int) bool {
	return i/64 < len(bits) && bits[i/64]&(1<<(i%64)) != 0
}

func (m *flagMarks) mark(i int) {
	if !hasMark(m.other, i) {
		m.done = setMark(m.done, i)
	}
}

// never keeps record i from being marked.
func (m *flagMarks) never(i int) { m.other = setMark(m.other, i) }

// noteFlagsSet marks the file of an item the second details pass has just
// done, whose record is at, when its attributes are what the archive records.
// lists are those with marks so far; it returns them with this item's.
func noteFlagsSet(lists []*ExtractedList, it *FileMetaItem, at recordPlace, now *applyNotes) []*ExtractedList {
	if it.File.IsDir {
		// Permissions set on a folder are passed on to what is in it, which
		// marks those files as changed (archive). A folder comes before its
		// files in the list, so they are not done yet, unless it was there
		// before its record: two selected folders restored into one, or an
		// archive restored around another's files. The marks are then void.
		if now.securitySet && it.File.Existed {
			for _, l := range lists {
				l.flags.done = nil
			}
			return nil
		}
		return lists
	}
	if at.list == nil || it.IsLink() || it.File.Meta == nil || !now.attrsKnown {
		return lists
	}
	const fat = 0x2 | 0x4 | 0x20 // hidden, system, archive
	want := uint32(FatAttrFromFlags(it.File.Meta.Flags & applyFlagsSupported))
	if want == 0 || now.attrsNow&fat != want {
		return lists
	}
	at.list.flags.mark(at.index)
	if n := len(lists); n == 0 || lists[n-1] != at.list {
		lists = append(lists, at.list)
	}
	return lists
}

// flagsMarked returns the lookup of the marks of files by position, for the
// positions in order as Each gives them.
func flagsMarked(files RestoredFiles) func(i int) bool {
	var lists []*flagMarks // of each list, nil for one without marks
	var ends []int         // the position after each list's last
	set, ok := files.(RestoredSet)
	if !ok {
		set = RestoredSet{files}
	}
	end := 0
	for _, part := range set {
		if part == nil {
			continue
		}
		var m *flagMarks
		if l, ok := part.(*ExtractedList); ok && l != nil {
			m = &l.flags
		}
		end += part.Len()
		lists, ends = append(lists, m), append(ends, end)
	}
	at, start := 0, 0
	return func(i int) bool {
		for at < len(ends) && i >= ends[at] {
			start = ends[at]
			at++
		}
		return at < len(ends) && i >= start && lists[at] != nil && hasMark(lists[at].done, i-start)
	}
}
