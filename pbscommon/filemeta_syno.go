package pbscommon

import (
	"fmt"
	"hash/fnv"
	"os"
	pathpkg "path"
	"path/filepath"
	"slices"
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
// then writes the ACL. It never turns inheritance on for an entry in a folder
// in Linux mode: DSM then gives the entry ACL entries made from that folder's
// mode (0755 lets everyone read it), more than it had (DSM ignores the ACL of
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
	// synoOwnNoInherit is what a restore gives an entry with its own ACL
	// whose bits could not be read at backup (SynoBitsUnread): ACL mode, own
	// ACL, inheritance off, which never gives it more than its own ACL.
	synoOwnNoInherit = 0x313
	// SynoBitsUnread is recorded instead of an entry's archive bits when they
	// could not be read on a volume where the others were: a restore then
	// does not take it for an entry of an older backup (synoWanted).
	SynoBitsUnread = 1 << 31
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

// What a backup's record says of an entry, for the extraction (synoRecord).
// The order is from the most open to the most closed: two paths with the
// same hash count as the more closed of the two.
const (
	synoRecOnly  = 0 // in ACL mode, only inherits
	synoRecPlain = 1 // bits 0 and no Synology ACL (an older backup's: synoRecOnly)
	synoRecLinux = 2 // Linux mode
	synoRecMore  = 3 // in ACL mode with more (own ACL, inheritance off), or bits not read
	synoRecNone  = 4 // no record (synoLookup only)
)

// synoRecordOf is what e's record says (synoRec*, not synoRecNone).
func synoRecordOf(e *FileMetaEntry) uint64 {
	b := e.SynoBits
	switch {
	case hasSynoACL(e), b == SynoBitsUnread:
		return synoRecMore
	case b == 0:
		return synoRecPlain
	case b&SynoBitACLMode == 0:
		return synoRecLinux
	case synoOnlyInherits(e):
		return synoRecOnly
	}
	return synoRecMore
}

// synoRestore is what a restore needs to know to leave entries in Synology
// ACL mode (PXARReader.SetSynoACL). It reads the details once, when the first
// entry goes onto a Synology volume with ACLs: whether they come from one,
// whether they recorded the archive bits, and what each entry's record says,
// as a sorted list of a hash of its path with the low two bits replaced by
// that (synoRec*, 8 bytes an entry, so the details of millions of files cost
// little; two paths with the same hash count as the more closed of the two).
type synoRestore struct {
	meta     *BackupFileMeta
	once     sync.Once
	readDone atomic.Bool
	snapshot bool
	// bits: the backup recorded archive bits (not only ACLs, as before
	// 2026-12-16), so an entry without a record is not taken to inherit.
	bits bool
	recs []uint64
	// note says why the details could not be read (then nothing is kept in
	// ACL mode); it goes with the first entry decided (takeNote).
	note      string
	noteTaken atomic.Bool

	mu      sync.Mutex
	parents map[string]bool // folder -> in ACL mode
	// linuxSoon is the folders that were already there and that the restore
	// does not keep in ACL mode (by a hash of their path): FinishDirs gives
	// them a mode, so nothing made in them is kept in ACL mode inheriting
	// from them. Only folders that were already there, which are few.
	linuxSoon map[uint64]struct{}
}

func synoPathHash(p string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(p))
	return h.Sum64()
}

func (s *synoRestore) read() {
	s.once.Do(func() {
		defer s.readDone.Store(true)
		synoScans.Add(1)
		var recs []uint64
		snapshot, bits := false, false
		err := s.meta.EachEntry(func(e *FileMetaEntry) bool {
			if e.SynoBits != 0 {
				bits = true
			}
			if e.SynoBits != 0 || hasSynoACL(e) {
				snapshot = true
			}
			recs = append(recs, synoPathHash(e.Path)&^3|synoRecordOf(e))
			return true
		})
		if err != nil {
			s.note = fmt.Sprintf("Synology permissions: the backup's details could not be read (%v), so every file and folder was given its recorded mode, which takes it out of Synology ACL mode", err)
			return
		}
		slices.Sort(recs)
		s.recs, s.snapshot, s.bits = recs, snapshot, bits
	})
}

func (s *synoRestore) fromSynology() bool {
	s.read()
	return s.snapshot
}

