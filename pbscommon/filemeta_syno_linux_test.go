//go:build linux

package pbscommon

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
)

// fakeSynoSys stands in for Synology's calls, which it logs, and behaves as
// DSM was measured to: paths inside under are on a volume with Synology ACLs
// (state, synoOK when not set). Each file and folder there has archive bits.
// under itself is in ACL mode (0x253) and an entry named in bits (by base
// name) has those, as set up. Any other, when first seen, was made in ACL
// mode, inheriting (0x253), if it still has the mode it was made with (0600
// a file, as a restore writes it; 0755 less the umask a folder) and its
// folder is in ACL mode; otherwise it was made in or put in Linux mode
// (0x13). A change of mode since it was last seen is a chmod, which puts it
// in Linux mode (0x13); setArchiveBits sets its bits.
type fakeSynoSys struct {
	mu      sync.Mutex
	under   string
	state   synoState
	bits    map[string]uint32
	failSet string // base name whose bits cannot be set
	getErr  error  // every read of the bits fails with it
	calls   []string
	seen    map[string]fakeSynoEntry
}

// fakeSynoEntry is an entry's bits and the mode it had then.
type fakeSynoEntry struct {
	bits uint32
	perm os.FileMode
}

func (f *fakeSynoSys) log(s string) {
	f.mu.Lock()
	f.calls = append(f.calls, s)
	f.mu.Unlock()
}

func permNow(p string) (os.FileMode, bool) {
	fi, err := os.Lstat(p)
	if err != nil {
		return 0, false
	}
	return fi.Mode().Perm(), fi.IsDir()
}

// bitsOf is p's bits now, as the type says (f.mu held).
func (f *fakeSynoSys) bitsOf(p string) uint32 {
	p = filepath.Clean(p)
	perm, dir := permNow(p)
	if e, ok := f.seen[p]; ok {
		if e.perm != perm {
			e = fakeSynoEntry{0x13, perm}
			f.seen[p] = e
		}
		return e.bits
	}
	var b uint32 = 0x13
	if c, ok := f.bits[filepath.Base(p)]; ok {
		b = c
	} else if p == f.under {
		b = 0x253
	} else if pathWithin(p, f.under) {
		made := os.FileMode(0o600)
		if dir {
			mask := syscall.Umask(0)
			syscall.Umask(mask)
			made = 0o755 &^ os.FileMode(mask)
		}
		if perm == made && f.bitsOf(filepath.Dir(p))&SynoBitACLMode != 0 {
			b = 0x253
		}
	}
	if f.seen == nil {
		f.seen = map[string]fakeSynoEntry{}
	}
	f.seen[p] = fakeSynoEntry{b, perm}
	return b
}

func (f *fakeSynoSys) mountState(p string) (synoState, string) {
	if f.under == "" || !pathWithin(filepath.Clean(p), f.under) {
		return synoNone, "/"
	}
	if f.state != synoNone {
		return f.state, f.under
	}
	return synoOK, f.under
}

func (f *fakeSynoSys) archiveBits(p string, dir bool) (uint32, error) {
	f.log("get " + p)
	if f.getErr != nil {
		return 0, f.getErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bitsOf(p), nil
}

func (f *fakeSynoSys) setArchiveBits(p string, dir bool, bits uint32) error {
	f.log(fmt.Sprintf("bits %s %#x", p, bits))
	if filepath.Base(p) == f.failSet {
		return syscall.EIO
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	perm, _ := permNow(p)
	if f.seen == nil {
		f.seen = map[string]fakeSynoEntry{}
	}
	f.seen[filepath.Clean(p)] = fakeSynoEntry{bits, perm}
	return nil
}

func (f *fakeSynoSys) setACL(p string, acl []byte) error {
	f.log(fmt.Sprintf("acl %s %s", p, acl))
	return nil
}

func (f *fakeSynoSys) list() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

// changes are the calls that set something (bits or ACL), not the reads.
func changes(calls []string) []string {
	var out []string
	for _, c := range calls {
		if !strings.HasPrefix(c, "get ") {
			out = append(out, c)
		}
	}
	return out
}

// useFakeSyno puts f in place of the Synology calls for the test, with the
// umask 022: the fake tells a chmod by a mode other than the one an entry
// was made with, and under 077 a folder is made 0700, the mode the restore
// closes one with, so a closed folder would look unchanged.
func useFakeSyno(t *testing.T, f *fakeSynoSys) {
	t.Helper()
	old := synoSys
	synoSys = f
	mask := syscall.Umask(0o022)
	t.Cleanup(func() {
		synoSys = old
		syscall.Umask(mask)
	})
}

// The real calls are only made where a mount has Synology ACLs: none on a
// test machine.
func TestSynoRealSysNoSynoMount(t *testing.T) {
	if st, _ := newSynoSys().mountState(t.TempDir()); st != synoNone {
		t.Skip("this machine has a volume with Synology ACLs")
	}
}

// A backup on a volume with Synology ACLs records each file's and folder's
// archive bits; anywhere else it makes no Synology call at all.
func TestSynoCollectorRecordsBits(t *testing.T) {
	root := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(root, "sub"), 0o755))
	must(os.WriteFile(filepath.Join(root, "own.txt"), []byte("a"), 0o644))
	must(os.WriteFile(filepath.Join(root, "sub", "in.txt"), []byte("b"), 0o644))
	must(os.Symlink("own.txt", filepath.Join(root, "link")))

	collect := func(f *fakeSynoSys) map[string]FileMetaEntry {
		t.Helper()
		useFakeSyno(t, f)
		c := NewXattrCollector(root, "h")
		var pb []byte
		a := &PXARArchive{
			ArchiveName:    "t.pxar.didx",
			WriteCB:        func(b []byte) error { pb = append(pb, b...); return nil },
			CatalogWriteCB: func([]byte) error { return nil },
			MetaCollector:  c,
		}
		a.Create()
		if _, err := a.WriteDir(root, "", true); err != nil {
			t.Fatal(err)
		}
		meta, err := c.FinalizeRaw()
		if err != nil || meta == nil {
			t.Fatal(meta, err)
		}
		got := map[string]FileMetaEntry{}
		_ = meta.EachEntry(func(e *FileMetaEntry) bool { got[e.Path] = *e; return true })
		return got
	}

	f := &fakeSynoSys{under: root, bits: map[string]uint32{"own.txt": 0x353, "sub": 0x313, "in.txt": 0x253}}
	got := collect(f)
	for p, want := range map[string]uint32{"own.txt": 0x353, "sub": 0x313, "sub/in.txt": 0x253} {
		if got[p].SynoBits != want {
			t.Errorf("%s: bits %#x, want %#x", p, got[p].SynoBits, want)
		}
	}
	for _, c := range f.list() {
		if strings.HasSuffix(c, "/link") {
			t.Errorf("the link's bits were read: %s", c)
		}
	}

	f = &fakeSynoSys{} // not a Synology volume
	got = collect(f)
	if calls := f.list(); len(calls) != 0 {
		t.Errorf("Synology calls off a Synology volume: %v", calls)
	}
	for p, e := range got {
		if e.SynoBits != 0 {
			t.Errorf("%s: bits %#x recorded off a Synology volume", p, e.SynoBits)
		}
	}
}

