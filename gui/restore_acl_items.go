package main

import "pbscommon"

// aclItem is one restored file or folder and the metadata recorded for it.
type aclItem struct {
	path  string
	entry FileMetaEntry
	sddls []string
	file  pbscommon.PXARExtractedFile
}

// aclItems lists what one archive's recorded metadata is put back on, the
// archive's top folder first: files inherit from it.
//
// Entries that were not written are left out, and so is a folder that was
// already there and keeps its own time (an ancestor of the selection, or a
// folder the restore may not overwrite), as in FinishDirs: restoring one file
// must not change the permissions of the folders above it, which on Windows
// also changes what everything else in them inherits.
func aclItems(meta *BackupFileMeta, files []pbscommon.PXARExtractedFile) []aclItem {
	idx := buildFileMetaIndex(meta)
	var top, rest []aclItem
	for _, f := range files {
		if f.Skipped || f.ArchivePath == "" || (f.IsDir && f.Existed && f.KeepOwnTime) {
			continue
		}
		entry, ok := idx[f.ArchivePath]
		if !ok {
			continue
		}
		// An entry that carries its details in the archive's own records
		// gets those from there (the reader applies them): from the side-car
		// only the attributes the archive cannot carry, such as the SELinux
		// label. Older backups have no such records and keep all of them.
		if f.Meta != nil && len(entry.Xattrs) > 0 {
			kept := make(map[string][]byte, len(entry.Xattrs))
			for name, v := range entry.Xattrs {
				if !pbscommon.XattrInArchive(name) {
					kept[name] = v
				}
			}
			entry.Xattrs = kept
		}
		it := aclItem{path: f.Path, entry: entry, sddls: meta.SDDLs, file: f}
		if f.ArchivePath == pbscommon.ArchiveTopPath {
			top = append(top, it)
		} else {
			rest = append(rest, it)
		}
	}
	return append(top, rest...)
}
