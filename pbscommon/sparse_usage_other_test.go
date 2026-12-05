//go:build !unix

package pbscommon

import "os"

func diskUsage(os.FileInfo) (int64, bool) { return 0, false }
