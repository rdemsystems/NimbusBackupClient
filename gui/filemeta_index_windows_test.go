//go:build windows

package main

// buildFileMetaIndex turns a BackupFileMeta's Entries slice into a
// path->entry lookup, for the tests that look an entry up by its path (the
// restore itself uses pbscommon.FileMetaItems).
func buildFileMetaIndex(meta *BackupFileMeta) map[string]FileMetaEntry {
	if meta == nil {
		return nil
	}
	idx := make(map[string]FileMetaEntry, len(meta.Entries))
	for _, e := range meta.Entries {
		idx[e.Path] = e
	}
	return idx
}
