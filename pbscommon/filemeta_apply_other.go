//go:build !linux && !windows && !darwin && !freebsd && !netbsd && !solaris

package pbscommon

// The side-car's details have nothing to apply here (OpenBSD, which has no
// extended attributes or ACLs): the other systems have theirs
// (filemeta_apply_<os>.go, filemeta_apply_bsdsol.go).

func ApplySidecarSecurity(string, FileMetaEntry, []string, FileMetaApplyOptions) error { return nil }

func ApplyCreationTime(string, int64) error { return nil }

func applyEntryCreationTime(string, FileMetaEntry) error { return nil }

func ApplyFileAttributes(string, uint32) {}

func ApplyLinkAttributes(string, uint32) {}
