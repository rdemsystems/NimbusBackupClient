//go:build darwin && pxarentrymeta

// MERGE NOTE: this file plugs macOS extended attributes into the pxar record
// layer of the parity-linux branch (pxar_entrymeta.go: Xattr, EntryMeta and
// the collectEntryMetaOS / applyXattrsOS hooks). Until that branch is merged
// it is built only with the tag pxarentrymeta; after the merge, change the
// line above to "//go:build darwin".

package pbscommon

import (
	"fmt"
	"os"
	"strings"
)

func init() {
	macXattrsInArchive = true
	collectEntryMetaOS = darwinCollectEntryMeta
	applyXattrsOS = darwinApplyXattrs
	// No applySecurityOS, applyInitialFlagsOS or applyFlagsOS: macOS has no
	// POSIX ACLs, file capabilities or project ids, and its ACL, BSD file
	// flags and birth time travel in the metadata side-car.
}

// darwinCollectEntryMeta records a file's or folder's extended attributes as
// XATTR records, all names (macOS has no namespaces): Finder tags and info,
// the quarantine mark, a resource fork up to the record size. Larger ones go
// in the side-car (collectMacSidecarXattrs).
func darwinCollectEntryMeta(path string, info os.FileInfo, parentDir string) (*EntryMeta, error) {
	if !info.IsDir() && !info.Mode().IsRegular() {
		return nil, nil
	}
	xs, problems, err := readMacXattrs(path)
	if err != nil {
		return nil, err
	}
	m := &EntryMeta{}
	for _, x := range xs {
		if macXattrFitsRecord(x.name, x.value) {
			m.Xattrs = append(m.Xattrs, Xattr{Name: x.name, Value: x.value})
		}
	}
	sortXattrs(m.Xattrs)
	var perr error
	if len(problems) > 0 {
		perr = &EntryMetaProblems{Notes: problems}
	}
	if m.IsZero() {
		return nil, perr
	}
	return m, perr
}

// darwinApplyXattrs sets the recorded attributes. A Linux backup's user.*
// attributes keep their names on macOS; its trusted.* and security.* ones
// mean nothing here and are skipped with a note.
func darwinApplyXattrs(path string, xs []Xattr) []string {
	var notes, names []string
	vals := make(map[string][]byte, len(xs))
	for _, x := range xs {
		if strings.HasPrefix(x.Name, "trusted.") || strings.HasPrefix(x.Name, "security.") {
			notes = append(notes, fmt.Sprintf("extended attribute %s skipped (a Linux system name)", x.Name))
			continue
		}
		names = append(names, x.Name)
		vals[x.Name] = x.Value
	}
	return append(notes, setMacXattrs(path, names, func(n string) []byte { return vals[n] })...)
}