// synoTree is a shared folder as a Synology volume shows it to a backup:
// everything in ACL mode is mode 000. Built as root (a mode 000 tree cannot
// be read otherwise).
func synoTree(t *testing.T) string {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root: the tree is mode 000")
	}
	root := filepath.Join(t.TempDir(), "share")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(root, "sub", "deep"), 0o755))
	for name, mode := range map[string]os.FileMode{"own.txt": 0, "inh.txt": 0, "linux0.txt": 0, "linux.txt": 0o640, "sub/deep/my file.txt": 0} {
		p := filepath.Join(root, filepath.FromSlash(name))
		must(os.WriteFile(p, []byte(name), 0o600))
		must(os.Chmod(p, mode))
	}
	must(os.Chmod(filepath.Join(root, "sub", "deep"), 0))
	must(os.Chmod(filepath.Join(root, "sub"), 0))
	must(os.Chmod(root, 0))
	return root
}

// synoMetaNew is what this version records for synoTree; synoMetaOld what an
// older one did (no archive bits, the ACLs only).
func synoMetaNew() *BackupFileMeta {
	return &BackupFileMeta{Entries: []FileMetaEntry{
		{Path: ".", IsDir: true, SynoBits: 0x253},
		{Path: "own.txt", SynoBits: 0x353, Xattrs: map[string][]byte{SynoACLXattr: []byte("A1")}},
		{Path: "inh.txt", SynoBits: 0x253},
		{Path: "linux0.txt", SynoBits: 0x13},
		{Path: "linux.txt", SynoBits: 0x13},
		{Path: "sub", IsDir: true, SynoBits: 0x313, Xattrs: map[string][]byte{SynoACLXattr: []byte("A2")}},
		{Path: "sub/deep", IsDir: true, SynoBits: 0x253},
		{Path: "sub/deep/my file.txt", SynoBits: 0x353, Xattrs: map[string][]byte{SynoACLXattr: []byte("A3")}},
	}}
}

func synoMetaOld() *BackupFileMeta {
	m := synoMetaNew()
	for i := range m.Entries {
		m.Entries[i].SynoBits = 0
	}
	return m
}

type synoRun struct {
	dest  string
	fin   RestoreFinish
	calls []string
}

// restoreSyno backs up src, restores it into a new folder through the shared
// steps every front end uses, with fake Synology calls for a target on a
// Synology volume (onSyno) or not.
func restoreSyno(t *testing.T, src string, meta *BackupFileMeta, c RestoreChoices, onSyno, parallel bool) synoRun {
	t.Helper()
	return restoreSynoSetup(t, src, meta, c, onSyno, parallel, nil)
}

// restoreSynoSetup is restoreSyno with the fake calls set up further (setup
// gets the folder the restore makes its target in).
func restoreSynoSetup(t *testing.T, src string, meta *BackupFileMeta, c RestoreChoices, onSyno, parallel bool, setup func(f *fakeSynoSys, base string)) synoRun {
	t.Helper()
	pxar, _, _ := writePosixArchive(t, src)
	base := t.TempDir()
	f := &fakeSynoSys{}
	if onSyno {
		f.under = base
	}
	if setup != nil {
		setup(f, base)
	}
	useFakeSyno(t, f)
	dest := filepath.Join(base, "out")
	reader := NewPXARReader(pxar)
	c.PrepareReader(reader, nil, meta)
	rw := func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) }
	var files RestoredFiles
	if parallel {
		l, err := reader.ExtractWithRewriterParallel(rw, nil, false, 4)
		if err != nil {
			t.Fatal(err)
		}
		files = FileSlice(l)
	} else {
		l, err := reader.ExtractList(rw, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		files = l
	}
	fin, err := c.FinishRestoreOf(files, meta)
	if err != nil {
		t.Fatal(err)
	}
	return synoRun{dest: dest, fin: fin, calls: f.list()}
}

