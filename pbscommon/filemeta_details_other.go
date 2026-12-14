//go:build !windows

package pbscommon

// The Windows-only details (short names, object IDs, the case-sensitive and
// encrypted folder flags) have nothing to apply on other systems.

// DirInitFor: no case-sensitive folder flag to put back here.
func DirInitFor(meta *BackupFileMeta) func(archivePath, osPath string) string { return nil }

type shortNames struct{}

func newShortNames(res *FileMetaApplyResult) *shortNames { return nil }

func (s *shortNames) finish() {}

func applyDetails(it FileMetaItem, opt FileMetaApplyOptions, res *FileMetaApplyResult, names *shortNames) {
}
