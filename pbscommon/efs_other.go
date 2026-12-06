//go:build !windows

package pbscommon

import (
	"errors"
	"os"
)

// Away from Windows nothing is encrypted with EFS and no file is sparse or
// compressed the NTFS way; a raw EFS export in an archive is written as
// "<name>.efs" (see efs_restore.go).

var errEFSWindowsOnly = errors.New("an encrypted (EFS) file can only be recreated by a restore on Windows, onto an NTFS drive")

func isEFSInfo(info os.FileInfo) bool { return false }

type efsSpool struct{ Size int64 }

func exportEFSSpool(path string) (*efsSpool, error) { return nil, errEFSWindowsOnly }

func (s *efsSpool) Read(p []byte) (int, error) { return 0, errEFSWindowsOnly }

func (s *efsSpool) Close() error { return nil }

func importEFSFile(rawPath, dst string) error { return errEFSWindowsOnly }

func efsCertWarning(path string) string { return "" }

func markSparse(f *os.File) bool { return false }

// ApplyCompression is NTFS compression, Windows only.
func ApplyCompression(path string) (bool, error) { return false, nil }

// efsRawSum is Windows only: the size and SHA-256 of an encrypted file's raw export.
func efsRawSum(path string) (int64, []byte, error) {
	return 0, nil, errors.New("not supported on this system")
}

// ClearCompression is NTFS compression, Windows only.
func ClearCompression(path string) (bool, error) { return false, nil }
