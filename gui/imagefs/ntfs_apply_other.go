//go:build !windows

package imagefs

import (
	"io"
	"os"
	"strings"
)

// Off Windows an NTFS file's permissions, streams, extended attributes,
// attributes and creation time have nowhere to go; only a symbolic link with
// a relative target can be made.

func osSetCompression(f *os.File) error { return nil }

// osSetSparse: a seek past zeros leaves a hole here anyway.
func osSetSparse(f *os.File) error { return nil }

func osSetDirCompression(path string) error { return nil }

func osSetAttrs(path string, attrs uint32) error { return nil }

func osSetTimes(path string, created, mtime int64) error { return nil }

func osWriteStream(dest, name string, src io.Reader, b []byte) error { return nil }

func osSetEAs(path string, eas []EA) error { return nil }

func osSetSecurity(dest string, sd []byte, c MetaChoices, isLink bool) (bool, bool, error) {
	return false, false, nil
}

// osMakeLink makes a link of a Windows volume where it can mean the same: a
// symbolic link whose target is relative. A junction, and a link to an
// absolute path of the Windows computer, are left out with the reason.
func osMakeLink(dest string, e Entry, lk NTFSLink, overwrite bool) (reason string, expected bool) {
	t := lk.Target()
	switch {
	case lk.Junction:
		return "junction (a Windows folder link) not made on this system", true
	case !lk.Relative || strings.HasPrefix(t, `\`) || (len(t) > 1 && t[1] == ':'):
		return "symbolic link to " + t + ", an absolute path of a Windows computer, not made on this system", true
	}
	if _, err := os.Lstat(dest); err == nil && overwrite {
		_ = os.Remove(dest)
	}
	if err := os.Symlink(strings.ReplaceAll(t, `\`, "/"), dest); err != nil {
		return "symbolic link to " + t + " not created: " + err.Error(), false
	}
	return "", false
}
