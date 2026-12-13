//go:build darwin

package pbscommon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// macOS ACLs through libSystem without cgo. The command line for macOS is
// cross-compiled with CGO_ENABLED=0, and golang.org/x/sys/unix has no ACL
// calls, so the acl_* functions are called the way x/sys/unix calls libSystem
// on darwin: each is imported from the library by name (cgo_import_dynamic),
// reached through a small trampoline in filemeta_mac_darwin.s, and called
// with the runtime's libc call helpers (syscall.syscall and syscallPtr), which
// also pick up errno.

//go:linkname macSyscall syscall.syscall
func macSyscall(fn, a1, a2, a3 uintptr) (r1, r2 uintptr, err syscall.Errno)

//go:linkname macSyscallPtr syscall.syscallPtr
func macSyscallPtr(fn, a1, a2, a3 uintptr) (r1, r2 uintptr, err syscall.Errno)

var (
	libc_acl_get_link_np_trampoline_addr uintptr
	libc_acl_set_link_np_trampoline_addr uintptr
	libc_acl_to_text_trampoline_addr     uintptr
	libc_acl_from_text_trampoline_addr   uintptr
	libc_acl_free_trampoline_addr        uintptr
)

//go:cgo_import_dynamic libc_acl_get_link_np acl_get_link_np "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_acl_set_link_np acl_set_link_np "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_acl_to_text acl_to_text "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_acl_from_text acl_from_text "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_acl_free acl_free "/usr/lib/libSystem.B.dylib"

// aclTypeExtended is ACL_TYPE_EXTENDED from <sys/acl.h>: the NFSv4-style
// allow/deny ACL macOS has (it has no POSIX access/default ACLs).
const aclTypeExtended = 0x00000100

// cString copies the NUL-terminated C string at p.
func cString(p uintptr) string {
	if p == 0 {
		return ""
	}
	ptr := *(*unsafe.Pointer)(unsafe.Pointer(&p))
	n := 0
	for *(*byte)(unsafe.Add(ptr, n)) != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(ptr), n))
}

// ReadMacACL returns the extended ACL of path (not following a symbolic
// link) in the text form of acl_to_text(3), or "" when it has none.
func ReadMacACL(path string) (string, error) {
	p, err := syscall.BytePtrFromString(path)
	if err != nil {
		return "", err
	}
	acl, _, e := macSyscallPtr(libc_acl_get_link_np_trampoline_addr, uintptr(unsafe.Pointer(p)), aclTypeExtended, 0)
	runtime.KeepAlive(p)
	if acl == 0 {
		if e == syscall.ENOENT || e == 0 {
			return "", nil // no ACL
		}
		return "", fmt.Errorf("acl_get_link_np: %w", e)
	}
	defer macSyscall(libc_acl_free_trampoline_addr, acl, 0, 0)
	var n int64 // ssize_t
	txt, _, e := macSyscallPtr(libc_acl_to_text_trampoline_addr, acl, uintptr(unsafe.Pointer(&n)), 0)
	if txt == 0 {
		return "", fmt.Errorf("acl_to_text: %w", e)
	}
	defer macSyscall(libc_acl_free_trampoline_addr, txt, 0, 0)
	s := cString(txt)
	if !HasMacACL(s) {
		return "", nil
	}
	return s, nil
}

// ApplyMacACL sets path's extended ACL (not following a symbolic link) from
// text in the form of acl_to_text(3). The ACL replaces any the file had.
func ApplyMacACL(path, text string) error {
	if !HasMacACL(text) {
		return nil
	}
	t, err := syscall.BytePtrFromString(text)
	if err != nil {
		return err
	}
	acl, _, e := macSyscallPtr(libc_acl_from_text_trampoline_addr, uintptr(unsafe.Pointer(t)), 0, 0)
	runtime.KeepAlive(t)
	if acl == 0 {
		return fmt.Errorf("acl_from_text: %w", e)
	}
	defer macSyscall(libc_acl_free_trampoline_addr, acl, 0, 0)
	p, err := syscall.BytePtrFromString(path)
	if err != nil {
		return err
	}
	r, _, e := macSyscall(libc_acl_set_link_np_trampoline_addr, uintptr(unsafe.Pointer(p)), aclTypeExtended, acl)
	runtime.KeepAlive(p)
	if int32(r) == -1 {
		return fmt.Errorf("acl_set_link_np: %w", e)
	}
	return nil
}

// SetMacBirthTime sets path's birth (creation) time, not following a symbolic
// link, with setattrlist(2) ATTR_CMN_CRTIME. Nothing else changes.
func SetMacBirthTime(path string, unixNano int64) error {
	al := unix.Attrlist{Bitmapcount: unix.ATTR_BIT_MAP_COUNT, Commonattr: unix.ATTR_CMN_CRTIME}
	ts := unix.NsecToTimespec(unixNano)
	buf := (*[unsafe.Sizeof(ts)]byte)(unsafe.Pointer(&ts))[:]
	if err := unix.Setattrlist(path, &al, buf, unix.FSOPT_NOFOLLOW); err != nil {
		return fmt.Errorf("setattrlist birth time: %w", err)
	}
	return nil
}

