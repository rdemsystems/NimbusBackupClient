//go:build windows
// +build windows

package pbscommon

import (
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// NTFSMetaCollector implements MetaCollector for Windows (the GUI and the
// directory CLI both use it). It captures owner/group/DACL (as an SDDL
// string), NTFS file attributes, the creation time, alternate data streams
// and extended attributes during the pxar walk
// and serializes everything into a single gzipped JSON file that lives as a
// virtual file inside the archive root.
//
// SDDLs are deduplicated via an index: in practice most files in a tree share
// a handful of unique descriptors (inherited from parent), so the dedup cuts
// output size by 5-20x.
type NTFSMetaCollector struct {
	root string

	mu      sync.Mutex
	sddlIdx map[string]int
	meta    *BackupFileMeta
	errors  int

	// streamBudget is how much alternate data stream content this archive may
	// still record (MaxStreamBytesTotal); the counters feed the run's log.
	streamBudget   int64
	streams        int
	streamsSkipped int
	eas            int

	// efsPaths are files about to be collected that are archived as raw EFS
	// exports (NoteEFS); efsFiles counts those collected.
	efsPaths map[string]bool
	efsFiles int

	// sacl: SeSecurityPrivilege is on, so the audit list is read too.
	sacl bool
	// pending are the streams too large for the details file, which the
	// backup stores (StoreStreams) while the files can still be read.
	pending []PendingStream
	short   shortNameGuard

	// held is the temporary file with the content of the pending streams the
	// walk read already (holdEarly); heldBad says a write to it failed, and
	// those streams are then read again from the files, as before.
	held    *spillFile
	heldBad bool
}

// maxHeldBytes bounds the temporary file of the streams read during the walk
// (each is at most MaxStreamBytes; the 437,351 of issue #180 came to 32.5 MiB).
// A variable for the tests.
var maxHeldBytes int64 = 1 << 30

// holdEarly moves the content of the pending streams the walk read already
// into c.held, so that it is not kept in memory until the backup stores it.
// Called with c.mu held.
func (c *NTFSMetaCollector) holdEarly(pend []PendingStream) {
	for i := range pend {
		p := &pend[i]
		if !p.early {
			continue
		}
		data := p.data
		p.data, p.early = nil, false
		if c.heldBad || c.held != nil && c.held.size+int64(len(data)) > maxHeldBytes {
			// Past the limit the stream is read from its file after the
			// walk, as before, rather than fill the temporary folder.
			continue
		}
		if c.held == nil {
			f, err := newSpillFile()
			if err != nil {
				c.heldBad = true
				continue
			}
			c.held = f
		}
		off, err := c.held.write(data)
		if err != nil {
			c.heldBad = true
			continue
		}
		p.held, p.off, p.n = c.held, off, int64(len(data))
	}
}

// closeHeld frees c.held. Called with c.mu held.
func (c *NTFSMetaCollector) closeHeld() {
	if c.held != nil {
		_ = c.held.close()
		c.held = nil
	}
}

// probe reads the details beyond the basics from an open handle: object ID,
// the case-sensitive flag of a folder, the 8.3 name.
func (c *NTFSMetaCollector) probe(d *detailsProbe, h windows.Handle, absPath, rel string, isDir bool) {
	if d.objectID == nil {
		d.objectID = queryObjectID(h)
	}
	if isDir && !d.caseSens {
		d.caseSens = queryCaseSensitive(h)
	}
	if name := filepath.Base(absPath); d.short == "" && rel != "." && hasShortName(name) && c.short.worth() {
		d.short = shortNameOf(absPath)
		c.short.note(name, d.short != "")
	}
}

// PendingStreams returns the alternate data streams too large for the details
// file, noted during the walk: StoreStreams reads and stores them.
func (c *NTFSMetaCollector) PendingStreams() []PendingStream {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.held != nil && !c.heldBad && c.held.flush() != nil {
		c.heldBad = true
	}
	if c.heldBad {
		// What was written may not all be there: every stream is read
		// from its file instead.
		for i := range c.pending {
			c.pending[i].held = nil
		}
		c.closeHeld()
	}
	return c.pending
}

// Notes are the lines a backup adds to its log once, on what it could not
// capture on this account.
func (c *NTFSMetaCollector) Notes() []string {
	if c.sacl {
		return nil
	}
	return []string{"Audit lists (SACL) were not read: this account does not hold the Security privilege (run the backup as an administrator or as the SYSTEM account to keep them)"}
}

// spillNote is the warning for the log when the temporary file of the details
// could not be written (CollectorNotes).
func (c *NTFSMetaCollector) spillNote() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.meta.SpillNote()
}

