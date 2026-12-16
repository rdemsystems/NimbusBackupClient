package pbscommon

import (
	"hash/fnv"
	"os"
	pathpkg "path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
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
// (FileMetaEntry.SynoBits), and a restore onto one leaves an entry that only
// inherited without a chmod when the folder it lands in is in ACL mode too,
// closes any other at once (synoDecide), then sets the recorded bits and only
// then writes the ACL (DSM ignores the ACL of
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
// one where the first call did not answer as expected (synoUnsupported), one
// where nothing could be opened to try a first call yet (synoUnknown, tried
// again later), or one on a processor whose calls are not known
// (synoOtherCPU).
type synoState int

const (
	synoNone synoState = iota
	synoOK
	synoUnsupported
	synoUnknown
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
	synoScans.Add(1)
	_ = meta.EachEntry(func(e *FileMetaEntry) bool {
		found = e.SynoBits != 0 || hasSynoACL(e)
		return !found
	})
	return found
}

// synoScans counts the passes over a backup's details made for Synology
// permissions, for the tests: a restore that is not onto a Synology volume
// with ACLs must make none.
var synoScans atomic.Int64

func hasSynoACL(e *FileMetaEntry) bool {
	_, ok := e.Xattrs[SynoACLXattr]
	return ok
}

// synoOnlyInherits reports whether an entry's record is that of an entry in
// ACL mode that only inherits (is_inherit, no ACL of its own): the one kind a
// restore may leave as it is made in a folder in ACL mode. An entry without
// bits or ACL (an older backup's) counts as one.
func synoOnlyInherits(e *FileMetaEntry) bool {
	if hasSynoACL(e) {
		return false
	}
	b := e.SynoBits
	return b == 0 || b&SynoBitACLMode != 0 && b&SynoBitInherit != 0 && b&SynoBitHasACL == 0
}

// synoEndsInACLMode reports whether a restore puts an entry in ACL mode in
// the end: its bits say so, or (an older backup) it has a Synology ACL. An
// entry that only inherits (synoOnlyInherits) does too.
func synoEndsInACLMode(e *FileMetaEntry) bool {
	return e.SynoBits&SynoBitACLMode != 0 || e.SynoBits == 0 && hasSynoACL(e)
}

// synoRestore is what a restore needs to know to leave entries in Synology
// ACL mode (PXARReader.SetSynoACL). It reads the details once, when the first
// entry goes onto a Synology volume with ACLs: whether they come from one,
// and which entries do more than inherit, with whether they end in ACL mode
// (by a hash of their path, so a share of millions of files costs little;
// two paths with the same hash only make the restore close one more entry at
// once).
type synoRestore struct {
	meta     *BackupFileMeta
	once     sync.Once
	snapshot bool
	more     map[uint64]bool

	mu      sync.Mutex
	parents map[string]bool // folder -> in ACL mode
	// closed is the folders the restore made and closed at once (by a hash
	// of their path) that end in ACL mode: what is made in them is not in
	// ACL mode yet, so it is closed too, and one that only inherits is put
	// in ACL mode by the side-car pass (PXARExtractedFile.SynoInherit).
	closed map[uint64]struct{}

	// top is the restore's top folder when the restore makes it (where the
	// archive's own root goes): it is made on the way, not as an entry.
	top     string
	topLock sync.Once
}

// synoTopFolder notes the restore's top folder (noteTopFolder), unless it
// was there before.
func (pr *PXARReader) synoTopFolder(path string, existed bool) {
	if pr.syno != nil && !existed {
		pr.syno.top = filepath.Clean(path)
	}
}

// topClosed reports whether an entry going into dir goes into the restore's
// top folder when that is to be closed (its record does more than inherit),
// and then closes it, once: it is made on the way, before its own entry.
func (s *synoRestore) topClosed(dir string) bool {
	if s.top == "" || filepath.Clean(dir) != s.top || s.onlyInherits(ArchiveTopPath) {
		return false
	}
	s.topLock.Do(func() {
		_ = os.Chmod(s.top, 0o700)
		if s.endsInACLMode(ArchiveTopPath) {
			s.markClosed(s.top)
		}
	})
	return true
}

// markClosed notes a folder the restore closed at once that ends in ACL mode.
func (s *synoRestore) markClosed(dir string) {
	s.mu.Lock()
	if s.closed == nil {
		s.closed = map[uint64]struct{}{}
	}
	s.closed[synoPathHash(filepath.Clean(dir))] = struct{}{}
	s.mu.Unlock()
}

// closedInACLMode reports whether dir is a folder markClosed noted.
func (s *synoRestore) closedInACLMode(dir string) bool {
	s.mu.Lock()
	_, ok := s.closed[synoPathHash(filepath.Clean(dir))]
	s.mu.Unlock()
	return ok
}

func synoPathHash(p string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(p))
	return h.Sum64()
}

func (s *synoRestore) read() {
	s.once.Do(func() {
		s.more = map[uint64]bool{}
		synoScans.Add(1)
		_ = s.meta.EachEntry(func(e *FileMetaEntry) bool {
			if e.SynoBits != 0 || hasSynoACL(e) {
				s.snapshot = true
			}
			if !synoOnlyInherits(e) {
				h := synoPathHash(e.Path)
				s.more[h] = s.more[h] || synoEndsInACLMode(e)
			}
			return true
		})
	})
}

func (s *synoRestore) fromSynology() bool {
	s.read()
	return s.snapshot
}

