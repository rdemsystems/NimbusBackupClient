package pbscommon

import (
	pathpkg "path"
	"strings"
	"sync"
)

// Synology ACLs. On a Synology volume mounted with the "synoacl" option a
// shared folder's permissions are Synology's own (Windows-style) ACLs, not the
// Unix mode: a file or folder in "ACL mode" shows mode 000, its own ACL is the
// extended attribute system.syno_acl_self, and whether it is in ACL mode, has
// its own ACL and inherits are "archive bits" kept by the file system, which
// no extended attribute holds. Any chmod switches an entry out of ACL mode for
// good (Linux mode, ACL gone); creating, chown, utime and user attributes keep
// it. A new file or folder made in an ACL-mode folder starts in ACL mode,
// inheriting.
//
// So a backup on such a volume records each entry's archive bits
// (FileMetaEntry.SynoBits), and a restore onto one leaves an entry that was in
// ACL mode without a chmod, sets its recorded bits and only then writes its
// ACL (DSM ignores the ACL of an entry whose has_ACL bit is off, and refuses it
// on an entry in Linux mode). The Synology calls are behind synoACLSys and are
// made only on such a volume, on x86_64 (filemeta_synosys_linux_amd64.go):
// the numbers are Synology's own system calls, which mean something else, or
// nothing, on any other kernel.

// SynoACLXattr is the extended attribute that holds a file's or folder's own
// Synology ACL.
const SynoACLXattr = "system.syno_acl_self"

// Synology archive bits (FileMetaEntry.SynoBits).
const (
	SynoBitACLMode = 0x200 // is_support_ACL: the entry's permissions are its Synology ACL
	SynoBitHasACL  = 0x100 // has_ACL: the entry has its own ACL (system.syno_acl_self)
	SynoBitInherit = 0x040 // is_inherit: the entry inherits from its folder
	// synoOldOwnACL is what a restore takes the bits of an entry with its own
	// ACL to have been when the backup predates SynoBits: ACL mode, own ACL,
	// inheriting, and the low bits DSM gives a new file.
	synoOldOwnACL = 0x353
)

// synoACLSys is the Synology calls, faked by the tests.
type synoACLSys interface {
	// aclMount reports whether path (which need not exist yet) is on a volume
	// mounted with Synology ACLs where the calls below can be made. Always
	// false except on Linux on x86_64.
	aclMount(path string) bool
	// archiveBits reads the archive bits of a file or folder (SYNOFStat).
	archiveBits(path string, dir bool) (uint32, error)
	// setArchiveBits sets them (SYNOArchiveOverwrite).
	setArchiveBits(path string, dir bool, bits uint32) error
	// setACL writes the entry's own ACL (system.syno_acl_self).
	setACL(path string, acl []byte) error
}

// synoSys is the system's Synology calls (newSynoSys).
var synoSys = newSynoSys()

// synoMount is one line of /proc/self/mountinfo: where it is mounted and
// whether with Synology ACLs.
type synoMount struct {
	point string
	acl   bool
}

// parseMountInfo reads /proc/self/mountinfo's lines: "36 35 98:0 /root
// /mount/point rw,noatime shared:1 - btrfs /dev/x rw,synoacl"
// (parseMountinfoLine). The option is looked for in the file system's own
// options (after "-") and in the mount's.
func parseMountInfo(text string) []synoMount {
	var out []synoMount
	for _, line := range strings.Split(text, "\n") {
		mp, _, super, ok := parseMountinfoLine(line)
		if !ok {
			continue
		}
		acl := hasMountOption(super, "synoacl")
		if f := strings.Fields(line); len(f) > 5 && hasMountOption(f[5], "synoacl") {
			acl = true
		}
		out = append(out, synoMount{point: mp, acl: acl})
	}
	return out
}

func hasMountOption(opts, name string) bool {
	for _, o := range strings.Split(opts, ",") {
		if o == name {
			return true
		}
	}
	return false
}

// onSynoACLMount reports whether path (a Linux path) is on a mount with
// Synology ACLs: the mount whose point is the longest that path is in, the
// later one when two are mounted at the same place (the one on top).
func onSynoACLMount(mounts []synoMount, path string) bool {
	path = pathpkg.Clean(path)
	best, acl := -1, false
	for _, m := range mounts {
		if !pathWithin(path, m.point) || len(m.point) < best {
			continue
		}
		best, acl = len(m.point), m.acl
	}
	return acl
}

