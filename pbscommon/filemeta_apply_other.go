//go:build !linux && !windows && !darwin

package pbscommon

// The side-car's details have nothing to apply here (the BSDs, Solaris):
// Windows, Linux and macOS have theirs (filemeta_apply_<os>.go).

func ApplySidecarSecurity(string, FileMetaEntry, []string, FileMetaApplyOptions) error { return nil }

func ApplyCreationTime(string, int64) error { return nil }

func applyEntryCreationTime(string, FileMetaEntry) error { return nil }

func ApplyFileAttributes(string, uint32) {}

func ApplyLinkAttributes(string, uint32) {}
