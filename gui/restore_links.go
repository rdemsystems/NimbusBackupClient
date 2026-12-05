package main

import (
	"fmt"
	"os"

	"pbscommon"
)

// linkInfoFor returns the lookup a restore uses to make each Windows link
// again as the kind it was, from one archive's metadata record (nil when the
// record has no links: older backups, other systems).
func linkInfoFor(meta *BackupFileMeta) func(string) *pbscommon.LinkMeta {
	if meta == nil {
		return nil
	}
	links := map[string]*pbscommon.LinkMeta{}
	for i := range meta.Entries {
		if l := meta.Entries[i].Link; l != nil {
			links[meta.Entries[i].Path] = l
		}
	}
	if len(links) == 0 {
		return nil
	}
	return func(p string) *pbscommon.LinkMeta { return links[p] }
}

// linkNoteLimit is how many links a restore to another place names in its
// log; the count covers all of them.
const linkNoteLimit = 50

// logLinksKeptTargets notes, for a restore to another place, that links keep
// the targets they were recorded with: an absolute one still points where it
// pointed on the original computer, not into the restored copy.
func logLinksKeptTargets(files []pbscommon.PXARExtractedFile) {
	n := 0
	for _, f := range files {
		if f.Skipped || f.Mode&os.ModeSymlink == 0 {
			continue
		}
		n++
		if n <= linkNoteLimit {
			kind := "link"
			if f.LinkKind == pbscommon.LinkKindJunction {
				kind = "junction"
			}
			writeBackupLog(fmt.Sprintf("Note: %s %s restored pointing to %s, as recorded", kind, f.Path, f.LinkTarget))
		}
	}
	if n > 0 {
		writeBackupLog(fmt.Sprintf("Note: %d link(s) restored to a new place keep their recorded targets; a target given as a full path still points to the original place, not into the restored copy", n))
	}
}

// isLinkItem reports whether a metadata item is a link the restore made.
func isLinkItem(it aclItem) bool {
	return it.entry.Link != nil || it.file.Mode&os.ModeSymlink != 0
}
