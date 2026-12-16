package pbscommon

import (
	"os"
	pathpkg "path"
	"path/filepath"
	"strings"
	"sync"
)

// Synology ACLs. On a Synology volume mounted with the "synoacl" option a
// shared folder's permissions are Synology's own (Windows-style) ACLs, not the
// Unix mode: a file or folder in "ACL mode" shows mode 000, its own ACL is the
// extended attribute system.syno_acl_self, and whether it is in ACL mode, has
// its own ACL and inherits are "archive bits" kept by the file system, which
// no extended attribute holds. Any chmod switches an entry out of ACL mode
// (Linux mode, ACL gone); creating, chown, utime and user attributes keep it,
// and setting the archive bits again puts it back. A new file or folder made
// in an ACL-mode folder starts in ACL mode, inheriting.
//
// So a backup on such a volume records each entry's archive bits
// (FileMetaEntry.SynoBits), and a restore onto one leaves an entry that was in
// ACL mode without a chmod when the folder it lands in is in ACL mode too,
// sets its recorded bits and only then writes its ACL (DSM ignores the ACL of
// an entry whose has_ACL bit is off, and refuses it on an entry in Linux
// mode). The Synology calls are behind synoACLSys and are made only on such a
// volume, on x86_64 (filemeta_synosys_linux_amd64.go), once a first call on
// the volume answered as expected: the numbers are Synology's own system
// calls, which mean something else, or nothing, on any other kernel. On other
// processors a volume with the option is recognised (mountinfo only) but no
// call is made.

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
	// synoNewEntry is the bits DSM gives a new file or folder made in a folder
	// in ACL mode: ACL mode, inheriting, no ACL of its own.
	synoNewEntry = 0x253
)

// synoState is what a path's volume is to the Synology calls: not a volume
// with Synology ACLs (synoNone), one where the calls can be made (synoOK),
// one where the first call did not answer as expected (synoUnsupported), or
// one on a processor whose calls are not known (synoOtherCPU).
type synoState int

const (
	synoNone synoState = iota
	synoOK
	synoUnsupported
	synoOtherCPU
)