// closeDetails frees the temporary file of the details (CloseCollector).
func (c *NTFSMetaCollector) closeDetails() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closeHeld()
	return c.meta.Close()
}

// NewNTFSMetaCollector creates a collector rooted at the given filesystem path.
// Paths passed to Collect must live under this root; the collector records them
// as relative paths (forward slashes) in the output.
func NewNTFSMetaCollector(root, hostname string) *NTFSMetaCollector {
	absRoot, err := AbsPath(root)
	if err != nil {
		absRoot = root
	}
	return &NTFSMetaCollector{
		root:         absRoot,
		sddlIdx:      make(map[string]int),
		streamBudget: MaxStreamBytesTotal,
		sacl:         EnableSecurityPrivilege(),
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

// Collect captures ACL + attributes for a single entry. Best-effort: any error
// increments the internal error counter but never fails the walk.
func (c *NTFSMetaCollector) Collect(absPath string, info os.FileInfo, isDir bool) error {
	rel, err := filepath.Rel(c.root, absPath)
	if err != nil {
		c.incErr()
		return nil
	}
	c.mu.Lock()
	efs := c.efsPaths[absPath]
	delete(c.efsPaths, absPath)
	c.mu.Unlock()
	rel = filepath.ToSlash(rel)
	// From here the path is only handed to Windows: OSPath reaches a name
	// Windows takes for a device (com1, nul.txt).
	absPath = OSPath(absPath)

	// The file's own attributes from the directory listing: a reparse point
	// (link, junction) keeps the lookups that follow it, as before.
	var listedAttrs uint32
	if info != nil {
		if d, ok := info.Sys().(*syscall.Win32FileAttributeData); ok && d != nil {
			listedAttrs = d.FileAttributes
		}
	}

	// Alternate data streams and extended attributes. The budget is shared,
	// so it is read and updated under the lock; reading the streams
	// themselves happens outside it.
	c.mu.Lock()
	budget := c.streamBudget
	c.mu.Unlock()
	start := budget

	// One handle for the security descriptor (owner, group, DACL, and the SACL
	// when SeSecurityPrivilege is on), attributes, streams and EAs. Opening each
	// file once more for the streams nearly doubled the cost per file
	// (190 us against 109 us on C:\Program Files); one handle for all of it
	// costs 125 us.
	//
	// The mandatory integrity label is always read (it needs only READ_CONTROL,
	// no privilege), apart from the audit entries (SACL), which need the
	// Security privilege: without it the label is still kept.
	secInfo := windows.SECURITY_INFORMATION(windows.OWNER_SECURITY_INFORMATION | windows.GROUP_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION | labelSecurityInformation)
	if c.sacl {
		secInfo |= windows.SACL_SECURITY_INFORMATION
	}
	var sddl string
	var attrs uint32
	var streams []StreamEntry
	var eas []EAEntry
	var link *LinkMeta
	var reparseTag uint32
	var pend []PendingStream
	var det detailsProbe
	opened := false
	isReparse := listedAttrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
	if isReparse && info != nil && isLinkEntry(absPath, info) {
		// A symbolic link or junction stored as a link: its own security
		// descriptor and attributes (Windows' built-in junctions deny
		// everyone listing them and are hidden and system), never its
		// target's, and how to make it again.
		opened = true
		sddl, attrs = linkSecurity(absPath, secInfo)
		if lm, tag, err := ReadWindowsLink(absPath); err == nil {
			link, reparseTag = lm, tag
		}
	} else if !isReparse {
		h, herr := openMetaHandle(absPath, c.sacl)
		si := secInfo
		if herr != nil && c.sacl {
			// Not allowed to read the audit list of this one: keep the rest.
			h, herr = openMetaHandle(absPath, false)
			si &^= windows.SACL_SECURITY_INFORMATION
		}
		if herr == nil {
			opened = true
			if sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, si); err == nil && sd != nil {
				sddl = sd.String() // empty on an internal conversion failure
			}
			var bi windows.ByHandleFileInformation
			if windows.GetFileInformationByHandle(h, &bi) == nil {
				attrs = bi.FileAttributes
			}
			if efs {
				// An encrypted file's streams are inside its raw export,
				// still encrypted: reading them here would decrypt them
				// into the metadata record.
				eas = queryEAs(h)
			} else {
				streams, eas = streamsAndEAsOf(h, !isDir, absPath, &budget, &pend)
			}
			c.probe(&det, h, absPath, rel, isDir)
			windows.CloseHandle(h)
		}
	}
	if !opened {
		// A reparse point (the lookups follow it to its target, as they
		// always did), or a file that would not open this way.
		sddl, attrs = securityByPath(absPath, secInfo)
		if !isReparse && !efs {
			streams, eas, _ = readStreamsAndEAsP(absPath, &budget, &pend)
		}
	}
	if isReparse && link == nil {
		// A reparse point that is not a link (a OneDrive or other cloud
		// placeholder, a deduplicated file): its tag, and the object ID and
		// short name, read without following it. Its content is read through
		// it by the walk, which brings a placeholder's data down.
		if h, herr := openMetaHandle(absPath, false); herr == nil {
			det.tag = queryReparseTag(h)
			c.probe(&det, h, absPath, rel, isDir)
			windows.CloseHandle(h)
		}
		reparseTag = det.tag
	}
	if sddl == "" {
		c.incErr()
		// Continue with empty SDDL so we at least record the file attributes
	}

	// Creation time: already in the directory listing the walk read, so this
	// costs no extra disk access.
	var created, accessed int64
	if info != nil {
		if d, ok := info.Sys().(*syscall.Win32FileAttributeData); ok && d != nil {
			created = int64(d.CreationTime.HighDateTime)<<32 | int64(d.CreationTime.LowDateTime)
			accessed = int64(d.LastAccessTime.HighDateTime)<<32 | int64(d.LastAccessTime.LowDateTime)
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.holdEarly(pend)
	c.pending = append(c.pending, pend...)
	c.streamBudget -= start - budget
	for _, s := range streams {
		if s.Skipped == "" {
			c.streams++
		} else {
			c.streamsSkipped++
		}
	}
	c.eas += len(eas)

	idx, ok := c.sddlIdx[sddl]
	if !ok {
		idx = len(c.meta.SDDLs)
		c.meta.SDDLs = append(c.meta.SDDLs, sddl)
		c.sddlIdx[sddl] = idx
	}

	// Past CollectorSpillAt entries they are moved to a temporary file, all
	// but those with a large stream still to store (StoreStreams completes
	// them through c.pending). An error writing there keeps them in memory
	// from then on (spillNote).
	_ = c.meta.addCollected(FileMetaEntry{
		Path:    rel,
		IsDir:   isDir,
		SDDLIdx: idx,
		Attrs:   attrs,
		Created: created,
		Streams: streams,
		EAs:     eas,
		Link:    link,
		Reparse: reparseTag,
		EFS:     efs,

		Accessed:      accessed,
		ShortName:     det.short,
		CaseSensitive: det.caseSens,
		ObjectID:      det.objectID,
	}, hasPendingStream)
	if efs {
		c.efsFiles++
	}
	return nil
}

// hasPendingStream reports whether e has a stream the backup stores at the
// end (StoreStreams): such an entry stays in memory until then.
func hasPendingStream(e *FileMetaEntry) bool {
	for i := range e.Streams {
		if e.Streams[i].pending {
			return true
		}
	}
	return false
}

// NoteEFS says that the file at absPath is archived as its raw EFS export,
// for the next Collect of that path: the entry is marked EFS, and the file's
// streams are not read (they are in the export, encrypted).
func (c *NTFSMetaCollector) NoteEFS(absPath string) {
	c.mu.Lock()
	if c.efsPaths == nil {
		c.efsPaths = map[string]bool{}
	}
	c.efsPaths[absPath] = true
	c.mu.Unlock()
}

// EFSFiles is how many encrypted (EFS) files were recorded as raw exports.
func (c *NTFSMetaCollector) EFSFiles() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.efsFiles
}

// linkSecurity reads the SDDL and attributes of a link itself, through a
// handle opened on the link, not its target.
func linkSecurity(absPath string, secInfo windows.SECURITY_INFORMATION) (sddl string, attrs uint32) {
	access := uint32(windows.READ_CONTROL | windows.FILE_READ_ATTRIBUTES)
	if secInfo&windows.SACL_SECURITY_INFORMATION != 0 {
		access |= windows.ACCESS_SYSTEM_SECURITY
	}
	h, err := OpenLinkHandle(absPath, access)
	if err != nil && secInfo&windows.SACL_SECURITY_INFORMATION != 0 {
		// Not allowed to read the audit list of this one: keep the rest.
		secInfo &^= windows.SACL_SECURITY_INFORMATION
		h, err = OpenLinkHandle(absPath, access&^windows.ACCESS_SYSTEM_SECURITY)
	}
	if err != nil {
		return "", 0
	}
	defer windows.CloseHandle(h)
	if sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, secInfo); err == nil && sd != nil {
		sddl = sd.String()
	}
	var bi windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &bi) == nil {
		attrs = bi.FileAttributes
	}
	return sddl, attrs
}

