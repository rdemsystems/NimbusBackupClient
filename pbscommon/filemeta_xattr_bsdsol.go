//go:build freebsd || netbsd || solaris

package pbscommon

import (
	"os"
	"path/filepath"
	"sync"
	"time"
)

// XattrCollector implements MetaCollector on FreeBSD, NetBSD and Solaris: what
// the archive's own records cannot carry (FileMetaEntry.OSXattrs and
// NFS4ACL; see pxar_entrymeta_bsd.go and pxar_entrymeta_solaris.go), the BSD
// file flags and the Solaris system attributes and creation time (Flags,
// SolAttrs, Created). Only entries with something to record are kept, so a
// tree without such details leaves no side-car at all.
type XattrCollector struct {
	root string

	mu     sync.Mutex
	meta   *BackupFileMeta
	errors int
	// budget is how many bytes of attribute values the side-car may still
	// take (MaxStreamBytesTotal per archive).
	budget int64
}

func NewXattrCollector(root, hostname string) *XattrCollector {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		absRoot = root
	}
	return &XattrCollector{
		root:   absRoot,
		budget: MaxStreamBytesTotal,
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
	if !isDir && !info.Mode().IsRegular() {
		return nil
	}
	rel, err := filepath.Rel(c.root, absPath)
	if err != nil {
		c.incErr()
		return nil
	}
	e := FileMetaEntry{Path: filepath.ToSlash(rel), IsDir: isDir}
	xs, acl, failed := collectOSSidecar(absPath, isDir)
	e.NFS4ACL = acl
	flagged, ffailed := collectOSFlags(&e, absPath, info)
	c.mu.Lock()
	if failed || ffailed {
		c.errors++
	}
	for _, x := range xs {
		// One too large even for the side-car is counted as not recorded.
		if !addOSSidecarXattr(&e, x.Name, x.Value, &c.budget) {
			c.errors++
		}
	}
	if len(e.OSXattrs) > 0 || e.NFS4ACL != nil || flagged {
		// Past CollectorSpillAt entries they go to a temporary file
		// (filemeta_disk.go); a failed write keeps them in memory
		// (spillNote).
		_ = c.meta.addCollected(e, nil)
	}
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

// addOSSidecarXattr keeps one attribute in the side-car if it fits the
// budget; it reports whether it did.
func addOSSidecarXattr(e *FileMetaEntry, name string, value []byte, budget *int64) bool {
	if int64(len(value)) > MaxStreamBytes || int64(len(value)) > *budget {
		return false
	}
	if e.OSXattrs == nil {
		e.OSXattrs = make(map[string][]byte)
	}
	e.OSXattrs[name] = value
	*budget -= int64(len(value))
	return true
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

// StreamStats: no alternate data streams or NTFS extended attributes here.
func (c *XattrCollector) StreamStats() (streams, skipped, eas int) { return 0, 0, 0 }

// Stats returns entry count, unique SDDL count (always 0 here) and errors.
func (c *XattrCollector) Stats() (entries, uniqueSDDLs, errors int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.meta.EntryCount(), 0, c.errors
}
