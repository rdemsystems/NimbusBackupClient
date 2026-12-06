package pbscommon

import (
	"fmt"
	"runtime"
	"strings"
)

// Two names that differ only in case (a.txt and A.txt) can both exist in a
// case-sensitive folder (a Linux or macOS backup, or a Windows folder with the
// case-sensitive flag), but not in an ordinary Windows folder: the second file
// would silently take the place of the first, or be taken for it. A restore
// that meets such a pair reports the second as failed, with the reason, instead
// of leaving it out as "already there and kept".

// caseFolds reports whether this system may treat names that differ only in
// case as one (an ordinary NTFS folder does).
const caseFolds = runtime.GOOS == "windows"

// caseClash says why the file about to be written at fullPath cannot be, when
// another file this restore wrote (noteCaseName) differs from it only in case
// and the folder holding them is not case sensitive: "" when there is no
// clash. Called from the walk, never from a worker.
func (pr *PXARReader) caseClash(fullPath string) string {
	if !caseFolds || pr.caseNames == nil {
		return ""
	}
	first, ok := pr.caseNames[strings.ToLower(fullPath)]
	if !ok || first == fullPath {
		return ""
	}
	dir, written, this := caseDifference(first, fullPath)
	if dirCaseSensitive(OSPath(dir)) {
		return "" // two different files there
	}
	// The name that cannot be restored first, then the one already written.
	return fmt.Sprintf("%s and %s differ only in case and this folder is not case-sensitive: restore one of them to another folder, or make the folder case-sensitive first with fsutil file setCaseSensitiveInfo %s enable", this, written, dir)
}

// noteCaseName records that this restore is about to write fullPath.
func (pr *PXARReader) noteCaseName(fullPath string) {
	if !caseFolds {
		return
	}
	if pr.caseNames == nil {
		pr.caseNames = make(map[string]string)
	}
	k := strings.ToLower(fullPath)
	if _, ok := pr.caseNames[k]; !ok {
		pr.caseNames[k] = fullPath
	}
}

// caseDifference finds where two paths that differ only in case first differ:
// the folder holding that name (the same in both) and the two spellings.
func caseDifference(p, q string) (dir, a, b string) {
	split := func(s string) []string {
		return strings.FieldsFunc(s, func(r rune) bool { return r == '\\' || r == '/' })
	}
	ps, qs := split(p), split(q)
	sep := `\`
	if !strings.Contains(p, `\`) {
		sep = "/"
	}
	for i := 0; i < len(ps) && i < len(qs); i++ {
		if ps[i] != qs[i] {
			prefix := strings.TrimSuffix(p, strings.Join(ps[i:], sep))
			prefix = strings.TrimRight(prefix, `\/`)
			if prefix == "" {
				prefix = sep
			}
			return prefix, ps[i], qs[i]
		}
	}
	return p, p, q
}
