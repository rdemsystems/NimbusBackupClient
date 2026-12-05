//go:build !unix

package pbscommon

import (
	"fmt"
	"runtime"
)

// extractSpecial: FIFOs, sockets and device nodes recorded on a Unix system
// are not created on Windows; the restore says so and carries on.
func (pr *PXARReader) extractSpecial(e PXARTreeEntry, fullPath string, overwrite bool) PXARExtractedFile {
	return PXARExtractedFile{Path: fullPath, Skipped: true, Expected: true,
		SkipReason: fmt.Sprintf("%s not restored: Linux FIFOs, sockets and device nodes cannot be created on %s", specialName(e.Mode), runtime.GOOS)}
}
