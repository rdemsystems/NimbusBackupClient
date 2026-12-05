//go:build !unix

package pbscommon

import "os"

// recordsLinuxKinds: on Windows, hard links are archived as separate files and
// FIFOs, sockets and device nodes are skipped (see pxar_links_linux.go and
// pxar_links_unix.go).
const recordsLinuxKinds = false

type devIno struct{ dev, ino uint64 }

func hardlinkKey(info os.FileInfo) (devIno, bool) { return devIno{}, false }

func deviceNumbers(info os.FileInfo) (major, minor uint64) { return 0, 0 }
