package pbscommon

import (
	"fmt"
	"sort"
	"strings"
)

// macOS details recorded in the metadata side-car (FileMetaEntry.MacACL,
// Flags, Created and CreatedNs). The helpers here have no system calls, so
// they build and are tested on every platform; the reading and applying is
// in filemeta_mac_darwin.go.

// HasMacACL reports whether text, in the form of acl_to_text(3), holds at
// least one entry (a bare "!#acl 1" header is an empty ACL).
func HasMacACL(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "!#acl") {
			return true
		}
	}
	return false
}

// BSD file flags (chflags(2), <sys/stat.h> on macOS).
const (
	UFNodump     = 0x00000001 // UF_NODUMP: do not dump
	UFImmutable  = 0x00000002 // UF_IMMUTABLE: "uchg", no changes at all
	UFAppend     = 0x00000004 // UF_APPEND: "uappnd", writes may only append
	UFOpaque     = 0x00000008 // UF_OPAQUE: opaque folder for union mounts
	UFCompressed = 0x00000020 // UF_COMPRESSED: content kept compressed by the file system
	UFTracked    = 0x00000040 // UF_TRACKED: document id tracking (set by the system)
	UFDatavault  = 0x00000080 // UF_DATAVAULT: needs an entitlement
	UFHidden     = 0x00008000 // UF_HIDDEN: hidden in Finder
	SFArchived   = 0x00010000 // SF_ARCHIVED: archived (root only)
	SFImmutable  = 0x00020000 // SF_IMMUTABLE: "schg" (root only)
	SFAppend     = 0x00040000 // SF_APPEND: "sappnd" (root only)
)

// MacUserFlags are the recorded flags any owner may set again. The rest of
// the user range is set by the system and never put back: UF_COMPRESSED
// would mark the plain content a restore writes as compressed, UF_TRACKED
// belongs to the system's document ids and UF_DATAVAULT needs an entitlement.
const MacUserFlags = UFNodump | UFImmutable | UFAppend | UFOpaque | UFHidden

// MacRootFlags are the recorded system flags a restore run as root puts back.
// SF_RESTRICTED, SF_NOUNLINK, SF_FIRMLINK and SF_DATALESS belong to the
// system (System Integrity Protection, iCloud placeholders) and are left out.
const MacRootFlags = SFArchived | SFImmutable | SFAppend

// MacRestorableFlags returns the part of recorded flags a restore puts back,
// and the part it leaves out (system flags, and root's flags when the restore
// is not run as root).
func MacRestorableFlags(recorded uint32, root bool) (apply, left uint32) {
	mask := uint32(MacUserFlags)
	if root {
		mask |= MacRootFlags
	}
	return recorded & mask, recorded &^ mask
}

// MacFlagNames names flags the way ls -lO and chflags do ("uchg,hidden").
func MacFlagNames(flags uint32) string {
	names := []struct {
		bit  uint32
		name string
	}{
		{UFNodump, "nodump"}, {UFImmutable, "uchg"}, {UFAppend, "uappnd"}, {UFOpaque, "opaque"},
		{UFCompressed, "compressed"}, {UFTracked, "tracked"}, {UFDatavault, "datavault"},
		{UFHidden, "hidden"}, {SFArchived, "arch"}, {SFImmutable, "schg"}, {SFAppend, "sappnd"},
	}
	var out []string
	for _, n := range names {
		if flags&n.bit != 0 {
			out = append(out, n.name)
			flags &^= n.bit
		}
	}
	if flags != 0 {
		out = append(out, fmt.Sprintf("0x%x", flags))
	}
	return strings.Join(out, ",")
}

// filetimeEpoch is 1970-01-01 as a FILETIME (100 ns ticks since 1601-01-01).
const filetimeEpoch = 116444736000000000

// UnixNanoToCreated turns a birth time in nanoseconds since 1970 into
// FileMetaEntry's Created (a FILETIME) and CreatedNs (the nanoseconds below
// Created's 100 ns unit, 0 to 99).
func UnixNanoToCreated(ns int64) (created int64, rest uint32) {
	ticks, r := ns/100, ns%100
	if r < 0 {
		ticks, r = ticks-1, r+100
	}
	return ticks + filetimeEpoch, uint32(r)
}

// CreatedToUnixNano is the reverse of UnixNanoToCreated.
func CreatedToUnixNano(created int64, rest uint32) int64 {
	return (created-filetimeEpoch)*100 + int64(rest%100)
}

// MacOnlyDetails names what of entry only a restore on macOS puts back, for
// the note a restore on another system writes ("" when there is nothing).
func MacOnlyDetails(e FileMetaEntry) string {
	var parts []string
	if HasMacACL(e.MacACL) {
		parts = append(parts, "ACL")
	}
	if f, _ := MacRestorableFlags(e.Flags, true); f != 0 {
		parts = append(parts, "file flags "+MacFlagNames(f))
	}
	if len(e.MacXattrs) > 0 {
		parts = append(parts, fmt.Sprintf("%d extended attributes kept in the metadata (%s)", len(e.MacXattrs), strings.Join(sortedKeys(e.MacXattrs), ", ")))
	}
	return strings.Join(parts, ", ")
}

func sortedKeys(m map[string][]byte) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