// synoACLSys is the Synology calls, faked by the tests.
type synoACLSys interface {
	// mountState says what path's volume (path need not exist yet) is, and
	// where that volume is mounted. synoOK only on Linux on x86_64.
	mountState(path string) (synoState, string)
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

// synoMountOf finds the mount path (a Linux path, symbolic links resolved) is
// on: the one whose point is the longest that path is in, the later one when
// two are mounted at the same place (the one on top). acl says whether it has
// Synology ACLs.
func synoMountOf(mounts []synoMount, path string) (point string, acl bool) {
	path = pathpkg.Clean(path)
	best := -1
	for _, m := range mounts {
		if !pathWithin(path, m.point) || len(m.point) < best {
			continue
		}
		best, point, acl = len(m.point), m.point, m.acl
	}
	return point, acl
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

// resolveExisting resolves the symbolic links of path's longest part that
// exists (DSM's /var/services/homes and others point into /volume1), the rest
// added back as it is.
func resolveExisting(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	p, rest := filepath.Clean(path), ""
	for {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(r, rest)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return filepath.Join(p, rest)
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

// SynoSnapshot reports whether a backup's details come from a Synology
// volume with ACLs: an entry with recorded archive bits, or (an older backup)
// with a Synology ACL. It stops at the first such entry, usually the first.
func SynoSnapshot(meta *BackupFileMeta) bool {
	found := false
	if meta == nil {
		return false
	}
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

// synoRecorded tells, once, whether a backup recorded archive bits at all
// (any entry has them): in one that did, an entry without them had its bits
// not read, and is not taken for one of an older backup.
type synoRecorded struct {
	meta *BackupFileMeta
	once sync.Once
	yes  bool
}

func (s *synoRecorded) any() bool {
	if s == nil || s.meta == nil {
		return false
	}
	s.once.Do(func() {
		_ = s.meta.EachEntry(func(e *FileMetaEntry) bool {
			s.yes = e.SynoBits != 0
			return !s.yes
		})
	})
	return s.yes
}

// synoRestore is what a restore needs to know to leave entries in Synology
// ACL mode (PXARReader.SetSynoACL).
type synoRestore struct {
	meta     *BackupFileMeta
	once     sync.Once
	snapshot bool

	mu      sync.Mutex
	parents map[string]bool // folder -> in ACL mode
}

func (s *synoRestore) fromSynology() bool {
	s.once.Do(func() { s.snapshot = SynoSnapshot(s.meta) })
	return s.snapshot
}

// synoParentsKept is how many folders synoRestore remembers.
const synoParentsKept = 4096

// parentInACLMode reports whether the folder dir is in Synology ACL mode
// (its archive bits), remembered for the next entry in it.
func (s *synoRestore) parentInACLMode(dir string) bool {
	s.mu.Lock()
	in, ok := s.parents[dir]
	s.mu.Unlock()
	if ok {
		return in
	}
	bits, err := synoSys.archiveBits(dir, true)
	in = err == nil && bits&SynoBitACLMode != 0
	s.mu.Lock()
	if s.parents == nil || len(s.parents) >= synoParentsKept {
		s.parents = map[string]bool{}
	}
	s.parents[dir] = in
	s.mu.Unlock()
	return in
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
// shows), on a volume with Synology ACLs where the calls work, from a Synology
// backup, and the folder it is restored into is in ACL mode, so that the entry
// was made in ACL mode, inheriting. Anything else gets its mode as recorded;
// the side-car pass then sets the recorded bits, which put a 000 entry made in
// a folder in Linux mode into ACL mode after all. An entry of an older backup
// that only inherited, which has nothing else that tells it was in ACL mode,
// is kept this way too. A mode of 000 in Linux mode, which only the recorded
// bits tell apart, gets its mode in the side-car pass (applySynoOS).
func (pr *PXARReader) keepACLMode(mode uint32, fullPath string) bool {
	if pr.syno == nil || mode&0o7777 != 0 {
		return false
	}
	if st, _ := synoSys.mountState(fullPath); st != synoOK || !pr.syno.fromSynology() {
		return false
	}
	return pr.syno.parentInACLMode(filepath.Dir(fullPath))
}

// synoPlan is what a restore does for one entry's Synology permissions: the
// archive bits to set (0 for none), the ACL to write after them, and, when
// set, why what was recorded cannot be put back exactly (the entry is counted
// as not put back).
type synoPlan struct {
	bits     uint32
	acl      []byte
	writeACL bool
	missing  string
}

// synoWanted is what a restore gives an entry it restored (it: the side-car's
// record and the restored file).
//
// The recorded bits; in a backup made before they were recorded, an entry
// with its own ACL and mode 000 is taken to have had synoOldOwnACL, one
// without only inherited (nothing to set: the restore made it in ACL mode,
// inheriting, already). In a backup that recorded bits, an entry without them
// had them not read: nothing is set, so it keeps what it was made with (an
// entry of mode 000 made in a folder in ACL mode inherits from it), and if it
// had its own ACL, that is reported as not put back. Bits that say the entry
// has its own ACL when the backup has none (it could not be read) set it to
// inherit instead (synoNewEntry), which never leaves a folder with neither,
// and that is reported too. Nothing for an entry in Linux mode.
func synoWanted(it FileMetaItem) synoPlan {
	acl, hasACL := it.Entry.Xattrs[SynoACLXattr]
	bits := it.Entry.SynoBits
	if bits == 0 {
		if it.synoRec.any() {
			if hasACL && it.File.RawMode&0o7777 == 0 {
				return synoPlan{missing: "its Synology archive bits were not read at backup, so its own Synology ACL is not put back; it inherits"}
			}
			return synoPlan{}
		}
		if hasACL && it.File.RawMode&0o7777 == 0 {
			bits = synoOldOwnACL
		}
	}
	if bits&SynoBitACLMode == 0 {
		return synoPlan{}
	}
	if bits&SynoBitHasACL != 0 && !hasACL {
		return synoPlan{bits: synoNewEntry, missing: "its own Synology ACL is not in the backup (it could not be read), so it inherits instead"}
	}
	return synoPlan{bits: bits, acl: acl, writeACL: hasACL}
}

// synoProbeSane reports whether a first SYNOFStat answer looks like archive
// bits: something set, nothing above the low 16 bits, and ACL mode only on
// a folder that shows mode 000 (as every entry in ACL mode does).
func synoProbeSane(bits uint32, mode os.FileMode) bool {
	if bits == 0 || bits>>16 != 0 {
		return false
	}
	return bits&SynoBitACLMode == 0 || mode.Perm() == 0
}

// applySynoOS puts a restored entry's Synology archive bits and ACL back
// (filemeta_syno_linux.go; nil elsewhere). It runs in the side-car's second
// pass, before the other extended attributes.
var applySynoOS func(it FileMetaItem, opt FileMetaApplyOptions, n *applyNotes) error
