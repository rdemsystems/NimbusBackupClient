//go:build darwin

package pbscommon

import (
	"errors"
	"fmt"
	"sort"

	"golang.org/x/sys/unix"
)

// macOS extended attributes: Finder tags (com.apple.metadata:_kMDItemUserTags),
// Finder info, the resource fork (com.apple.ResourceFork), the quarantine
// mark (com.apple.quarantine, kept on purpose) and any others. macOS names
// have no namespace prefix. Links are never followed. The internals of a
// file the file system keeps compressed (com.apple.decmpfs and its resource
// fork) are not listed by the system, so they are neither read nor written:
// the restored content is plain.
//
// Attributes go in the archive as pxar XATTR records once the record layer
// is wired up for macOS (pxar_entrymeta_darwin.go sets macXattrsInArchive);
// an attribute too large for a record (pxar MAX_XATTR_LEN: a 255-byte name,
// NUL and 64 KiB of value), such as a big resource fork, and every attribute
// while the records are not wired up, goes in the metadata side-car instead
// (FileMetaEntry.MacXattrs), up to MaxStreamBytes each and
// MaxStreamBytesTotal per archive; larger ones are named in MacXattrsLeft.

// macXattrsInArchive is set when pxar records carry macOS attributes.
var macXattrsInArchive bool

// macXattrRecordMax is the largest XATTR record content (name, NUL, value)
// the official pxar decoder accepts (pxar util::MAX_XATTR_LEN).
const macXattrRecordMax = 255 + 1 + 65536

// macXattrFitsRecord reports whether an attribute can travel in an XATTR record.
func macXattrFitsRecord(name string, value []byte) bool {
	return len(name) <= 255 && len(name)+1+len(value) <= macXattrRecordMax
}

type macXattr struct {
	name  string
	value []byte
}

// readMacXattrs returns path's extended attributes sorted by name. problems
// names those that could not be read; err is set when none could be listed.
func readMacXattrs(path string) (xs []macXattr, problems []string, err error) {
	size, err := unix.Llistxattr(path, nil)
	if err != nil {
		if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EPERM) {
			return nil, nil, nil
		}
		return nil, nil, err
	}
	if size == 0 {
		return nil, nil, nil
	}
	var buf []byte
	for {
		buf = make([]byte, size+256)
		n, err := unix.Llistxattr(path, buf)
		if errors.Is(err, unix.ERANGE) {
			size *= 2
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		buf = buf[:n]
		break
	}
	start := 0
	for i, b := range buf {
		if b != 0 {
			continue
		}
		name := string(buf[start:i])
		start = i + 1
		if name == "" {
			continue
		}
		v, gerr := getMacXattr(path, name)
		switch {
		case gerr == nil:
			xs = append(xs, macXattr{name, v})
		case errors.Is(gerr, unix.ENOATTR):
			// removed while being read
		default:
			problems = append(problems, fmt.Sprintf("extended attribute %s not readable: %v", name, gerr))
		}
	}
	sort.SliceStable(xs, func(i, j int) bool { return xs[i].name < xs[j].name })
	return xs, problems, nil
}

func getMacXattr(path, name string) ([]byte, error) {
	for tries := 0; tries < 4; tries++ {
		n, err := unix.Lgetxattr(path, name, nil)
		if err != nil {
			return nil, err
		}
		buf := make([]byte, n)
		m, err := unix.Lgetxattr(path, name, buf)
		if errors.Is(err, unix.ERANGE) {
			continue // grew in between
		}
		if err != nil {
			return nil, err
		}
		return buf[:m], nil
	}
	return nil, unix.ERANGE
}

// setMacXattrs sets the attributes on path (not following a link) and
// returns notes on those it could not set.
func setMacXattrs(path string, names []string, value func(string) []byte) []string {
	var notes []string
	for _, n := range names {
		if err := unix.Lsetxattr(path, n, value(n), 0); err != nil {
			if errors.Is(err, unix.ENOTSUP) {
				return append(notes, "extended attributes not restored: the file system does not support them")
			}
			notes = append(notes, fmt.Sprintf("extended attribute %s not restored: %v", n, err))
		}
	}
	return notes
}

// ApplyMacSidecarXattrs sets the attributes the side-car holds for an entry
// (FileMetaEntry.MacXattrs) and puts the modification time back, since
// writing a resource fork can change it. It returns notes on what was not set.
func ApplyMacSidecarXattrs(path string, xs map[string][]byte) []string {
	if len(xs) == 0 {
		return nil
	}
	var st unix.Stat_t
	statErr := unix.Lstat(path, &st)
	names := make([]string, 0, len(xs))
	for n := range xs {
		names = append(names, n)
	}
	sort.Strings(names)
	notes := setMacXattrs(path, names, func(n string) []byte { return xs[n] })
	if statErr == nil {
		ts := []unix.Timespec{st.Atim, st.Mtim}
		_ = unix.UtimesNanoAt(unix.AT_FDCWD, path, ts, unix.AT_SYMLINK_NOFOLLOW)
	}
	return notes
}

// collectMacSidecarXattrs fills e.MacXattrs and e.MacXattrsLeft from xs:
// the attributes that do not go in the archive. budget is what the archive's
// side-car may still take; it is reduced by what is recorded.
func collectMacSidecarXattrs(e *FileMetaEntry, xs []macXattr, budget *int64) {
	for _, x := range xs {
		if macXattrsInArchive && macXattrFitsRecord(x.name, x.value) {
			continue
		}
		if int64(len(x.value)) > MaxStreamBytes || int64(len(x.value)) > *budget {
			e.MacXattrsLeft = append(e.MacXattrsLeft, x.name)
			continue
		}
		if e.MacXattrs == nil {
			e.MacXattrs = make(map[string][]byte)
		}
		e.MacXattrs[x.name] = x.value
		*budget -= int64(len(x.value))
	}
}