// synoLookup is what the record of the entry at archivePath says
// (synoRec*): the most closed of those with its hash, synoRecPlain read as
// synoRecOnly for a backup that recorded no bits (an older one) and as
// synoRecLinux for one that did, and no record as synoRecOnly for an older
// backup.
func (s *synoRestore) synoLookup(archivePath string) uint64 {
	s.read()
	h := synoPathHash(archivePath) &^ 3
	i, _ := slices.BinarySearch(s.recs, h)
	rec, found := uint64(synoRecOnly), false
	for ; i < len(s.recs) && s.recs[i]&^3 == h; i++ {
		r := s.recs[i] & 3
		if r == synoRecPlain && s.bits {
			r = synoRecLinux
		}
		if r == synoRecPlain {
			r = synoRecOnly
		}
		rec, found = max(rec, r), true
	}
	if !found && s.bits {
		return synoRecNone
	}
	return rec
}

// onlyInherits reports whether the record of the entry at archivePath says it
// only inherits (synoLookup).
func (s *synoRestore) onlyInherits(archivePath string) bool {
	return s.synoLookup(archivePath) == synoRecOnly
}

// takeNote is the note on the details that could not be read, for the
// first entry that asks once they were read.
func (s *synoRestore) takeNote() []string {
	if s == nil || !s.readDone.Load() || s.note == "" || !s.noteTaken.CompareAndSwap(false, true) {
		return nil
	}
	return []string{s.note}
}

// synoParentsKept is how many folders synoRestore remembers.
const synoParentsKept = 4096