func permOf(t *testing.T, p string) os.FileMode {
	t.Helper()
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

// synoACLEntries are synoTree's entries that were in ACL mode; synoKept
// those of them a restore makes in ACL mode without a chmod (they only
// inherited, synoMetaNew), synoClosed the others: those that did more, and
// sub/deep, which only inherited but goes into sub, closed at once.
var (
	synoACLEntries = []string{".", "own.txt", "inh.txt", "sub", "sub/deep", "sub/deep/my file.txt"}
	synoKept       = []string{".", "inh.txt"}
	synoClosed     = []string{"own.txt", "sub", "sub/deep", "sub/deep/my file.txt"}
)

// checkKeptClosed checks that the entries kept are not mode 000 (here, where
// nothing inherits, they keep the mode they were made with) and the entries
// closed are.
func checkKeptClosed(t *testing.T, dest string, kept, closed []string) {
	t.Helper()
	for _, p := range kept {
		if permOf(t, filepath.Join(dest, p)) == 0 {
			t.Errorf("%s: given mode 000, which takes it out of ACL mode", p)
		}
	}
	for _, p := range closed {
		if m := permOf(t, filepath.Join(dest, p)); m != 0 {
			t.Errorf("%s: mode %o, want 000 (closed until its bits are set)", p, m)
		}
	}
}

// On a Synology volume an entry that was in ACL mode and only inherited gets
// no chmod; one with more (an ACL of its own, inheritance off) is closed at
// once (mode 000), so a restore stopped early never leaves it open. Then
// each gets its recorded bits, and its ACL after them; the generic attribute
// pass does not write the ACL. Entries in Linux mode get their mode, a 000
// one too.
func TestSynoRestoreKeepsACLMode(t *testing.T) {
	src := synoTree(t)
	for _, parallel := range []bool{false, true} {
		for _, disk := range []bool{false, true} {
			if parallel && disk {
				continue
			}
			t.Run(fmt.Sprintf("parallel=%v,disk=%v", parallel, disk), func(t *testing.T) {
				if disk {
					spillAt(t, 1, 100000)
				}
				r := restoreSyno(t, src, synoMetaNew(), RestoreChoices{}, true, parallel)
				checkKeptClosed(t, r.dest, synoKept, synoClosed)
				if m := permOf(t, filepath.Join(r.dest, "linux.txt")); m != 0o640 {
					t.Errorf("linux.txt: mode %o, want 640", m)
				}
				if m := permOf(t, filepath.Join(r.dest, "linux0.txt")); m != 0 {
					t.Errorf("linux0.txt (Linux mode, 000): mode %o, want 000", m)
				}
				want := map[string]string{
					".": "0x253", "own.txt": "0x353", "inh.txt": "0x253", "sub": "0x313", "sub/deep": "0x253", "sub/deep/my file.txt": "0x353",
				}
				acls := map[string]string{"own.txt": "A1", "sub": "A2", "sub/deep/my file.txt": "A3"}
				checkSynoCalls(t, r, want, acls)
				if r.fin.Meta.Failed != 0 || r.fin.Meta.SynoApplied != 6 || r.fin.Meta.SynoElsewhere != 0 {
					t.Errorf("result %+v", r.fin.Meta)
				}
			})
		}
	}
}

// checkSynoCalls checks that the bits of each entry were set once as want
// says, nothing else had its bits set, and each ACL was written once, after
// its entry's bits.
func checkSynoCalls(t *testing.T, r synoRun, want, acls map[string]string) {
	t.Helper()
	pathOf := func(rel string) string {
		if rel == "." {
			return r.dest
		}
		return filepath.Join(r.dest, filepath.FromSlash(rel))
	}
	at := func(prefix string) int {
		for i, c := range r.calls {
			if c == prefix {
				return i
			}
		}
		return -1
	}
	bitsCalls, aclCalls := 0, 0
	for _, c := range r.calls {
		switch {
		case strings.HasPrefix(c, "bits "):
			bitsCalls++
		case strings.HasPrefix(c, "acl "):
			aclCalls++
		case strings.HasPrefix(c, "get "):
			// the reader looks at the folder an entry goes into
		default:
			t.Errorf("unexpected call %s", c)
		}
	}
	if bitsCalls != len(want) || aclCalls != len(acls) {
		t.Errorf("%d bits and %d ACL calls, want %d and %d: %v", bitsCalls, aclCalls, len(want), len(acls), r.calls)
	}
	for rel, bits := range want {
		if at("bits "+pathOf(rel)+" "+bits) < 0 {
			t.Errorf("%s: bits %s not set: %v", rel, bits, r.calls)
		}
	}
	for rel, acl := range acls {
		b, a := at("bits "+pathOf(rel)+" "+want[rel]), at("acl "+pathOf(rel)+" "+acl)
		if a < 0 || a < b {
			t.Errorf("%s: ACL not written after its bits (%d, %d): %v", rel, b, a, r.calls)
		}
	}
}

// -ignore-acls: no ACL and no has_ACL. The entries that only inherited stay
// as made (in ACL mode, inheriting); those closed at once are put in ACL
// mode, inheriting (0x253), so all inherit from where they are restored.
func TestSynoRestoreIgnoreACLs(t *testing.T) {
	src := synoTree(t)
	r := restoreSyno(t, src, synoMetaNew(), RestoreChoices{IgnoreACLs: true}, true, false)
	checkSynoCalls(t, r, map[string]string{"own.txt": "0x253", "sub": "0x253", "sub/deep": "0x253", "sub/deep/my file.txt": "0x253"}, nil)
	checkKeptClosed(t, r.dest, synoKept, synoClosed)
	if r.fin.Meta.SynoApplied != 0 || r.fin.Meta.Failed != 0 {
		t.Errorf("result %+v", r.fin.Meta)
	}
	if m := permOf(t, filepath.Join(r.dest, "linux0.txt")); m != 0 {
		t.Errorf("linux0.txt: mode %o, want 000", m)
	}
}

// -ignore-permissions: the default modes are not given to entries kept in
// ACL mode either (a new file keeps the 0600 the restore made it with); those
// closed at once get them, and then their bits.
func TestSynoRestoreIgnorePermissions(t *testing.T) {
	src := synoTree(t)
	r := restoreSyno(t, src, synoMetaNew(), RestoreChoices{IgnorePermissions: true}, true, false)
	if m := permOf(t, filepath.Join(r.dest, "inh.txt")); m != 0o600 {
		t.Errorf("inh.txt: mode %o, want 600 (no chmod)", m)
	}
	// Closed out of ACL mode: no default mode, 000 until their bits are set.
	checkKeptClosed(t, r.dest, nil, synoClosed)
	mask := syscall.Umask(0)
	syscall.Umask(mask)
	if m, want := permOf(t, filepath.Join(r.dest, "linux.txt")), os.FileMode(0o666)&^os.FileMode(mask); m != want {
		t.Errorf("linux.txt: mode %o, want %o", m, want)
	}
	if m, want := permOf(t, filepath.Join(r.dest, "linux0.txt")), os.FileMode(0o666)&^os.FileMode(mask); m != want {
		t.Errorf("linux0.txt: mode %o, want %o", m, want)
	}
	if r.fin.Meta.SynoApplied != 6 {
		t.Errorf("Synology permissions put back on %d, want 6", r.fin.Meta.SynoApplied)
	}

	// One whose bits were not read and that has no ACL is reported as left
	// closed, and is: 000, no default mode.
	meta := synoMetaNew()
	meta.Entries[2].SynoBits = SynoBitsUnread // inh.txt
	r = restoreSyno(t, src, meta, RestoreChoices{IgnorePermissions: true}, true, false)
	checkKeptClosed(t, r.dest, nil, append([]string{"inh.txt"}, synoClosed...))
	if r.fin.Meta.SynoApplied != 5 || r.fin.Meta.SynoFailed != 1 {
		t.Errorf("bits not read: result %+v", r.fin.Meta)
	}
}

// A backup made before the bits were recorded: an entry of mode 000 with a
// Synology ACL is taken to have had 0x353 (closed at once, then its ACL);
// one without, in a backup that has such ACLs, only inherited: no chmod and
// nothing set, unless it goes into a folder closed at once (sub/deep, in
// sub), which leaves it closed too and then puts it in ACL mode, inheriting.
func TestSynoRestoreOlderBackup(t *testing.T) {
	src := synoTree(t)
	r := restoreSyno(t, src, synoMetaOld(), RestoreChoices{}, true, false)
	want := map[string]string{"own.txt": "0x353", "sub": "0x353", "sub/deep": "0x253", "sub/deep/my file.txt": "0x353"}
	acls := map[string]string{"own.txt": "A1", "sub": "A2", "sub/deep/my file.txt": "A3"}
	checkSynoCalls(t, r, want, acls)
	checkKeptClosed(t, r.dest, append(synoKept, "linux0.txt"), synoClosed)
	if m := permOf(t, filepath.Join(r.dest, "linux.txt")); m != 0o640 {
		t.Errorf("linux.txt: mode %o, want 640", m)
	}
	if r.fin.Meta.SynoApplied != 4 || r.fin.Meta.Failed != 0 {
		t.Errorf("result %+v", r.fin.Meta)
	}
}

// Onto a volume without Synology ACLs: modes as recorded, no Synology call,
// and one line saying the Synology permissions could not be put back.
func TestSynoRestoreElsewhere(t *testing.T) {
	src := synoTree(t)
	r := restoreSyno(t, src, synoMetaNew(), RestoreChoices{}, false, false)
	if len(r.calls) != 0 {
		t.Errorf("Synology calls: %v", r.calls)
	}
	for _, p := range synoACLEntries {
		if m := permOf(t, filepath.Join(r.dest, p)); m != 0 {
			t.Errorf("%s: mode %o, want 000 as recorded", p, m)
		}
	}
	if r.fin.Meta.SynoElsewhere != 6 || r.fin.Meta.Failed != 0 {
		t.Errorf("result %+v", r.fin.Meta)
	}
	found := false
	for _, l := range r.fin.Meta.DetailLines() {
		found = found || strings.Contains(l, "Synology permissions of 6 files and folders not put back")
	}
	if !found {
		t.Errorf("no line on the Synology permissions: %v", r.fin.Meta.DetailLines())
	}
	// With ACLs left out there is nothing to say.
	r = restoreSyno(t, src, synoMetaNew(), RestoreChoices{IgnoreACLs: true}, false, false)
	if r.fin.Meta.SynoElsewhere != 0 {
		t.Errorf("counted with ACLs left out: %+v", r.fin.Meta)
	}
}

// A plain Linux backup restored onto a Synology volume gets its modes, 000
// included, and no Synology call.
func TestSynoRestorePlainLinuxBackup(t *testing.T) {
	src := synoTree(t)
	plain := synoMetaNew()
	for i := range plain.Entries {
		plain.Entries[i].SynoBits, plain.Entries[i].Xattrs = 0, nil
	}
	for _, meta := range []*BackupFileMeta{plain, nil} {
		r := restoreSyno(t, src, meta, RestoreChoices{}, true, false)
		if len(r.calls) != 0 {
			t.Errorf("Synology calls: %v", r.calls)
		}
		for _, p := range synoACLEntries {
			if m := permOf(t, filepath.Join(r.dest, p)); m != 0 {
				t.Errorf("%s: mode %o, want 000 as recorded", p, m)
			}
		}
		if m := permOf(t, filepath.Join(r.dest, "linux.txt")); m != 0o640 {
			t.Errorf("linux.txt: mode %o, want 640", m)
		}
	}
}

// A failed call is counted and named like any detail not put back, never
// fatal, and the entry's ACL is not written without its bits.
func TestSynoRestoreFailureCounted(t *testing.T) {
	src := synoTree(t)
	pxar, _, _ := writePosixArchive(t, src)
	base := t.TempDir()
	f := &fakeSynoSys{under: base, failSet: "own.txt"}
	useFakeSyno(t, f)
	dest := filepath.Join(base, "out")
	reader := NewPXARReader(pxar)
	var c RestoreChoices
	meta := synoMetaNew()
	c.PrepareReader(reader, nil, meta)
	files, err := reader.ExtractWithRewriter(func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) }, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	fin, err := c.FinishRestore(files, meta)
	if err != nil {
		t.Fatal(err)
	}
	if fin.Meta.Failed != 1 || fin.Meta.SynoFailed != 1 || fin.Meta.SynoApplied != 5 {
		t.Errorf("result %+v", fin.Meta)
	}
	if n := fin.MetaNote(); !strings.Contains(n, "own.txt") || !strings.Contains(n, "archive bits") {
		t.Errorf("note %q", n)
	}
	for _, c := range f.list() {
		if strings.HasPrefix(c, "acl ") && strings.Contains(c, "own.txt") {
			t.Errorf("ACL written without its bits: %s", c)
		}
	}
}

