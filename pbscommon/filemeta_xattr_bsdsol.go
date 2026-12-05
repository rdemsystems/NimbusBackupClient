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
// NFS4ACL; see pxar_entrymeta_bsd.go and pxar_entrymeta_solaris.go). Only
// entries with something to record are kept, so a tree without such details
// leaves no side-car at all.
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
	c.mu.Lock()
	if failed {
		c.errors++
	}
	for _, x := range xs {
		// One too large even for the side-car is counted as not recorded.
		if !addOSSidecarXattr(&e, x.Name, x.Value, &c.budget) {
			c.errors++
		}
	}
	if len(e.OSXattrs) > 0 || e.NFS4ACL != nil {
		c.meta.Entries = append(c.meta.Entries, e)
	}
	c.mu.Unlock()
	return nil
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
	c.meta.Collected = len(c.meta.Entries)
	c.meta.Errors = c.errors
	c.mu.Unlock()
	return SerializeFileMeta(c.meta)
}

// FinalizeRaw returns the raw metadata, or nil if nothing was collected.
func (c *XattrCollector) FinalizeRaw() (*BackupFileMeta, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.meta.Collected = len(c.meta.Entries)
	c.meta.Errors = c.errors
	if len(c.meta.Entries) == 0 {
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
	return len(c.meta.Entries), 0, c.errors
}
