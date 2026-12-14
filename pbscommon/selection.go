package pbscommon

import (
	"errors"
	"io"
	"slices"
	"strings"
)

// Restoring a selection: which entries it takes, and reading no more of the
// backup than they need.
//
// A pattern can pick tens of thousands of files from all over a backup. Each
// entry is then tested against a set, not against every selected path, and
// the read-ahead is held to the chunks with selected content: without that,
// one pattern that matched 3 MiB of files in a backup of 5 million fetched
// all 4,033 chunks of its content (issue #180).

// pathSelection is the paths a restore takes (NormalizeIncludes), for testing
// many entries against many paths: a test takes as long as the entry's path is
// deep. No paths at all is everything.
type pathSelection struct {
	includes []string
	paths    map[string]selectionMark
}

type selectionMark uint8

const (
	selectedPath  selectionMark = 1 << iota // one of the paths
	aboveSelected                           // a folder on the way to one
)

func newPathSelection(includes []string) *pathSelection {
	s := &pathSelection{includes: includes}
	if len(includes) == 0 {
		return s
	}
	s.paths = make(map[string]selectionMark, len(includes))
	for _, p := range includes {
		s.paths[p] |= selectedPath
		for i := strings.LastIndexByte(p, '/'); i > 0; i = strings.LastIndexByte(p[:i], '/') {
			if s.paths[p[:i]]&aboveSelected != 0 {
				break // and so is every folder above it
			}
			s.paths[p[:i]] |= aboveSelected
		}
	}
	return s
}

// takes reports whether path lies inside the selection: one of its paths or
// something below one. It is false for the folders above, which a restore
// only creates to get there.
func (s *pathSelection) takes(path string) bool {
	if s.paths == nil || s.paths[path]&selectedPath != 0 {
		return true
	}
	for i := strings.LastIndexByte(path, '/'); i > 0; i = strings.LastIndexByte(path[:i], '/') {
		if s.paths[path[:i]]&selectedPath != 0 {
			return true
		}
	}
	return false
}

// matches reports whether path should be extracted: it lies inside the
// selection, or is a folder on the way to it (so that it gets created).
func (s *pathSelection) matches(path string) bool {
	return s.paths == nil || s.paths[path] != 0 || s.takes(path)
}

// selectionOf is newPathSelection keeping the last one made: an extraction, the
// lookup of its paths and their ranges all test against the same, which for
// millions of paths is large. includes must not change afterwards.
func (pr *PXARReader) selectionOf(includes []string) *pathSelection {
	if pr.selection == nil || !slices.Equal(pr.selection.includes, includes) {
		pr.selection = newPathSelection(includes)
	}
	return pr.selection
}

// spanFolder is a folder on the way to a selected path, found through the
// GOODBYE BST.
type spanFolder struct {
	entry PXARTreeEntry
	above *spanFolder // nil in the archive's top folder
	end   int64       // where its span ends, behind its own table
}

// includeSpan is one selected path resolved to its byte span in the (metadata)
// stream, ready for walkRange, and the folder it is in (nil: the top one).
type includeSpan struct {
	start, end int64
	in         *spanFolder
}

func (s *includeSpan) parent() string {
	if s.in == nil {
		return ""
	}
	return s.in.entry.Path
}

// foundSpans is what resolveIncludeSpans found for a selection, or that a path
// of it is not in the archive's tables, kept from limiting the read-ahead to
// the extraction that follows. A lookup that failed to read is not kept: the
// next one may well work, and spare a walk over the whole archive.
type foundSpans struct {
	includes []string
	spans    []includeSpan
	ok       bool
}

// resolveIncludeSpans resolves every include through the GOODBYE BST, after
// dropping includes nested inside another include (their span lies inside
// the outer one's). Spans come back sorted by start. ok is false when any
// include does not resolve; callers then fall back to a full walk.
//
// Each folder on the way is looked up once, however many selected paths are
// in it.
func (pr *PXARReader) resolveIncludeSpans(includes []string) (spans []includeSpan, ok bool) {
	return pr.resolveAndVisit(includes, nil)
}