// ApplyMacFlags sets the recorded BSD file flags of path that a restore may
// put back (MacRestorableFlags: the owner's, plus the system's when running
// as root), keeping any flags it does not handle. left are the recorded
// flags not put back. Run it last: uchg and schg stop every later change.
func ApplyMacFlags(path string, recorded uint32) (left uint32, err error) {
	apply, left := MacRestorableFlags(recorded, os.Geteuid() == 0)
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return left, err
	}
	handled := uint32(MacUserFlags)
	if os.Geteuid() == 0 {
		handled |= MacRootFlags
	}
	want := st.Flags&^handled | apply
	if want == st.Flags || st.Mode&unix.S_IFMT == unix.S_IFLNK {
		return left, nil
	}
	if err := unix.Chflags(path, int(want)); err != nil {
		return left, fmt.Errorf("chflags %s: %w", MacFlagNames(apply), err)
	}
	return left, nil
}

// XattrCollector implements MetaCollector on macOS: each file's and folder's
// extended ACL, birth time and file flags (the name is shared with the Linux
// collector).
type XattrCollector struct {
	root string

	mu     sync.Mutex
	meta   *BackupFileMeta
	errors int
	// xattrBudget is how many bytes of extended attribute values the
	// side-car may still take (MaxStreamBytesTotal per archive).
	xattrBudget int64
}

func NewXattrCollector(root, hostname string) *XattrCollector {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		absRoot = root
	}
	return &XattrCollector{
		root:        absRoot,
		xattrBudget: MaxStreamBytesTotal,
		meta: &BackupFileMeta{
			Version:  FileMetaVersion,
			Root:     absRoot,
			Captured: time.Now().UTC().Format(time.RFC3339),
			Host:     hostname,
			SDDLs:    []string{},
			Entries:  []FileMetaEntry{},
		},
	}
}

// Collect is best-effort: errors are counted, never returned.
func (c *XattrCollector) Collect(absPath string, info os.FileInfo, isDir bool) error {
	rel, err := filepath.Rel(c.root, absPath)
	if err != nil {
		c.incErr()
		return nil
	}
	e := FileMetaEntry{Path: filepath.ToSlash(rel), IsDir: isDir}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		if b := st.Birthtimespec; b.Sec != 0 || b.Nsec != 0 {
			e.Created, e.CreatedNs = UnixNanoToCreated(b.Sec*1e9 + b.Nsec)
		}
		e.Flags = st.Flags
	}
	if acl, aerr := ReadMacACL(absPath); aerr != nil {
		if !errors.Is(aerr, syscall.ENOTSUP) {
			c.incErr()
		}
	} else {
		e.MacACL = acl
	}
	// Extended attributes the archive does not carry (see
	// filemeta_mac_xattr_darwin.go). With the archive carrying them, only a
	// file with a large one needs them read here as well.
	xs, problems, xerr := readMacXattrs(absPath)
	if xerr != nil || len(problems) > 0 {
		c.incErr()
	}
	c.mu.Lock()
	collectMacSidecarXattrs(&e, xs, &c.xattrBudget)
	// One for every file and folder: past CollectorSpillAt they go to a
	// temporary file (filemeta_disk.go); a failed write keeps them in
	// memory (spillNote).
	_ = c.meta.addCollected(e, nil)
	c.mu.Unlock()
	return nil
}

// spillNote is the warning for the log when the temporary file of the details
// could not be written (CollectorNotes).
func (c *XattrCollector) spillNote() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.meta.SpillNote()
}

// closeDetails frees the temporary file of the details (CloseCollector).
func (c *XattrCollector) closeDetails() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.meta.Close()
}

func (c *XattrCollector) incErr() {
	c.mu.Lock()
	c.errors++
	c.mu.Unlock()
}

// Finalize serializes the collected metadata to gzipped JSON.
func (c *XattrCollector) Finalize() ([]byte, error) {
	c.mu.Lock()
	c.meta.Collected = c.meta.EntryCount()
	c.meta.Errors = c.errors
	err := c.meta.finishCollected()
	c.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return SerializeFileMeta(c.meta)
}

// FinalizeRaw returns the raw metadata, or nil if nothing was collected.
// Entries of a large walk may be kept on disk (BackupFileMeta.EntriesOnDisk):
// read them with EachEntry, and Close the result once it is stored.
func (c *XattrCollector) FinalizeRaw() (*BackupFileMeta, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.meta.Collected = c.meta.EntryCount()
	c.meta.Errors = c.errors
	if err := c.meta.finishCollected(); err != nil {
		return nil, err
	}
	if c.meta.Collected == 0 {
		return nil, nil
	}
	return c.meta, nil
}

// StreamStats: macOS has no alternate data streams or NTFS extended attributes.
func (c *XattrCollector) StreamStats() (streams, skipped, eas int) { return 0, 0, 0 }

// Stats returns entry count, unique SDDL count (always 0 here) and errors.
func (c *XattrCollector) Stats() (entries, uniqueSDDLs, errors int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.meta.EntryCount(), 0, c.errors
}