// parentInACLMode reports whether the folder dir is in Synology ACL mode
// (its archive bits) and stays so (not linuxSoon), remembered for the next
// entry in it.
func (s *synoRestore) parentInACLMode(dir string) bool {
	s.mu.Lock()
	_, soon := s.linuxSoon[synoPathHash(dir)]
	in, ok := s.parents[dir]
	s.mu.Unlock()
	if soon {
		return false
	}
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

func (s *synoRestore) markLinuxSoon(dir string) {
	s.mu.Lock()
	if s.linuxSoon == nil {
		s.linuxSoon = map[uint64]struct{}{}
	}
	s.linuxSoon[synoPathHash(dir)] = struct{}{}
	s.mu.Unlock()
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

// SynoActive reports whether the extraction went onto a Synology volume with
// ACLs from a Synology backup, so that entries were kept in or closed out of
// ACL mode and need their Synology part (ApplySynoList) even when no other
// detail is put back.
func (pr *PXARReader) SynoActive() bool {
	return pr.syno != nil && pr.syno.readDone.Load() && pr.syno.snapshot
}

// synoTopFolder makes the restore's top folder (where the archive's own root
// goes, noteTopFolder) at once and closes it when the restore does not keep
// it in ACL mode (synoDecide), so that nothing goes into it while it is
// open. One that was already there is left alone.
func (pr *PXARReader) synoTopFolder(path string, existed bool) {
	if pr.syno == nil || existed {
		return
	}
	root, ok := pr.rootEntry()
	if !ok {
		return
	}
	if k := pr.synoDecide(ArchiveTopPath, root.Mode, path, true, false); k.lock {
		if os.MkdirAll(path, 0o755) == nil {
			_ = os.Chmod(path, 0o700)
		}
	}
}

// synoDecide is what the extraction does with an entry of recorded mode at
// archivePath, restored at fullPath (existed: a folder that was already
// there), on a Synology volume with ACLs where the calls work, from a
// Synology backup; elsewhere nothing.
//
// An entry in ACL mode (mode 000, or with recorded bits that say so any mode:
// one inheriting from a folder in Linux mode shows 777) is kept in ACL mode
// (keep: no chmod) when its record says it only inherits and the folder it
// goes into is in ACL mode and stays so, so it was made in ACL mode,
// inheriting, which is what it had; a folder that was already there only
// when it is in ACL mode itself. Any other (inheritance off, an ACL of its
// own, Linux mode, or a folder to go into that is not in ACL mode) is closed
// at once (lock, closed): a file gets mode 000 as it is written, a folder
// made here 0700 until FinishDirs gives it 000 (whatever mode was recorded:
// synoClosedMode), so that a restore stopped
// before the side-car pass never leaves it more open than recorded. The
// side-car pass then sets its recorded bits (synoWanted), and its ACL, unless
// they turn inheritance on in a folder in Linux mode (linuxApplySyno).
//
// In a backup that recorded the bits, an entry of mode 000 with no record is
// closed too and noted, never taken to inherit.
//
// A folder of another mode (Linux mode) made here is closed at once too
// (0700 until FinishDirs gives it its mode): made in a folder in ACL mode it
// would be in ACL mode, and what goes into it would inherit from it, until
// FinishDirs takes it out of ACL mode. A folder that was already there and is
// not kept is noted (linuxSoon) for the same reason.
func (pr *PXARReader) synoDecide(archivePath string, mode uint32, fullPath string, isDir, existed bool) synoKeep {
	if pr.syno == nil {
		return synoKeep{}
	}
	if st, _ := synoSys.mountState(fullPath); st != synoOK || !pr.syno.fromSynology() {
		return synoKeep{}
	}
	rec := pr.syno.synoLookup(archivePath)
	// In ACL mode: mode 000, or any mode (777 under a folder in Linux mode)
	// when the record's bits say so.
	inACL := mode&0o7777 == 0 || rec == synoRecOnly && pr.syno.bits || rec == synoRecMore && pr.syno.bits
	dir := filepath.Dir(fullPath)
	if !inACL {
		switch {
		case !isDir:
			return synoKeep{}
		case existed:
			pr.syno.markLinuxSoon(fullPath)
			return synoKeep{}
		}
		return synoKeep{lock: pr.fixedFileMode == 0}
	}
	only := rec == synoRecOnly
	if existed {
		if only && synoInACLMode(fullPath) && pr.syno.parentInACLMode(dir) {
			return synoKeep{keep: true}
		}
		pr.syno.markLinuxSoon(fullPath)
		return synoKeep{}
	}
	if only && pr.syno.parentInACLMode(dir) {
		return synoKeep{keep: true}
	}
	// One in Linux mode (000) is closed as recorded, not taken out of ACL mode.
	k := synoKeep{lock: true, closed: rec != synoRecLinux}
	if rec == synoRecNone {
		k.notes = []string{"Synology permissions: the backup recorded them for the other files and folders but not for this one, so it is left closed (mode 000)"}
	}
	return k
}

// synoKeep is synoDecide's answer: keep the entry in ACL mode (no chmod), or
// close it at once (lock; closed when it was in ACL mode,
// PXARExtractedFile.SynoClosed), and a note for its result (notes).
type synoKeep struct {
	keep, lock, closed bool
	notes              []string
}

// keepACLMode is synoDecide for a file (closed with its mode as it is
// written when not kept).
func (pr *PXARReader) keepACLMode(archivePath string, mode uint32, fullPath string) synoKeep {
	k := pr.synoDecide(archivePath, mode, fullPath, false, false)
	k.notes = append(k.notes, pr.syno.takeNote()...)
	return k
}

// keepACLDir is synoDecide for a folder just made (or found, existed): it is
// closed at once when synoDecide says so.
func (pr *PXARReader) keepACLDir(archivePath string, mode uint32, fullPath string, existed bool) synoKeep {
	k := pr.synoDecide(archivePath, mode, fullPath, true, existed)
	if k.lock {
		_ = os.Chmod(fullPath, 0o700)
	}
	k.notes = append(k.notes, pr.syno.takeNote()...)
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
// recorded, or on a volume where none could be read) is taken to have had
// synoOldOwnACL: its ACL with inheritance on. One with neither only
// inherited: nothing to set. An entry whose bits alone could not be read
// (SynoBitsUnread) gets its own ACL with inheritance off (synoOwnNoInherit),
// never more than that ACL, or with no ACL nothing (it stays closed), and
// is reported either way. Bits that say the entry has its own ACL when the
// backup has none (it could not be read) set it to inherit only
// (synoNewEntry) when it inherited too, never more than it had; with
// inheritance off it is left closed. Either is reported. Nothing for an
// entry in Linux mode. It reads nothing but the item.
func synoWanted(it FileMetaItem) synoPlan {
	acl, hasACL := it.Entry.Xattrs[SynoACLXattr]
	bits := it.Entry.SynoBits
	if bits == SynoBitsUnread {
		if !hasACL {
			return synoPlan{missing: "its Synology archive bits could not be read at backup, so it is left closed (its recorded mode)"}
		}
		return synoPlan{bits: synoOwnNoInherit, acl: acl, writeACL: true,
			missing: "its Synology archive bits could not be read at backup, so it has its own ACL with inheritance off (it may have inherited more)"}
	}
	if bits == 0 && hasACL && it.File.RawMode&0o7777 == 0 {
		bits = synoOldOwnACL
	}
	if bits&SynoBitACLMode == 0 {
		return synoPlan{}
	}
	if bits&SynoBitHasACL != 0 && !hasACL {
		if bits&SynoBitInherit == 0 {
			return synoPlan{missing: "its own Synology ACL is not in the backup (it could not be read) and it did not inherit, so it is left closed (mode 000)"}
		}
		return synoPlan{bits: synoNewEntry, missing: "its own Synology ACL is not in the backup (it could not be read), so it inherits only"}
	}
	return synoPlan{bits: bits, acl: acl, writeACL: hasACL}
}

// synoClosedMode is the mode an entry in ACL mode that a restore closes ends
// with, whatever its recorded mode (raw): 000. An entry in ACL mode that
// inherits from a folder in Linux mode shows 777, which given back would take
// it out of ACL mode and open it to everyone.
func synoClosedMode(raw uint32) uint32 { return raw &^ 0o7777 }

// synoProbeSane reports whether a first SYNOFStat answer looks like archive
// bits: something set and nothing above the low 16 bits. (An entry in ACL
// mode does not always show mode 000: one that inherits from a folder in
// Linux mode shows 777.)
func synoProbeSane(bits uint32) bool {
	return bits != 0 && bits>>16 == 0
}

// synoPass gives the Synology permissions alone (applySynoOS) to what the
// extraction kept in ACL mode or closed (PXARExtractedFile.KeepACLMode,
// SynoClosed), when no pass puts the permissions back (ACLs, attributes and
// extended attributes all left out): an entry kept still never inherits
// from a folder in Linux mode, and one closed is put in ACL mode only where
// that inherits from a folder in ACL mode, as with ACLs left out. With
// nothing of the kind, no pass is made.
func synoPass(items fileMetaItems, opt FileMetaApplyOptions, res *FileMetaApplyResult, cancelled func() bool, logf func(string, ...any)) error {
	if applySynoOS == nil || !items.synoWork() {
		return nil
	}
	stopped := false
	err := items.each(func(_ int, it FileMetaItem) bool {
		if cancelled() {
			stopped = true
			return false
		}
		if !it.File.KeepACLMode && !it.File.SynoClosed {
			return true
		}
		if res.refused(items, it, logf) {
			return true
		}
		if err := applySynoOS(it, opt, opt.notes); err != nil {
			res.fail(it.Path, err)
			if res.Failed <= fileMetaLogLimit {
				logf("Synology permissions of %s: %v", it.Path, err)
			}
		}
		return true
	})
	if stopped {
		return ErrFileMetaCancelled
	}
	return err
}

// ApplySynoList is the Synology part of ApplyFileMetaList alone (synoPass),
// for a restore that puts none of the recorded details back (the GUI with
// permissions and ACLs off). opt says whether the ACLs are put back.
func ApplySynoList(l *FileMetaList, opt FileMetaApplyOptions) (FileMetaApplyResult, error) {
	var res FileMetaApplyResult
	opt.notes = &applyNotes{}
	logf := func(format string, a ...any) {
		if opt.Log != nil {
			opt.Log(fmt.Sprintf(format, a...))
		}
	}
	err := synoPass(l, opt, &res, func() bool { return opt.Ctx != nil && opt.Ctx.Err() != nil }, logf)
	res.SynoApplied, res.SynoFailed = int(opt.notes.synoApplied.Load()), int(opt.notes.synoFailed.Load())
	for _, line := range res.DetailLines() {
		logf("%s", line)
	}
	return res, err
}

// applySynoOS puts a restored entry's Synology archive bits and ACL back
// (filemeta_syno_linux.go; nil elsewhere). It runs in the side-car's second
// pass, before the other extended attributes.
var applySynoOS func(it FileMetaItem, opt FileMetaApplyOptions, n *applyNotes) error