// Restored into a folder in Linux mode, the top folder is made and closed at
// once and so is everything in it. Nothing that inherits is put in ACL mode
// where its folder is in Linux mode (DSM would give it access made from that
// folder's mode): the top folder, own.txt and inh.txt stay closed (000) and
// are reported. sub has inheritance off, so it gets its bits and ACL, and
// what is in it inherits from it.
func TestSynoRestoreIntoLinuxModeFolder(t *testing.T) {
	src := synoTree(t)
	for _, parallel := range []bool{false, true} {
		r := restoreSynoSetup(t, src, synoMetaNew(), RestoreChoices{}, true, parallel, func(f *fakeSynoSys, base string) {
			f.bits = map[string]uint32{filepath.Base(base): 0x13}
		})
		checkKeptClosed(t, r.dest, nil, []string{".", "own.txt", "inh.txt", "sub", "sub/deep", "sub/deep/my file.txt"})
		want := map[string]string{"sub": "0x313", "sub/deep": "0x253", "sub/deep/my file.txt": "0x353"}
		checkSynoCalls(t, r, want, map[string]string{"sub": "A2", "sub/deep/my file.txt": "A3"})
		if r.fin.Meta.SynoApplied != 3 || r.fin.Meta.SynoFailed != 3 || r.fin.Meta.Failed != 3 {
			t.Errorf("parallel=%v: result %+v", parallel, r.fin.Meta)
		}
		if n := r.fin.MetaNote(); !strings.Contains(n, "Linux mode") {
			t.Errorf("parallel=%v: note %q", parallel, n)
		}
	}
}

