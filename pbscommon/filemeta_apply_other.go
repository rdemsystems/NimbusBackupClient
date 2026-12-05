//go:build !linux && !windows

package pbscommon

// The side-car's details have no apply here yet: Linux and Windows have
// theirs (filemeta_apply_linux.go, filemeta_apply_windows.go).

func applyXattrs(string, map[string][]byte, bool, bool) error { return nil }

func applyCreationTime(string, int64) error { return nil }

func applyFileAttrs(string, uint32) {}

func applySecurity(string, FileMetaEntry, []string) error { return errNoSecurity }