// StreamStats returns how many alternate data streams were recorded with
// their content, how many only by name (too large, over the budget, or
// unreadable), and how many extended attributes were recorded.
func (c *NTFSMetaCollector) StreamStats() (streams, skipped, eas int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.streams, c.streamsSkipped, c.eas
}

// securityByPath reads a path's SDDL and attributes by name (following a
// link to its target).
func securityByPath(absPath string, secInfo windows.SECURITY_INFORMATION) (sddl string, attrs uint32) {
	absPath = APIPath(absPath)
	sd, err := windows.GetNamedSecurityInfo(absPath, windows.SE_FILE_OBJECT, secInfo)
	if err != nil && secInfo&windows.SACL_SECURITY_INFORMATION != 0 {
		// The audit list could not be read for this one: keep the rest.
		sd, err = windows.GetNamedSecurityInfo(absPath, windows.SE_FILE_OBJECT, secInfo&^windows.SACL_SECURITY_INFORMATION)
	}
	if err == nil && sd != nil {
		sddl = sd.String()
	}
	if pathW, pErr := windows.UTF16PtrFromString(absPath); pErr == nil {
		if a, aErr := windows.GetFileAttributes(pathW); aErr == nil {
			attrs = a
		}
	}
	return sddl, attrs
}

func (c *NTFSMetaCollector) incErr() {
	c.mu.Lock()
	c.errors++
	c.mu.Unlock()
}