// resolveAndVisit is resolveIncludeSpans that gives each span to visit (unless
// nil) as it is found, while the metadata around it is still held: what is
// selected all over a large archive is then read once, not once more. After
// ok false the spans given count for nothing.
func (pr *PXARReader) resolveAndVisit(includes []string, visit func(*includeSpan) error) (spans []includeSpan, ok bool) {
	if len(includes) == 0 {
		return nil, false
	}
	if pr.found != nil && slices.Equal(pr.found.includes, includes) {
		for i := range pr.found.spans {
			if visit != nil && visit(&pr.found.spans[i]) != nil {
				return nil, false
			}
		}
		return pr.found.spans, pr.found.ok
	}
	pr.found = nil
	// Each lookup goes from the archive's end down through the tables of the
	// folders on the way. In a classic archive all the files' content is
	// between them, so nothing is read ahead. The metadata of a split one is
	// read ahead where the lookups do follow one another (followReads).
	if r, can := pr.ra.(readAheadControl); can && !pr.IsSplit() {
		defer r.pausePrefetch()()
	}
	sel := pr.selectionOf(includes)
	folders := map[string]*spanFolder{}
	var folderAt func(path string) (*spanFolder, error)
	find := func(path string) (start, end int64, in *spanFolder, err error) {
		dir, name := "", path
		if i := strings.LastIndexByte(path, '/'); i >= 0 {
			dir, name = path[:i], path[i+1:]
		}
		if in, err = folderAt(dir); err != nil {
			return 0, 0, nil, err
		}
		spanEnd := pr.size
		if in != nil {
			spanEnd = in.end
		}
		start, end, err = pr.findChildSpan(spanEnd, name)
		return start, end, in, err
	}
	folderAt = func(path string) (*spanFolder, error) {
		if path == "" {
			return nil, nil
		}
		if f := folders[path]; f != nil {
			return f, nil
		}
		start, end, above, err := find(path)
		if err != nil {
			return nil, err
		}
		e, err := pr.folderEntryAt(start, path)
		if err != nil {
			return nil, err
		}
		f := &spanFolder{entry: e, above: above, end: end}
		folders[path] = f
		return f, nil
	}

	last := ""
	// In the order of their names, which is about that of the archive, so that
	// what is looked up together lies together: ticked or matched paths come
	// in any order, such as all of one depth before the next.
	for _, inc := range slices.Sorted(slices.Values(includes)) {
		if dir := strings.LastIndexByte(inc, '/'); inc == last || dir > 0 && sel.takes(inc[:dir]) {
			continue
		}
		last = inc
		start, end, in, err := find(inc)
		if err != nil {
			if errors.Is(err, errBSTNotFound) {
				pr.found = &foundSpans{includes: includes}
			}
			return nil, false
		}
		spans = append(spans, includeSpan{start: start, end: end, in: in})
		if visit != nil && visit(&spans[len(spans)-1]) != nil {
			return nil, false
		}
	}
	slices.SortFunc(spans, func(a, b includeSpan) int {
		switch {
		case a.start < b.start:
			return -1
		case a.start > b.start:
			return 1
		}
		return 0
	})
	pr.found = &foundSpans{includes: includes, spans: spans, ok: true}
	return spans, true
}

// walkIncludes walks just the selected subtrees when every include resolves
// through the GOODBYE BST, and the whole archive otherwise. reset is called
// before falling back from a span walk that failed partway, so the caller can
// drop what that attempt produced.
func (pr *PXARReader) walkIncludes(cb walkCallback, includes []string, reset func()) error {
	if spans, ok := pr.resolveIncludeSpans(includes); ok {
		if pr.walkSpans(cb, spans) == nil {
			return nil
		}
		if reset != nil {
			reset()
		}
	}
	return pr.walk(cb)
}