// A folder in Linux mode with mode 000 (bits 0x13) is closed as recorded, and
// an entry in it recorded as inheriting is not put in ACL mode: it would
// inherit from a folder in Linux mode. Both stay 000.
func TestSynoRestoreLinuxModeZeroFolder(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root: the tree is mode 000")
	}
	src := filepath.Join(t.TempDir(), "share")
	if err := os.MkdirAll(filepath.Join(src, "lin0"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"lin0/in.txt", "top.txt"} {
		if err := os.WriteFile(filepath.Join(src, filepath.FromSlash(p)), []byte(p), 0); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"lin0", "."} {
		if err := os.Chmod(filepath.Join(src, p), 0); err != nil {
			t.Fatal(err)
		}
	}
	meta := &BackupFileMeta{Entries: []FileMetaEntry{
		{Path: ".", IsDir: true, SynoBits: 0x253},
		{Path: "lin0", IsDir: true, SynoBits: 0x13},
		{Path: "lin0/in.txt", SynoBits: 0x253},
		{Path: "top.txt", SynoBits: 0x253},
	}}
	r := restoreSyno(t, src, meta, RestoreChoices{}, true, false)
	checkKeptClosed(t, r.dest, []string{".", "top.txt"}, []string{"lin0", "lin0/in.txt"})
	checkSynoCalls(t, r, map[string]string{".": "0x253", "top.txt": "0x253"}, nil)
	if r.fin.Meta.SynoApplied != 2 || r.fin.Meta.SynoFailed != 1 || r.fin.Meta.Failed != 1 {
		t.Errorf("result %+v", r.fin.Meta)
	}
}

// A Synology volume whose calls did not answer as expected, or one on a
// processor whose calls are not known: no call, modes as recorded, and a line
// that says which.
func TestSynoRestoreNoCalls(t *testing.T) {
	src := synoTree(t)
	for _, c := range []struct {
		state synoState
		line  string
	}{
		{synoUnsupported, "did not answer as expected"},
		{synoUnknown, "could not be checked"},
		{synoOtherCPU, "not supported on this processor type yet"},
	} {
		r := restoreSynoSetup(t, src, synoMetaNew(), RestoreChoices{}, true, false, func(f *fakeSynoSys, _ string) { f.state = c.state })
		if len(r.calls) != 0 {
			t.Errorf("%v: Synology calls: %v", c.state, r.calls)
		}
		for _, p := range synoACLEntries {
			if m := permOf(t, filepath.Join(r.dest, p)); m != 0 {
				t.Errorf("%v: %s: mode %o, want 000 as recorded", c.state, p, m)
			}
		}
		n := r.fin.Meta.SynoUnsupported + r.fin.Meta.SynoOtherCPU
		if n != 6 || r.fin.Meta.SynoElsewhere != 0 || r.fin.Meta.Failed != 0 {
			t.Errorf("%v: result %+v", c.state, r.fin.Meta)
		}
		found := false
		for _, l := range r.fin.Meta.DetailLines() {
			found = found || strings.Contains(l, c.line)
		}
		if !found {
			t.Errorf("%v: no line saying %q: %v", c.state, c.line, r.fin.Meta.DetailLines())
		}
	}
}

// An entry whose bits could not be read at backup (SynoBitsUnread) is closed
// at once; with its own Synology ACL it gets that ACL with inheritance off
// (0x313), never more than the ACL, and without one it stays closed. Both
// are reported, not counted as put back.
func TestSynoRestoreBitsNotRead(t *testing.T) {
	src := synoTree(t)
	meta := synoMetaNew()
	for i := range meta.Entries {
		if p := meta.Entries[i].Path; p == "own.txt" || p == "inh.txt" {
			meta.Entries[i].SynoBits = SynoBitsUnread
		}
	}
	r := restoreSyno(t, src, meta, RestoreChoices{}, true, false)
	want := map[string]string{".": "0x253", "own.txt": "0x313", "sub": "0x313", "sub/deep": "0x253", "sub/deep/my file.txt": "0x353"}
	checkSynoCalls(t, r, want, map[string]string{"own.txt": "A1", "sub": "A2", "sub/deep/my file.txt": "A3"})
	checkKeptClosed(t, r.dest, nil, []string{"own.txt", "inh.txt"})
	if r.fin.Meta.SynoFailed != 2 || r.fin.Meta.Failed != 2 || r.fin.Meta.SynoApplied != 4 {
		t.Errorf("result %+v", r.fin.Meta)
	}
	if n := r.fin.MetaNote(); !strings.Contains(n, "could not be read at backup") {
		t.Errorf("note %q", n)
	}
}

// Bits that say the entry has its own ACL, but the backup has none: it is
// set to inherit (never a folder with neither) and reported.
func TestSynoRestoreACLMissing(t *testing.T) {
	src := synoTree(t)
	meta := synoMetaNew()
	for i := range meta.Entries {
		if p := meta.Entries[i].Path; p == "own.txt" || p == "sub" {
			meta.Entries[i].Xattrs = nil
		}
	}
	r := restoreSyno(t, src, meta, RestoreChoices{}, true, false)
	// own.txt inherited as well as having its ACL: it inherits only. sub had
	// inheritance off: left closed (Linux mode), so what is in it would
	// inherit from a folder in Linux mode and is left closed too.
	want := map[string]string{".": "0x253", "own.txt": "0x253", "inh.txt": "0x253"}
	checkSynoCalls(t, r, want, nil)
	checkKeptClosed(t, r.dest, nil, []string{"sub", "sub/deep", "sub/deep/my file.txt"})
	if r.fin.Meta.SynoFailed != 4 || r.fin.Meta.Failed != 4 || r.fin.Meta.SynoApplied != 2 {
		t.Errorf("result %+v", r.fin.Meta)
	}
	if n := r.fin.MetaNote(); !strings.Contains(n, "not in the backup") {
		t.Errorf("note %q", n)
	}
}