func (s *synoRestore) onlyInherits(archivePath string) bool {
	s.read()
	_, more := s.more[synoPathHash(archivePath)]
	return !more
}

func (s *synoRestore) endsInACLMode(archivePath string) bool {
	s.read()
	acl, more := s.more[synoPathHash(archivePath)]
	return !more || acl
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
	in = synoInACLMode(dir)
	s.mu.Lock()
	if s.parents == nil || len(s.parents) >= synoParentsKept {
		s.parents = map[string]bool{}
	}
	s.parents[dir] = in
	s.mu.Unlock()
	return in
}

// synoInACLMode reports whether a folder is in Synology ACL mode now.
func synoInACLMode(dir string) bool {
	bits, err := synoSys.archiveBits(dir, true)
	return err == nil && bits&SynoBitACLMode != 0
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

// synoDecide is what the extraction does with an entry of recorded mode at
// archivePath, restored at fullPath (existed: a folder that was already
// there). Only an entry of mode 000 (as entries in ACL mode show) from a
// Synology backup, restored onto a Synology volume with ACLs where the calls
// work, is looked at. It is kept in ACL mode (keep: no chmod) when its record
// says it only inherits and the folder it goes into is in ACL mode, so it
// was made in ACL mode, inheriting, which is what it had; a folder that was
// already there only when it is in ACL mode itself. Any other such entry
// (inheritance off, an ACL of its own, Linux mode, or a folder in Linux mode
// to go into) is closed at once (lock): a file gets its mode 000 as it is
// written, a folder made here 0700 until FinishDirs gives it 000, so that a
// restore stopped before the side-car pass never leaves it more open than
// recorded by what it would inherit. The side-car pass then sets its
// recorded bits (synoWanted), which put it back in ACL mode, and its ACL.
//
// A folder closed at once is in Linux mode until the side-car pass, so what
// is made in it is not in ACL mode either and is closed too. When that
// folder ends in ACL mode, an entry in it that only inherits is marked
// (inherit, PXARExtractedFile.SynoInherit) for the side-car pass to put in
// ACL mode, inheriting, even when the backup recorded no bits for it.
func (pr *PXARReader) synoDecide(archivePath string, mode uint32, fullPath string, existed bool) synoKeep {
	if pr.syno == nil || mode&0o7777 != 0 {
		return synoKeep{}
	}
	if st, _ := synoSys.mountState(fullPath); st != synoOK || !pr.syno.fromSynology() {
		return synoKeep{}
	}
	dir := filepath.Dir(fullPath)
	only := pr.syno.onlyInherits(archivePath)
	if pr.syno.topClosed(dir) || pr.syno.closedInACLMode(dir) {
		return synoKeep{lock: !existed, inherit: only && !existed && pr.syno.closedInACLMode(dir)}
	}
	if existed {
		return synoKeep{keep: synoInACLMode(fullPath) && only && pr.syno.parentInACLMode(dir)}
	}
	if only && pr.syno.parentInACLMode(dir) {
		return synoKeep{keep: true}
	}
	return synoKeep{lock: true}
}

// synoKeep is synoDecide's answer: keep the entry in ACL mode (no chmod), or
// close it at once (lock), and if so whether the side-car pass is to put it
// in ACL mode, inheriting (inherit).
type synoKeep struct {
	keep, lock, inherit bool
}

// keepACLMode is synoDecide for a file (closed with its mode as it is
// written when not kept).
func (pr *PXARReader) keepACLMode(archivePath string, mode uint32, fullPath string) synoKeep {
	return pr.synoDecide(archivePath, mode, fullPath, false)
}

// keepACLDir is synoDecide for a folder just made (or found, existed): it is
// closed at once when it is neither kept nor already there, and noted when
// it ends in ACL mode (markClosed).
func (pr *PXARReader) keepACLDir(archivePath string, mode uint32, fullPath string, existed bool) synoKeep {
	k := pr.synoDecide(archivePath, mode, fullPath, existed)
	if k.lock && !existed {
		_ = os.Chmod(fullPath, 0o700)
		if pr.syno.endsInACLMode(archivePath) {
			pr.syno.markClosed(fullPath)
		}
	}
	return k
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
// record and the restored file): the recorded bits and ACL. An entry of mode
// 000 with a Synology ACL but no bits (a backup made before they were
// recorded, or one whose bits could not be read for this entry) is taken to
// have had synoOldOwnACL: its ACL with inheritance on. One with neither only
// inherited: nothing to set. Bits that say the entry has its own ACL when the
// backup has none (it could not be read) set it to inherit instead
// (synoNewEntry), which never leaves a folder with neither, and that is
// reported. Nothing for an entry in Linux mode. It reads nothing but the item.
func synoWanted(it FileMetaItem) synoPlan {
	acl, hasACL := it.Entry.Xattrs[SynoACLXattr]
	bits := it.Entry.SynoBits
	if bits == 0 && hasACL && it.File.RawMode&0o7777 == 0 {
		bits = synoOldOwnACL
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
// bits: something set and nothing above the low 16 bits. (An entry in ACL
// mode does not always show mode 000: one that inherits from a folder in
// Linux mode shows 777.)
func synoProbeSane(bits uint32) bool {
	return bits != 0 && bits>>16 == 0
}

// applySynoOS puts a restored entry's Synology archive bits and ACL back
// (filemeta_syno_linux.go; nil elsewhere). It runs in the side-car's second
// pass, before the other extended attributes.
var applySynoOS func(it FileMetaItem, opt FileMetaApplyOptions, n *applyNotes) error