func (pr *PXARReader) walkSpans(cb walkCallback, spans []includeSpan) error {
	// The folders on the way to each selection come first, as the full
	// walk hands them over, so a folder the restore has to create gets its
	// recorded permissions too (not 0755: restoring ~/.ssh/id_ed25519 alone
	// left ~/.ssh open to every account). Each once, shallowest first.
	given := map[*spanFolder]bool{nil: true}
	var give func(f *spanFolder) error
	give = func(f *spanFolder) error {
		if given[f] {
			return nil
		}
		if err := give(f.above); err != nil {
			return err
		}
		given[f] = true
		return cb(f.entry, nil)
	}
	for i := range spans {
		if err := give(spans[i].in); err != nil {
			return err
		}
	}
	for i := range spans {
		if err := pr.walkSpan(cb, &spans[i]); err != nil {
			return err
		}
	}
	return nil
}

func (pr *PXARReader) walkSpan(cb walkCallback, s *includeSpan) error {
	return pr.walkRange(cb, s.start, s.end, s.parent(), true)
}

// eachSelectedLazy is EachEntryLazy for the entries of a selection and the
// folders on the way to it. fn may get an entry twice.
func (pr *PXARReader) eachSelectedLazy(includePaths []string, fn func(PXARTreeEntry) error) error {
	includes := NormalizeIncludes(includePaths)
	if len(includes) == 0 {
		return pr.EachEntryLazy(fn)
	}
	prevLazy := pr.lazyPayload
	pr.lazyPayload = true
	defer func() { pr.lazyPayload = prevLazy }()
	sel := pr.selectionOf(includes)
	return pr.walkIncludes(func(e PXARTreeEntry, _ *io.SectionReader) error {
		if !sel.matches(e.Path) {
			return nil
		}
		return fn(e)
	}, includes, nil)
}

// errNoSelection: there is nothing to narrow, the whole archive is restored.
var errNoSelection = errors.New("no selection")

// SelectionRanges returns the byte ranges of the data stream a restore of
// includePaths will read, merged and sorted, and the number of content bytes
// they stand for. For a split archive the data stream is the payload stream:
// the selected files' headers and content, found by walking the metadata
// only, without reading any payload. For a classic archive it is the selected
// subtrees' own spans, which needs every include to resolve through the
// GOODBYE BST (an error otherwise, since only a full read is then certain).
// The restore uses the ranges to bound chunk read-ahead and to size progress.
func (pr *PXARReader) SelectionRanges(includePaths []string) (ranges [][2]int64, selectedBytes int64, err error) {
	includes := NormalizeIncludes(includePaths)
	if len(includes) == 0 {
		return nil, 0, errNoSelection
	}
	if pr.payloadRA == nil {
		spans, ok := pr.resolveIncludeSpans(includes)
		if !ok {
			return nil, 0, errors.New("selection not resolvable through the archive index")
		}
		for _, s := range spans {
			ranges = append(ranges, [2]int64{s.start, s.end})
			selectedBytes += s.end - s.start
		}
		return mergeRanges(ranges), selectedBytes, nil
	}

	prevLazy := pr.lazyPayload
	pr.lazyPayload = true
	defer func() { pr.lazyPayload = prevLazy }()
	sel := pr.selectionOf(includes)
	collect := func(e PXARTreeEntry, _ *io.SectionReader) error {
		if !e.HasPayloadRef || !sel.matches(e.Path) {
			return nil
		}
		selectedBytes += int64(e.Size)
		start, end := int64(e.PayloadOffset), int64(e.PayloadOffset)+16+int64(e.Size)
		// The files of a folder follow one another: one range for all of
		// them, not one each for what may be millions.
		if n := len(ranges); n > 0 && ranges[n-1][1] == start {
			ranges[n-1][1] = end
			return nil
		}
		ranges = append(ranges, [2]int64{start, end})
		return nil
	}
	if _, ok := pr.resolveAndVisit(includes, func(s *includeSpan) error { return pr.walkSpan(collect, s) }); !ok {
		ranges, selectedBytes = nil, 0
		if err := pr.walk(collect); err != nil {
			return nil, 0, err
		}
	}
	return mergeRanges(ranges), selectedBytes, nil
}

