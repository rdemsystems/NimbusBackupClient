//go:build linux

package pbscommon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// XattrCollector implements MetaCollector on Linux. It captures every
// extended attribute of each entry, which includes POSIX ACLs (stored by the
// kernel as the xattrs system.posix_acl_access / system.posix_acl_default).
type XattrCollector struct {
	root string

	mu     sync.Mutex
	meta   *BackupFileMeta
	errors int
	// syno: Synology volumes whose archive bits are not read (any longer),
	// by mount point, and the lines saying so once (Notes).
	synoOff   map[string]bool
	synoNoted map[string]bool
	// synoUnread counts the entries whose archive bits could not be read.
	synoUnread int
	synoNotes  []string
}

func NewXattrCollector(root, hostname string) *XattrCollector {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		absRoot = root
	}
	return &XattrCollector{
		root: absRoot,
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

// listxattrBuf/getxattrBuf read an entry's own attributes, never through a
// symbolic link (llistxattr/lgetxattr; see pxar_entrymeta_linux.go).
func listxattrBuf(path string) ([]byte, error) {
	names, err := listXattrNames(path)
	if err != nil {
		return nil, err
	}
	var b []byte
	for _, n := range names {
		b = append(append(b, n...), 0)
	}
	return b, nil
}

func getxattrBuf(path, name string) ([]byte, error) { return getXattr(path, name) }

func splitXattrNames(raw []byte) []string {
	var names []string
	start := 0
	for i, b := range raw {
		if b == 0 {
			if i > start {
				names = append(names, string(raw[start:i]))
			}
			start = i + 1
		}
	}
	return names
}

// Collect is best-effort: errors are counted, never returned.
func (c *XattrCollector) Collect(absPath string, info os.FileInfo, isDir bool) error {
	rel, err := filepath.Rel(c.root, absPath)
	if err != nil {
		c.incErr()
		return nil
	}
	rel = filepath.ToSlash(rel)

	// On a Synology volume with ACLs, the archive bits (filemeta_syno.go).
	var synoBits uint32
	if isDir || info == nil || info.Mode().IsRegular() {
		synoBits = c.synoBits(absPath, isDir)
	}

	rawNames, err := listxattrBuf(absPath)
	if err != nil {
		c.add(FileMetaEntry{Path: rel, IsDir: isDir, SynoBits: synoBits})
		return nil
	}

	names := splitXattrNames(rawNames)
	var xattrs map[string][]byte
	for _, name := range names {
		val, gerr := getxattrBuf(absPath, name)
		if gerr != nil {
			c.incErr()
			continue
		}
		if xattrs == nil {
			xattrs = make(map[string][]byte, len(names))
		}
		xattrs[name] = val
	}

	c.add(FileMetaEntry{Path: rel, IsDir: isDir, Xattrs: xattrs, SynoBits: synoBits})
	return nil
}

// add records e; past CollectorSpillAt entries they go to a temporary file
// (filemeta_disk.go), as on Windows: there is one for every file and folder.
func (c *XattrCollector) add(e FileMetaEntry) {
	c.mu.Lock()
	_ = c.meta.addCollected(e, nil) // a failed write keeps them in memory, see spillNote
	c.mu.Unlock()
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

// synoBits reads a file's or folder's Synology archive bits (0 when not on a
// Synology volume with ACLs, or not read). A failure that means the call
// itself does not work there (synoCallBroken) switches the volume off: one
// error and one note for it, and no further call. Any other failure (a file
// deleted during the backup, a folder that cannot be opened) is one error for
// that entry alone, named in the log (synoUnreadAt), and the entry records
// SynoBitsUnread: a restore gives it its own Synology ACL with inheritance
// off, or leaves it closed, and says so (synoWanted). A volume whose calls
// are not trusted, could not be checked, or are not known on this processor
// gets a note once; its entries record no bits, and a restore gives a file or
// folder of mode 000 with a Synology ACL that ACL with inheritance on, and
// leaves one without to inherit, as for a backup made before the bits were
// recorded.
func (c *XattrCollector) synoBits(absPath string, isDir bool) uint32 {
	st, point := synoSys.mountState(absPath)
	if st == synoNone {
		return 0
	}
	c.mu.Lock()
	off := c.synoOff[point]
	c.mu.Unlock()
	if off {
		return 0
	}
	const then = "the Synology ACLs are recorded, and a restore onto a Synology volume on x86_64 gives each file or folder that has one that ACL with inheritance on (the others inherit)"
	var note string
	switch st {
	case synoUnsupported:
		note = fmt.Sprintf("Synology permissions (archive bits) not recorded for %s: its Synology system calls did not answer as expected (a DSM version this was not tested with), so none were made; %s", point, then)
	case synoUnknown:
		c.noteOnce("unknown "+point, fmt.Sprintf("Synology permissions (archive bits) not recorded for some files on %s: nothing there could be opened to check its Synology system calls; %s", point, then))
		return 0
	case synoOtherCPU:
		note = fmt.Sprintf("Synology permissions (archive bits) not recorded for %s: Synology permissions are not supported on this processor type yet (only x86_64); %s", point, then)
	default:
		b, err := synoSys.archiveBits(absPath, isDir)
		if err == nil {
			return b
		}
		if !synoCallBroken(err) {
			c.synoUnreadAt(absPath, err)
			return SynoBitsUnread
		}
		note = fmt.Sprintf("Synology permissions (archive bits) not recorded for %s from %s on: reading them failed with %v, which means the call does not work there; %s", point, absPath, err, then)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.synoOff[point] {
		return 0
	}
	if c.synoOff == nil {
		c.synoOff = map[string]bool{}
	}
	c.synoOff[point] = true
	c.synoNotes = append(c.synoNotes, note)
	if st == synoOK {
		c.errors++
	}
	return 0
}

// synoCallBroken reports whether a failed SYNOFStat means the call itself
// does not work (rather than that one file could not be opened).
func synoCallBroken(err error) bool {
	return errors.Is(err, syscall.ENOSYS) || errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.EFAULT)
}

// synoUnreadLines is how many entries whose archive bits could not be read
// the log names; a count covers the rest.
const synoUnreadLines = 20

// synoUnreadAt counts an entry whose archive bits could not be read as an
// error, and names the first synoUnreadLines of them in the log.
func (c *XattrCollector) synoUnreadAt(absPath string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.errors++
	c.synoUnread++
	if c.synoUnread <= synoUnreadLines {
		c.synoNotes = append(c.synoNotes, fmt.Sprintf("Synology permissions (archive bits) not read for %s: %v; a restore gives it its own Synology ACL with inheritance off, or leaves it closed when it has none, and says so", absPath, err))
	}
}

// noteOnce adds a line for the log the first time key is seen.
func (c *XattrCollector) noteOnce(key, note string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.synoNoted[key] {
		return
	}
	if c.synoNoted == nil {
		c.synoNoted = map[string]bool{}
	}
	c.synoNoted[key] = true
	c.synoNotes = append(c.synoNotes, note)
}

// Notes are the lines for the backup's log once (CollectorNotes): Synology
// volumes whose archive bits were not recorded.
func (c *XattrCollector) Notes() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	notes := append([]string(nil), c.synoNotes...)
	if more := c.synoUnread - synoUnreadLines; more > 0 {
		notes = append(notes, fmt.Sprintf("Synology permissions (archive bits) not read for %d more files and folders (%d in all)", more, c.synoUnread))
	}
	return notes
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

// Stats returns entry count, unique SDDL count (always 0 on Linux) and errors.
// StreamStats: Linux has no alternate data streams or NTFS extended attributes.
func (c *XattrCollector) StreamStats() (streams, skipped, eas int) { return 0, 0, 0 }

func (c *XattrCollector) Stats() (entries, uniqueSDDLs, errors int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.meta.EntryCount(), 0, c.errors
}