// anySynoACL reports whether any mount has Synology ACLs.
func anySynoACL(mounts []synoMount) bool {
	for _, m := range mounts {
		if m.acl {
			return true
		}
	}
	return false
}

// SynoSnapshot reports whether a backup's details come from a Synology
// volume with ACLs: an entry with recorded archive bits, or (an older backup)
// with a Synology ACL. It stops at the first such entry, usually the first.
func SynoSnapshot(meta *BackupFileMeta) bool {
	found := false
	_ = meta.EachEntry(func(e *FileMetaEntry) bool {
		if e.SynoBits != 0 {
			found = true
		} else if _, ok := e.Xattrs[SynoACLXattr]; ok {
			found = true
		}
		return !found
	})
	return found
}

// synoRestore is what a restore needs to know to leave entries in Synology
// ACL mode (PXARReader.SetSynoACL).
type synoRestore struct {
	meta     *BackupFileMeta
	once     sync.Once
	snapshot bool
}

func (s *synoRestore) fromSynology() bool {
	s.once.Do(func() { s.snapshot = SynoSnapshot(s.meta) })
	return s.snapshot
}

// SetSynoACL gives a restore the archive's details (the side-car's part for
// it, may be nil), so that on a Synology volume with ACLs an entry that was in
// ACL mode is not given its mode (KeepACLMode): it stays in ACL mode, and the
// side-car pass sets its recorded archive bits and ACL. Call before Extract*.
func (pr *PXARReader) SetSynoACL(meta *BackupFileMeta) {
	pr.syno = nil
	if meta != nil {
		pr.syno = &synoRestore{meta: meta}
	}
}

// keepACLMode reports whether an entry of recorded mode restored at fullPath
// is left in Synology ACL mode: a mode of 000 (as every entry in ACL mode
// shows), on a volume with Synology ACLs, from a Synology backup. An entry of
// an older backup that only inherited, which has nothing else that tells it
// was in ACL mode, is kept this way too. A mode of 000 in Linux mode, which
// only the recorded bits tell apart, gets its mode in the side-car pass
// (applySynoOS).
func (pr *PXARReader) keepACLMode(mode uint32, fullPath string) bool {
	return pr.syno != nil && mode&0o7777 == 0 && synoSys.aclMount(fullPath) && pr.syno.fromSynology()
}

// synoBitsOf reads the archive bits of a file or folder being backed up,
// when it is on a volume with Synology ACLs (ok false otherwise, and for
// anything that is not a file or folder).
func synoBitsOf(path string, regularOrDir bool, dir bool) (bits uint32, ok bool, err error) {
	if !regularOrDir || !synoSys.aclMount(path) {
		return 0, false, nil
	}
	bits, err = synoSys.archiveBits(path, dir)
	if err != nil {
		return 0, false, err
	}
	return bits, true, nil
}

// synoWanted is the archive bits a restore gives an entry it restored (it:
// the side-car's record and the restored file), and the entry's ACL: the
// recorded bits, or for a backup made before they were recorded, the bits of
// an entry with its own ACL when the entry has one and mode 000. 0 when there
// is nothing to set: not in ACL mode, or an older backup's entry that only
// inherited (it is in ACL mode, inheriting, already: the restore made it in
// a folder in ACL mode and did not chmod it).
func synoWanted(it FileMetaItem) (bits uint32, acl []byte, hasACL bool) {
	acl, hasACL = it.Entry.Xattrs[SynoACLXattr]
	bits = it.Entry.SynoBits
	if bits == 0 && hasACL && it.File.RawMode&0o7777 == 0 {
		bits = synoOldOwnACL
	}
	if bits&SynoBitACLMode == 0 {
		return 0, acl, hasACL
	}
	if !hasACL {
		bits &^= SynoBitHasACL
	}
	return bits, acl, hasACL
}

// synoInACLMode reports whether the side-car records the entry in Synology
// ACL mode (as synoWanted reads it).
func synoInACLMode(it FileMetaItem) bool {
	b, _, _ := synoWanted(it)
	return b != 0
}

// applySynoOS puts a restored entry's Synology archive bits and ACL back
// (filemeta_syno_linux.go; nil elsewhere). It runs in the side-car's second
// pass, before the other extended attributes.
var applySynoOS func(it FileMetaItem, opt FileMetaApplyOptions, n *applyNotes) error
