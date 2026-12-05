//go:build !windows

package pbscommon

import "os"

// EnableBackupPrivilege is the Windows backup privilege; elsewhere there is
// nothing to switch on.
func EnableBackupPrivilege() bool { return false }

// BackupPrivilegeActive is always false away from Windows.
func BackupPrivilegeActive() bool { return false }

func openPlain(path string) (*os.File, error) { return os.Open(path) }

func readDirSource(path string) ([]os.DirEntry, error) { return os.ReadDir(path) }
