//go:build !unix

package pbscommon

// DefaultModes: Windows has no permission bits (the file attributes are left
// out with RestoreChoices.IgnorePermissions instead).
func DefaultModes([]PXARExtractedFile) {}
