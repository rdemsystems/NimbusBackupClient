package pbscommon

// FileMetaCollector is the platform's metadata collector for a backup walk:
// NTFS ACLs, attributes and creation times on Windows, xattrs and POSIX ACLs
// on Linux, nothing elsewhere. Its result is the side-car blob a GUI restore
// re-applies.
type FileMetaCollector interface {
	MetaCollector
	FinalizeRaw() (*BackupFileMeta, error)
	Stats() (entries, uniqueSDDLs, errors int)
	// StreamStats: alternate data streams recorded with content, recorded by
	// name only, and extended attributes (Windows; zero elsewhere).
	StreamStats() (streams, skipped, eas int)
}

// PendingStreamsOf returns the alternate data streams c noted that are too
// large for the details file (Windows; none elsewhere), for StoreStreams.
func PendingStreamsOf(c FileMetaCollector) []PendingStream {
	if p, ok := c.(interface{ PendingStreams() []PendingStream }); ok {
		return p.PendingStreams()
	}
	return nil
}

// CollectorNotes returns the lines c wants in the backup's log once, such as
// what the account could not capture, or that its temporary file of details
// could not be written (BackupFileMeta.SpillNote); none for most collectors.
func CollectorNotes(c FileMetaCollector) []string {
	var notes []string
	if p, ok := c.(interface{ Notes() []string }); ok {
		notes = p.Notes()
	}
	if p, ok := c.(interface{ spillNote() string }); ok {
		if n := p.spillNote(); n != "" {
			notes = append(notes, n)
		}
	}
	return notes
}

// CloseCollector frees the temporary file of the details c kept on disk, for
// a backup that ends without storing them (an error, a Stop). Not to be
// called once FinalizeRaw handed the details on: they are the same, and
// whoever has them closes them. Closing twice is harmless.
func CloseCollector(c FileMetaCollector) error {
	if p, ok := c.(interface{ closeDetails() error }); ok {
		return p.closeDetails()
	}
	return nil
}