// dropUnstored marks the large streams a backup did not store (StoreStreams
// was not run) as recorded by name only, so a restore never writes them as
// empty. Called with c.mu held.
func (c *NTFSMetaCollector) dropUnstored() {
	for _, p := range c.pending {
		if p.Entry.pending {
			p.Entry.pending = false
			p.Entry.Skipped = "larger than the details file keeps, and this backup did not store it"
			c.streams--
			c.streamsSkipped++
		}
	}
}

// Finalize serializes the collected metadata to gzipped JSON. Returns nil if
// nothing was collected (e.g. empty directory).
func (c *NTFSMetaCollector) Finalize() ([]byte, error) {
	c.mu.Lock()
	c.dropUnstored()
	c.closeHeld()
	// Update finalized counters before releasing the lock on meta
	c.meta.Collected = c.meta.EntryCount()
	c.meta.Errors = c.errors
	err := c.meta.finishCollected()
	c.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return SerializeFileMeta(c.meta)
}

// FinalizeRaw finalizes the counters (same as Finalize) but returns the raw,
// ungzipped *BackupFileMeta instead of a serialized blob. Used by the
// multi-archive backup path, which aggregates every directory's metadata into
// ONE combined blob per snapshot rather than uploading one blob per directory
// (see CombinedBackupFileMeta). Returns nil if nothing was collected. Entries
// of a large walk may be kept on disk (BackupFileMeta.EntriesOnDisk): read
// them with EachEntry, and Close the result once it is stored.
func (c *NTFSMetaCollector) FinalizeRaw() (*BackupFileMeta, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dropUnstored()
	c.closeHeld()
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

// Stats returns entry count, unique SDDL count, and error count.
func (c *NTFSMetaCollector) Stats() (entries, uniqueSDDLs, errors int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.meta.EntryCount(), len(c.meta.SDDLs), c.errors
}
