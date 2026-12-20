package main

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// finalPath is the existing file or folder p as Windows reaches it: every
// symbolic link and junction followed (filepath.EvalSymlinks has not
// followed junctions since Go 1.23), short (8.3) names made long and the
// capitals as they are on disk. p is opened through os, as os.Lstat and the
// writes of the web page's folder calls are given it, so the name Windows
// is handed is the same for the check and the write (a plain path loses a
// dot or space at the end of a name; the \\?\ form keeps it). It opens p, so
// call it only for a way the link check has allowed.
func finalPath(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := windows.Handle(f.Fd())
	const volumeNameDOS = 0
	buf := make([]uint16, 512)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), volumeNameDOS)
		if err != nil {
			return "", err
		}
		if int(n) < len(buf) {
			return filepath.Clean(plainPath(windows.UTF16ToString(buf[:n]))), nil
		}
		buf = make([]uint16, n+1)
	}
}
