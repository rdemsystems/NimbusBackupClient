//go:build linux

package pbscommon

import (
	"os"
	"path/filepath"
	"sync"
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
	plain := isDir || info == nil || info.Mode().IsRegular()
	if bits, ok, serr := synoBitsOf(absPath, plain, isDir); serr != nil {
		c.incErr()
	} else if ok {
		synoBits = bits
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
