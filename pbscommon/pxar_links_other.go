//go:build !unix && !windows

package pbscommon

import "os"

// recordsLinuxKinds: on other systems, hard links are archived as separate
// files and FIFOs, sockets and device nodes are skipped (see
// pxar_links_linux.go, pxar_links_unix.go and pxar_links_windows.go).
const recordsLinuxKinds = false

type devIno struct{ dev, ino uint64 }

func hardlinkKey(path string, info os.FileInfo) (devIno, bool) { return devIno{}, false }

func deviceNumbers(info os.FileInfo) (major, minor uint64) { return 0, 0 }
