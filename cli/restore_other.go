//go:build !unix

package main

import "pbscommon"

// defaultModes: Windows has no permission bits (the attributes are left out
// with -ignore-permissions instead).
func defaultModes([]pbscommon.PXARExtractedFile) {}