// A folder kept in ACL mode that a restore not run as root had to open (u+wx,
// which took it out of ACL mode) gets its recorded mode back, and then its
// recorded bits, or with ACLs left out or none recorded, the bits of an
// inheriting entry.
func TestSynoRestoreUnlockedFolder(t *testing.T) {
	base := t.TempDir()
	d := filepath.Join(base, "kept")
	if err := os.Mkdir(d, 0o300); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(d, 0o300); err != nil {
		t.Fatal(err)
	}
	file := PXARExtractedFile{Path: d, ArchivePath: "kept", IsDir: true, KeepACLMode: true, Unlocked: true, RawMode: 0o40000}
	if _, err := FinishDirsOf(FileSlice([]PXARExtractedFile{file}), false); err != nil {
		t.Fatal(err)
	}
	if m := permOf(t, d); m != 0 {
		t.Errorf("mode %o after FinishDirs, want 000 (its recorded mode)", m)
	}
	acl := map[string][]byte{SynoACLXattr: []byte("A")}
	for _, c := range []struct {
		name string
		e    FileMetaEntry
		acls bool
		want []string
	}{
		{"recorded", FileMetaEntry{Path: "kept", IsDir: true, SynoBits: 0x313, Xattrs: acl}, true, []string{"bits " + d + " 0x313", "acl " + d + " A"}},
		{"ACLs left out", FileMetaEntry{Path: "kept", IsDir: true, SynoBits: 0x313, Xattrs: acl}, false, []string{"get " + base, "bits " + d + " 0x253"}},
		{"older backup", FileMetaEntry{Path: "kept", IsDir: true}, true, []string{"get " + base, "bits " + d + " 0x253"}},
	} {
		f := &fakeSynoSys{under: base}
		useFakeSyno(t, f)
		err := linuxApplySyno(FileMetaItem{Path: d, Entry: c.e, File: file}, FileMetaApplyOptions{ACLs: c.acls}, &applyNotes{})
		if got := f.list(); err != nil || strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%s: %v, calls %v, want %v", c.name, err, got, c.want)
		}
	}
}