// readAheadControl is what a stream read in chunks (DIDXReaderAt) offers to
// steer its read-ahead.
type readAheadControl interface {
	SetPrefetchEnabled(bool)
	LimitPrefetchToRanges([][2]int64) int
	pausePrefetch() (resume func())
	followPrefetch(on bool)
}

// dataReadAhead steers the stream the files' content is in, nil when it is
// not read in chunks.
func (pr *PXARReader) dataReadAhead() readAheadControl {
	data := pr.payloadRA
	if data == nil {
		data = pr.ra
	}
	c, _ := data.(readAheadControl)
	return c
}

// followReads makes both streams read ahead only where the reads do go
// straight on (DIDXReaderAt.followPrefetch), or ends that. It is how a reader
// starts: opening an archive, looking at its first records and listing it pass
// over the files' content. Only an extraction, which knows what it will read,
// has the whole read-ahead.
func (pr *PXARReader) followReads(on bool) {
	for _, ra := range []io.ReaderAt{pr.ra, pr.payloadRA} {
		if c, ok := ra.(readAheadControl); ok {
			c.followPrefetch(on)
		}
	}
}

// SelectedData is what a restore of a selection reads of the stream that holds
// the files' content.
type SelectedData struct {
	Bytes  int64 // content, or the selected spans of a classic archive
	Chunks int   // chunks it is in
	Ranges int   // separate places in the stream
}

// LimitToSelection holds the read-ahead to what a restore of includePaths will
// read, and says how much that is. The extractions do this themselves; a caller
// that wants the figures first (for progress) calls it before one with the same
// paths, and it is not done twice. On an error the read-ahead has no limits;
// the restore works all the same.
func (pr *PXARReader) LimitToSelection(includePaths []string) (SelectedData, error) {
	includes := NormalizeIncludes(includePaths)
	pr.unlimitReadAhead()
	if len(includes) == 0 {
		return SelectedData{}, errNoSelection
	}
	ranges, size, err := pr.SelectionRanges(includes)
	if err != nil {
		pr.unlimitReadAhead()
		return SelectedData{}, err
	}
	out := SelectedData{Bytes: size, Ranges: len(ranges)}
	if data := pr.dataReadAhead(); data != nil {
		out.Chunks = data.LimitPrefetchToRanges(ranges)
	}
	if meta, can := pr.ra.(readAheadControl); can && pr.IsSplit() && pr.found != nil && pr.found.ok {
		parts := make([][2]int64, len(pr.found.spans))
		for i, s := range pr.found.spans {
			parts[i] = [2]int64{s.start, s.end}
		}
		meta.LimitPrefetchToRanges(parts)
	}
	pr.limitedTo = includes
	return out, nil
}

func (pr *PXARReader) unlimitReadAhead() {
	for _, ra := range []io.ReaderAt{pr.ra, pr.payloadRA} {
		if c, ok := ra.(readAheadControl); ok {
			c.SetPrefetchEnabled(true)
		}
	}
	pr.limitedTo = nil
}

// readAheadFor sets the read-ahead for an extraction of includes; the function
// it returns ends that.
func (pr *PXARReader) readAheadFor(includes []string) (done func()) {
	done = func() {
		pr.followReads(true)
		pr.found, pr.selection = nil, nil
	}
	if pr.dataReadAhead() == nil {
		return done
	}
	if len(includes) == 0 {
		if pr.limitedTo != nil {
			pr.unlimitReadAhead()
		}
	} else if !slices.Equal(pr.limitedTo, includes) {
		if _, err := pr.LimitToSelection(includes); err != nil {
			// A path that is not in the archive, or an archive without usable
			// tables: the whole of it is walked, over the content of all the
			// files that are not selected.
			return done
		}
	}
	pr.followReads(false)
	return done
}