// A backup where reading the bits fails in a way that means the call does
// not work: one error and one note for the volume, and no further call. Any
// other failure (a file that cannot be opened) is one error for that entry
// alone, named in the log, and the others are still read. On a volume whose
// calls are not trusted, could not be checked, or are not known here: no
// call, a note.
func TestSynoCollectorFailures(t *testing.T) {
	root := t.TempDir()
	for _, n := range []string{"a.txt", "b.txt", "c.txt"} {
		if err := os.WriteFile(filepath.Join(root, n), []byte(n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		f      *fakeSynoSys
		gets   int
		errors int
		notes  int
		note   string
	}{
		{&fakeSynoSys{under: root, getErr: syscall.ENOSYS}, 1, 1, 1, "the call does not work there"},
		{&fakeSynoSys{under: root, getErr: syscall.EACCES}, 4, 4, 4, "not read for " + root},
		{&fakeSynoSys{under: root, state: synoUnsupported}, 0, 0, 1, "did not answer as expected"},
		{&fakeSynoSys{under: root, state: synoUnknown}, 0, 0, 1, "nothing there could be opened"},
		{&fakeSynoSys{under: root, state: synoOtherCPU}, 0, 0, 1, "not supported on this processor type yet"},
	} {
		useFakeSyno(t, c.f)
		_, errs, notes := collectSyno(t, root)
		if len(c.f.list()) != c.gets || errs != c.errors || len(notes) != c.notes || !strings.Contains(notes[0], c.note) {
			t.Errorf("%q: calls %v, errors %d, notes %v", c.note, c.f.list(), errs, notes)
		}
	}
}

// collectSyno backs up root's details as a folder backup does: the entries,
// the errors and the notes for the log.
func collectSyno(t *testing.T, root string) (map[string]FileMetaEntry, int, []string) {
	t.Helper()
	col := NewXattrCollector(root, "h")
	a := &PXARArchive{
		ArchiveName:    "t.pxar.didx",
		WriteCB:        func([]byte) error { return nil },
		CatalogWriteCB: func([]byte) error { return nil },
		MetaCollector:  col,
	}
	a.Create()
	if _, err := a.WriteDir(root, "", true); err != nil {
		t.Fatal(err)
	}
	_, _, errs := col.Stats()
	notes := CollectorNotes(col)
	meta, err := col.FinalizeRaw()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]FileMetaEntry{}
	if meta != nil {
		_ = meta.EachEntry(func(e *FileMetaEntry) bool { got[e.Path] = *e; return true })
	}
	return got, errs, notes
}

// Entries whose bits could not be read record SynoBitsUnread, so a restore
// does not take them for entries of an older backup; the log names the first
// synoUnreadLines of them, then gives the count.
func TestSynoCollectorUnreadNamed(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 25; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("f%02d.txt", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	useFakeSyno(t, &fakeSynoSys{under: root, getErr: syscall.EACCES})
	got, errs, notes := collectSyno(t, root)
	if errs != 26 || len(notes) != synoUnreadLines+1 || !strings.Contains(notes[synoUnreadLines], "6 more files and folders (26 in all)") {
		t.Errorf("errors %d, notes %d: %v", errs, len(notes), notes)
	}
	if len(got) != 26 {
		t.Fatalf("%d entries recorded", len(got))
	}
	for p, e := range got {
		if e.SynoBits != SynoBitsUnread {
			t.Errorf("%s: bits %#x, want SynoBitsUnread", p, e.SynoBits)
		}
	}
}

// DSM's /var/services/homes and others are links into /volume1: the mount is
// looked up with the links resolved, also for a path that does not exist yet.
func TestSynoResolveExisting(t *testing.T) {
	tmp := t.TempDir()
	real := filepath.Join(tmp, "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(tmp, "link")); err != nil {
		t.Fatal(err)
	}
	r, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := resolveExisting(filepath.Join(tmp, "link", "new", "f.txt")), filepath.Join(r, "new", "f.txt"); got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

// A restore that is not onto a Synology volume with ACLs never reads the
// details for Synology permissions (a share's details can be millions of
// entries on disk); one onto such a volume reads them once.
func TestSynoNoScanOffSynology(t *testing.T) {
	src := synoTree(t)
	for _, meta := range []*BackupFileMeta{synoMetaNew(), synoMetaOld()} {
		for _, parallel := range []bool{false, true} {
			before := synoScans.Load()
			restoreSyno(t, src, meta, RestoreChoices{}, false, parallel)
			if n := synoScans.Load() - before; n != 0 {
				t.Errorf("parallel=%v: %d passes over the details off a Synology volume", parallel, n)
			}
			before = synoScans.Load()
			restoreSyno(t, src, meta, RestoreChoices{}, true, parallel)
			if n := synoScans.Load() - before; n != 1 {
				t.Errorf("parallel=%v: %d passes over the details onto a Synology volume, want 1", parallel, n)
			}
		}
	}
}

// A restore's top folder whose record does more than inherit (here,
// inheritance off) is closed as soon as the first entry goes into it, so
// everything in it is closed at once too. Those that only inherited are put
// in ACL mode, inheriting, after: in a backup made before the bits were
// recorded too (here the top folder has its own ACL), where nothing else
// says so.
func TestSynoRestoreTopFolderClosed(t *testing.T) {
	src := synoTree(t)
	acls := map[string]string{".": "A0", "own.txt": "A1", "sub": "A2", "sub/deep/my file.txt": "A3"}
	closed := []string{".", "own.txt", "inh.txt", "linux0.txt", "sub", "sub/deep", "sub/deep/my file.txt"}

	meta := synoMetaNew()
	meta.Entries[0].SynoBits = 0x313
	meta.Entries[0].Xattrs = map[string][]byte{SynoACLXattr: []byte("A0")}
	r := restoreSyno(t, src, meta, RestoreChoices{}, true, false)
	checkKeptClosed(t, r.dest, nil, closed)
	checkSynoCalls(t, r, map[string]string{
		".": "0x313", "own.txt": "0x353", "inh.txt": "0x253", "sub": "0x313", "sub/deep": "0x253", "sub/deep/my file.txt": "0x353",
	}, acls)

	meta = synoMetaOld()
	meta.Entries[0].Xattrs = map[string][]byte{SynoACLXattr: []byte("A0")}
	r = restoreSyno(t, src, meta, RestoreChoices{}, true, false)
	checkKeptClosed(t, r.dest, nil, closed)
	checkSynoCalls(t, r, map[string]string{
		".": "0x353", "own.txt": "0x353", "inh.txt": "0x253", "linux0.txt": "0x253", "sub": "0x353", "sub/deep": "0x253", "sub/deep/my file.txt": "0x353",
	}, acls)
	if r.fin.Meta.SynoApplied != 7 || r.fin.Meta.Failed != 0 {
		t.Errorf("older backup: result %+v", r.fin.Meta)
	}
}

// A folder that was already there is kept without a chmod only when it is in
// ACL mode itself; one in Linux mode gets its recorded mode as before. One
// not kept, in ACL mode now but given a mode by FinishDirs later, keeps
// nothing in it in ACL mode (it would inherit from a folder in Linux mode).
// None of this needs root.
func TestSynoDecideExistingFolder(t *testing.T) {
	base := t.TempDir()
	d := filepath.Join(base, "d")
	if err := os.Mkdir(d, 0o777); err != nil {
		t.Fatal(err)
	}
	pr := &PXARReader{}
	for _, c := range []struct {
		bits uint32
		mode uint32
		keep bool
	}{{0x13, 0o40000, false}, {0x253, 0o40000, true}, {0x253, 0o40755, false}} {
		useFakeSyno(t, &fakeSynoSys{under: base, bits: map[string]uint32{"d": c.bits}})
		pr.SetSynoACL(synoMetaOld())
		k := pr.synoDecide("inh.txt", c.mode, d, true, true)
		if k.keep != c.keep || k.lock || k.closed {
			t.Errorf("folder with bits %#x, mode %o: %+v; want keep %v, no close", c.bits, c.mode, k, c.keep)
		}
		in := pr.synoDecide("inh.txt", 0o100000, filepath.Join(d, "x.txt"), false, false)
		if in.keep != c.keep || in.lock == c.keep {
			t.Errorf("a file in the folder with bits %#x, mode %o: %+v; want keep %v", c.bits, c.mode, in, c.keep)
		}
	}
}

// The fake behaves as DSM was measured to: a chmod puts an entry in Linux
// mode, a new entry is in ACL mode only when made in a folder in ACL mode, and
// setting the bits sets them.
func TestFakeSynoSysLikeDSM(t *testing.T) {
	base := t.TempDir()
	f := &fakeSynoSys{under: base}
	useFakeSyno(t, f)
	acl := filepath.Join(base, "acl")
	if err := os.Mkdir(acl, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(acl, 0o755); err != nil {
		t.Fatal(err)
	}
	get := func(p string) uint32 {
		t.Helper()
		b, err := f.archiveBits(p, true)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if b := get(acl); b != 0x253 {
		t.Errorf("a folder made in ACL mode: %#x", b)
	}
	if err := os.Chmod(acl, 0o700); err != nil {
		t.Fatal(err)
	}
	if b := get(acl); b != 0x13 {
		t.Errorf("after a chmod: %#x", b)
	}
	file := filepath.Join(acl, "f.txt")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if b := get(file); b != 0x13 {
		t.Errorf("a file made in a folder in Linux mode: %#x", b)
	}
	if err := f.setArchiveBits(acl, true, 0x313); err != nil {
		t.Fatal(err)
	}
	if b := get(acl); b != 0x313 {
		t.Errorf("after setting the bits: %#x", b)
	}
}

// The details pass never leaves an entry inheriting from a folder in Linux
// mode: a kept one (its folder was given a mode after it was placed) is
// closed at its recorded mode and reported, with or without ACLs, and also
// when no other detail is put back (synoPass). One closed with bits that
// inherit is left closed. None of this needs root.
func TestSynoApplyNeverInheritsFromLinuxFolder(t *testing.T) {
	base := t.TempDir()
	lin := filepath.Join(base, "lin")
	if err := os.Mkdir(lin, 0o755); err != nil {
		t.Fatal(err)
	}
	newFile := func() string {
		p := filepath.Join(lin, "f.txt")
		_ = os.Remove(p) // closed (000) by the case before
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, c := range []struct {
		name string
		file PXARExtractedFile
		opt  FileMetaApplyOptions
	}{
		{"kept, ACLs", PXARExtractedFile{KeepACLMode: true}, FileMetaApplyOptions{ACLs: true, Attrs: true}},
		{"kept, ACLs left out", PXARExtractedFile{KeepACLMode: true}, FileMetaApplyOptions{Attrs: true}},
		{"kept, nothing put back", PXARExtractedFile{KeepACLMode: true}, FileMetaApplyOptions{}},
		{"closed, ACLs", PXARExtractedFile{SynoClosed: true}, FileMetaApplyOptions{ACLs: true}},
		{"closed, nothing put back", PXARExtractedFile{SynoClosed: true}, FileMetaApplyOptions{}},
	} {
		f := &fakeSynoSys{under: base, bits: map[string]uint32{"lin": 0x13}}
		useFakeSyno(t, f)
		p := newFile()
		c.file.Path, c.file.ArchivePath, c.file.RawMode = p, "lin/f.txt", 0o100000
		it := FileMetaItem{Path: p, Entry: FileMetaEntry{Path: "lin/f.txt", SynoBits: 0x253}, File: c.file}
		res, err := ApplyFileMetaItems([]FileMetaItem{it}, c.opt)
		if err != nil {
			t.Fatal(err)
		}
		if m := permOf(t, p); m != 0 || res.Failed != 1 || len(res.Errors) == 0 || !strings.Contains(res.Errors[0], "Linux mode") {
			t.Errorf("%s: mode %o, result %+v", c.name, m, res)
		}
		for _, call := range f.list() {
			if !strings.HasPrefix(call, "get ") {
				t.Errorf("%s: %s", c.name, call)
			}
		}
		if (res.SynoFailed == 1) != c.opt.ACLs {
			t.Errorf("%s: counted %d as Synology permissions not put back", c.name, res.SynoFailed)
		}
	}
}

// With ACLs left out and nothing else put back (the GUI's permissions off),
// ApplySynoList puts an entry closed by the extraction in ACL mode,
// inheriting, where its folder is in ACL mode, and writes no ACL; an entry
// neither kept nor closed is not touched.
func TestApplySynoList(t *testing.T) {
	base := t.TempDir()
	f := &fakeSynoSys{under: base}
	useFakeSyno(t, f)
	var files []PXARExtractedFile
	for _, n := range []string{"own.txt", "plain.txt"} {
		p := filepath.Join(base, n)
		if err := os.WriteFile(p, nil, 0); err != nil {
			t.Fatal(err)
		}
		files = append(files, PXARExtractedFile{Path: p, ArchivePath: n, RawMode: 0o100000, SynoClosed: n == "own.txt"})
	}
	meta := &BackupFileMeta{Entries: []FileMetaEntry{
		{Path: "own.txt", SynoBits: 0x353, Xattrs: map[string][]byte{SynoACLXattr: []byte("A")}},
		{Path: "plain.txt", SynoBits: 0x13},
	}}
	var l FileMetaList
	if err := l.AddFiles(meta, FileSlice(files)); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplySynoList(&l, FileMetaApplyOptions{}); err != nil {
		t.Fatal(err)
	}
	got := changes(f.list())
	if want := []string{"bits " + files[0].Path + " 0x253"}; strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("calls %v, want %v", got, want)
	}
}

// An entry in ACL mode that inherits from a folder in Linux mode shows 777
// (x/f.txt, x chmodded 755). Restored, it is closed as it is written (000,
// never 777 open to everyone) and, its folder being in Linux mode again,
// left closed and reported. One in ACL mode showing 777 in a folder in ACL
// mode (g.txt) is made in ACL mode without a chmod. Needs no root.
func TestSynoRestoreACLModeShowing777(t *testing.T) {
	src := filepath.Join(t.TempDir(), "share")
	if err := os.MkdirAll(filepath.Join(src, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"x/f.txt", "g.txt"} {
		fp := filepath.Join(src, filepath.FromSlash(p))
		if err := os.WriteFile(fp, []byte(p), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(fp, 0o777); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"x", "."} {
		if err := os.Chmod(filepath.Join(src, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	meta := &BackupFileMeta{Entries: []FileMetaEntry{
		{Path: ".", IsDir: true, SynoBits: 0x253},
		{Path: "g.txt", SynoBits: 0x253},
		{Path: "x", IsDir: true, SynoBits: 0x13},
		{Path: "x/f.txt", SynoBits: 0x253},
	}}
	pxar, _, _ := writePosixArchive(t, src)
	base := t.TempDir()
	f := &fakeSynoSys{under: base}
	useFakeSyno(t, f)
	dest := filepath.Join(base, "out")
	reader := NewPXARReader(pxar)
	var c RestoreChoices
	c.PrepareReader(reader, nil, meta)
	l, err := reader.ExtractList(func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) }, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	if m := permOf(t, filepath.Join(dest, "x", "f.txt")); m != 0 {
		t.Errorf("x/f.txt as written: mode %o, want 000 (closed)", m)
	}
	if m := permOf(t, filepath.Join(dest, "g.txt")); m == 0o777 {
		t.Error("g.txt given its mode 777, which takes it out of ACL mode")
	}
	fin, err := c.FinishRestoreOf(l, meta)
	if err != nil {
		t.Fatal(err)
	}
	if m := permOf(t, filepath.Join(dest, "x", "f.txt")); m != 0 {
		t.Errorf("x/f.txt: mode %o, want 000 (closed)", m)
	}
	// Its recorded mode, 755 (700 for a restore not run as root, which keeps
	// group and other out of folders): Linux mode, not closed.
	if m := permOf(t, filepath.Join(dest, "x")); m != 0o755 && (os.Geteuid() == 0 || m != 0o700) {
		t.Errorf("x: mode %o, want 755 (Linux mode)", m)
	}
	want := []string{"bits " + dest + " 0x253", "bits " + filepath.Join(dest, "g.txt") + " 0x253"}
	if got := changes(f.list()); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("calls %v, want %v", got, want)
	}
	if fin.Meta.SynoApplied != 2 || fin.Meta.SynoFailed != 1 || fin.Meta.Failed != 1 || !strings.Contains(fin.MetaNote(), "closed (mode 000") {
		t.Errorf("result %+v, note %q", fin.Meta, fin.MetaNote())
	}
}

// In a backup that recorded the bits, an entry of mode 000 it has no record
// of is closed and noted, never taken to inherit; one of another mode gets
// its mode as recorded. In an older backup (no bits) one without a record
// still inherits. Needs no root.
func TestSynoDecideUnrecorded(t *testing.T) {
	base := t.TempDir()
	useFakeSyno(t, &fakeSynoSys{under: base})
	pr := &PXARReader{}
	pr.SetSynoACL(&BackupFileMeta{Entries: []FileMetaEntry{{Path: ".", IsDir: true, SynoBits: 0x253}}})
	k := pr.keepACLMode("gone.txt", 0o100000, filepath.Join(base, "gone.txt"))
	if k.keep || !k.closed || len(k.notes) != 1 || !strings.Contains(k.notes[0], "not for this one") {
		t.Errorf("no record, mode 000: %+v", k)
	}
	if k = pr.keepACLMode("p.txt", 0o100644, filepath.Join(base, "p.txt")); k.keep || k.lock || k.closed || len(k.notes) != 0 {
		t.Errorf("no record, mode 644: %+v", k)
	}
	pr.SetSynoACL(&BackupFileMeta{Entries: []FileMetaEntry{{Path: "a", Xattrs: map[string][]byte{SynoACLXattr: {1}}}}})
	if k = pr.keepACLMode("gone.txt", 0o100000, filepath.Join(base, "gone.txt")); !k.keep {
		t.Errorf("older backup, no record: %+v", k)
	}
}
