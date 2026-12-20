package imagefs

// Browsing and copying files out of a disk image, the part the app's Restore
// page and the text window share: the volumes of every disk with their file
// lists, the folder a volume is shown under, picking a folder's entries, and
// writing the picked files to a folder.

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// Disk is one disk image to read: its partition table and file systems are
// read through R.
type Disk struct {
	Name string // "drive-scsi0.img.fidx"
	R    io.ReaderAt
	Size int64
	// SetPrefetch turns the reader's read-ahead on or off (nil: nothing to
	// switch). Listing a Linux file system jumps about the disk, where
	// read-ahead only fetches chunks nobody reads.
	SetPrefetch func(on bool)
}

// ImageVolume is one browsable volume of a disk image.
type ImageVolume struct {
	Display string // the folder name the tree shows it under
	Disk    string // Disk.Name
	Start   int64  // partition offset in the image
	Size    int64
	FS      string // "NTFS", "ext4"...
	// CaseInsensitive: names match without regard to case (NTFS, FAT).
	CaseInsensitive bool
	Entries         []Entry // sorted by path; nil until listed
	Vol             Volume  // opened file system, for Open
}

// VolumeName is the folder a volume is shown and restored under:
// "Partition 3 - Windows (NTFS, 127.3 GB)", with "Disk 2 " in front when the
// snapshot has more than one disk.
func VolumeName(p Partition, label, fsName string, disk, disks int) string {
	name := fmt.Sprintf("Partition %d", p.Number)
	if p.Number == 0 {
		name = "Whole disk"
	}
	if label = strings.TrimSpace(strings.NewReplacer("/", "_", "\\", "_", ":", "_").Replace(label)); label != "" {
		name += " - " + label
	}
	name += " (" + fsName + ", " + HumanBytes(p.Size) + ")"
	if disks > 1 {
		name = fmt.Sprintf("Disk %d %s", disk, name)
	}
	return name
}

// WithoutSystemFolders leaves out "System Volume Information" (shadow copy
// storage, restore points: often gigabytes, never wanted back, and never in a
// folder backup) and, on Linux volumes, the snapshot store a machine backup
// kept at the root (.pbs_snapshot_N.cow; its blocks are left out of newer
// images), keeping the entries' order.
func WithoutSystemFolders(entries []Entry) []Entry {
	const svi = "system volume information"
	out := entries[:0]
	for _, e := range entries {
		p := strings.ToLower(e.Path)
		if p == svi || strings.HasPrefix(p, svi+"/") {
			continue
		}
		if !e.IsDir && strings.HasPrefix(p, ".pbs_snapshot_") && strings.HasSuffix(p, ".cow") && !strings.Contains(p, "/") {
			continue
		}
		out = append(out, e)
	}
	return out
}

// UnsafeEntryPath says why an entry's path (its names joined with /, as the
// volume's listing gives it) must not be restored, "" when it may. A name is
// taken from the disk image as it is written there, so a crafted volume can
// hold any bytes: an empty name, "." or "..", a NUL, and on Windows a \ (a
// folder separator there), a : (a drive or a stream) or a / inside a name
// would lead the file out of the folder it is restored to. No volume of a
// real system has such names, so they are refused everywhere.
func UnsafeEntryPath(p string) string {
	return unsafeEntryPathFor(p, runtime.GOOS == "windows")
}

func unsafeEntryPathFor(p string, windows bool) string {
	if p == "" {
		return "the entry has no name"
	}
	for _, name := range strings.Split(p, "/") {
		switch {
		case name == "" || name == "." || name == "..":
			return fmt.Sprintf("the name %q in %q is not a file name: it is not restored", name, p)
		case strings.ContainsRune(name, 0):
			return fmt.Sprintf("a name in %q holds a NUL character: it is not restored", p)
		case windows && strings.ContainsAny(name, `\:`):
			return fmt.Sprintf("the name %q in %q holds a \\ or a :, which Windows takes as a path: it is not restored", name, p)
		}
	}
	return ""
}

// PickEntries returns the entries a selection of rel (a volume-relative
// path, "" for the whole volume) covers: the entry itself and, for a folder,
// everything below it. entries are sorted by path.
func PickEntries(entries []Entry, rel string) []Entry {
	if rel == "" {
		return entries
	}
	var out []Entry
	i := sort.Search(len(entries), func(i int) bool { return entries[i].Path >= rel })
	if i < len(entries) && entries[i].Path == rel {
		out = append(out, entries[i])
	}
	prefix := rel + "/"
	j := sort.Search(len(entries), func(i int) bool { return entries[i].Path >= prefix })
	for ; j < len(entries) && strings.HasPrefix(entries[j].Path, prefix); j++ {
		out = append(out, entries[j])
	}
	return out
}

// OpenVolumes finds the browsable volumes of every disk and, when list is
// set, lists their files (without the system folders). Partitions that cannot
// be read (BitLocker, swap, LVM, unknown) are returned in skipped with the
// reason, and left out. progress, if set, is told how the listing goes. No
// volume at all is an error that names what was found.
func OpenVolumes(disks []Disk, list bool, cancel func() bool, progress func(string)) (vols []ImageVolume, skipped []string, err error) {
	for di, d := range disks {
		parts, err := ReadPartitions(d.R, d.Size)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", d.Name, err)
		}
		for _, p := range parts {
			if p.FS == "swap" || p.FS == "lvm" || p.FS == "" {
				skipped = append(skipped, d.Name+" "+p.Label())
				continue
			}
			vol, err := OpenVolume(p.FS, io.NewSectionReader(d.R, p.Start, p.Size), p.Size)
			if err != nil {
				skipped = append(skipped, fmt.Sprintf("%s %s (%v)", d.Name, p.Label(), err))
				continue
			}
			v := ImageVolume{Display: VolumeName(p, vol.Label(), vol.FSName(), di+1, len(disks)), Disk: d.Name,
				Start: p.Start, Size: p.Size, FS: vol.FSName(), CaseInsensitive: vol.CaseInsensitive(), Vol: vol}
			if list {
				// NTFS reads its file table in order, which read-ahead helps.
				off := d.SetPrefetch != nil && v.FS != "NTFS"
				if off {
					d.SetPrefetch(false)
				}
				last := time.Time{}
				v.Entries, err = vol.List(cancel, func(done, total int64) {
					if progress != nil && time.Since(last) >= 2*time.Second {
						last = time.Now()
						progress(fmt.Sprintf("Listing %s: %d of %d MB of the file table read", v.Display, done>>20, total>>20))
					}
				})
				if off {
					d.SetPrefetch(true)
				}
				if err != nil {
					return nil, nil, fmt.Errorf("%s: %w", v.Display, err)
				}
				v.Entries = WithoutSystemFolders(v.Entries)
			}
			vols = append(vols, v)
		}
	}
	if len(vols) == 0 {
		return nil, skipped, fmt.Errorf("this disk image has no volume that can be browsed (found: %s)", strings.Join(skipped, "; "))
	}
	return vols, skipped, nil
}

// Pick is one entry to write out, and where.
type Pick struct {
	Vol   *ImageVolume
	Entry Entry
	Dest  string // the path to write
}

// ExtractOptions are the choices of one Extract.
type ExtractOptions struct {
	Overwrite bool // replace what is already there (else it is kept)
	KeepFiles bool // with Overwrite: no file replaces anything, only links do
	KeepLinks bool // with Overwrite: no link replaces anything, only files do
	Times     bool // set modification times
	Perms     bool // set the permissions of a Linux volume's files
	Owners    bool // set owners of a Linux volume's files (only as root)
	Verify    bool // read each file back and compare it with the image
	// Meta is which details of an NTFS volume's files are put back (on
	// Windows: permissions, owners, streams, extended attributes, attributes,
	// creation times; see Restorer). The zero value puts none back.
	Meta MetaChoices
	// Log, if set, gets what could not be put back.
	Log func(string)
}

// ExtractResult is what Extract did.
type ExtractResult struct {
	Files, Folders, Kept, Verified int
	Failed                         []string // "path: reason"
	// Skipped are links left out for a reason that is not a failure (made only
	// by an administrator, a Windows link on another system): "path: reason".
	Skipped []string
	// Notes say which details could not be put back, one line each.
	Notes []string
}

// Extract writes the picked entries to their destinations: folders, files
// (through a .part file, so a stopped copy leaves no half file) and symbolic
// links, then the folders' times. A file that is already there is kept unless
// Overwrite. One bad file is listed in Failed and does not stop the rest.
// Contents, times and, from a Linux volume, permissions (and owners as root)
// come back; from an NTFS volume, on Windows, so do the permissions, owners,
// alternate data streams, extended attributes, attributes and creation times
// o.Meta asks for, and symbolic links and junctions are made again. An
// EFS-encrypted file is not written (its content in the image is the encrypted
// data) and is listed in Failed with the reason.
func Extract(picks []Pick, o ExtractOptions, cancel func() bool, onFile func(path string), onWrite func(n int64)) (ExtractResult, error) {
	var res ExtractResult
	fail := func(dest string, err error) { res.Failed = append(res.Failed, dest+": "+err.Error()) }
	rs := NewRestorer(o.Meta, o.Log)
	names := NewNames()
	var restored, linkPicks []Pick // for the permissions, last of all; links to make
	keepDir := map[string]bool{}   // folders that were there already: their permissions stay
	// Each volume's files in the order the file system keeps them (one read
	// pass over its file table).
	sort.SliceStable(picks, func(i, j int) bool {
		if picks[i].Vol != picks[j].Vol {
			return picks[i].Vol.Display < picks[j].Vol.Display
		}
		return picks[i].Entry.Record < picks[j].Entry.Record
	})
	// Folders first, so that one that was already there is told from one a
	// file made on the way to it.
	isFolder := func(p Pick) bool { return p.Entry.IsDir && !p.Entry.Symlink }
	sort.SliceStable(picks, func(i, j int) bool { return isFolder(picks[i]) && !isFolder(picks[j]) })
	var dirs []Pick
	for _, p := range picks {
		if cancel != nil && cancel() {
			return res, ErrCancelled
		}
		if p.Dest == "" {
			continue
		}
		if onFile != nil {
			onFile(p.Dest)
		}
		switch {
		case p.Entry.Symlink:
			// After the folders: making a link makes the folder it is in.
			linkPicks = append(linkPicks, p)
		case p.Entry.IsDir:
			if why := names.Folder(p.Entry.Path, p.Dest); why != "" {
				fail(p.Dest, errors.New(why))
				continue
			}
			if _, err := os.Lstat(OSPath(p.Dest)); err == nil && !o.Overwrite {
				keepDir[p.Dest] = true
			}
			if err := os.MkdirAll(OSPath(p.Dest), 0o755); err != nil {
				fail(p.Dest, err)
				continue
			}
			rs.Data(p.Vol.Vol, p.Dest, p.Entry)
			dirs = append(dirs, p)
			res.Folders++
		default:
			if p.Vol.FS == "NTFS" {
				if why := NTFSSkipReason(p.Entry); why != "" {
					fail(p.Dest, errors.New(why))
					continue
				}
			}
			f, err := p.Vol.Vol.Open(p.Entry)
			if err != nil {
				fail(p.Dest, err)
				continue
			}
			kept, ok, err := writeFile(p, f, o, rs, names, onWrite)
			switch {
			case err != nil:
				fail(p.Dest, err)
			case kept:
				res.Kept++
			default:
				res.Files++
				restored = append(restored, p)
				if ok {
					res.Verified++
				}
			}
		}
	}
	// The deepest first: in a damaged or crafted image one may be below another,
	// and would be made where that one leads.
	sort.SliceStable(linkPicks, func(i, j int) bool { return len(linkPicks[i].Dest) > len(linkPicks[j].Dest) })
	for _, p := range linkPicks {
		if p.Entry.ReparseTag == 0 {
			kept, err := writeLink(p, names, o.Overwrite && !o.KeepLinks)
			switch {
			case err != nil:
				fail(p.Dest, err)
			case kept:
				res.Kept++
			default:
				res.Files++
			}
			continue
		}
		// A symbolic link or junction of an NTFS volume.
		reason, expected := names.Claim(p.Entry.Path, p.Dest, o.Overwrite && !o.KeepLinks)
		if reason == "" {
			if reason, expected = rs.Link(p.Dest, p.Entry, o.Overwrite && !o.KeepLinks); reason != "" {
				names.Drop(p.Dest)
			}
		}
		switch {
		case reason == "":
			res.Files++
			restored = append(restored, p)
		case reason == "already exists":
			res.Kept++
		case expected:
			res.Skipped = append(res.Skipped, p.Dest+": "+reason)
		default:
			fail(p.Dest, errors.New(reason))
		}
	}
	// Folders last, deepest first: writing into a folder changes its time, and
	// a read-only folder must not stop what goes into it.
	sort.SliceStable(dirs, func(i, j int) bool { return len(dirs[i].Dest) > len(dirs[j].Dest) })
	for _, d := range dirs {
		rs.Created(d.Dest, d.Entry)
		applyMeta(d.Dest, d.Entry, o)
	}
	// Permissions last, as a folder restore has them: a restrictive DACL must
	// not stop the writing or the folder times. A folder before what is in it:
	// setting it passes its entries on to all that does not refuse them, and a
	// file with an old style list, set already, would gain them.
	for i := len(dirs) - 1; i >= 0; i-- {
		if d := dirs[i]; !keepDir[d.Dest] {
			_, _, _ = rs.Permissions(d.Vol.Vol, d.Dest, d.Entry)
		}
	}
	for _, p := range restored {
		_, _, _ = rs.Permissions(p.Vol.Vol, p.Dest, p.Entry)
	}
	// The attributes after that: changing permissions sets the archive
	// attribute again, and a folder marked compressed would compress what is
	// made in it afterwards.
	for _, p := range restored {
		rs.Attributes(p.Dest, p.Entry)
	}
	for _, d := range dirs {
		if !keepDir[d.Dest] {
			rs.Attributes(d.Dest, d.Entry)
		}
	}
	res.Notes = rs.Notes()
	return res, nil
}

func writeLink(p Pick, names Names, overwrite bool) (kept bool, err error) {
	target := p.Entry.LinkTarget
	if target == "" {
		return false, errors.New("symbolic link whose target this file system reader does not give")
	}
	if why, expected := names.Claim(p.Entry.Path, p.Dest, overwrite); expected {
		return true, nil
	} else if why != "" {
		return false, errors.New(why)
	}
	if err := MakeLink(p.Dest, func() error { return os.Symlink(target, OSPath(p.Dest)) }); err != nil {
		names.Drop(p.Dest)
		return false, fmt.Errorf("symbolic link to %s not created: %w", target, err)
	}
	return false, nil
}

// writeFile copies one file to p.Dest through a .part file. kept: the file was
// already there and is left alone. verified: it was read back and matches.
func writeFile(p Pick, f FileReader, o ExtractOptions, rs *Restorer, names Names, onWrite func(int64)) (kept, verified bool, err error) {
	osd := OSPath(p.Dest) // the \\?\ form for a name ending in a dot or space
	if why, expected := names.Claim(p.Entry.Path, p.Dest, o.Overwrite && !o.KeepFiles); expected {
		return true, false, nil
	} else if why != "" {
		return false, false, errors.New(why)
	}
	placed := false
	defer func() {
		if !placed {
			names.Drop(p.Dest)
		}
	}()
	tmp, err := os.CreateTemp(filepath.Dir(osd), partTempPattern(filepath.Base(p.Dest)))
	if err != nil {
		return false, false, err
	}
	h := sha256.New()
	// Compression and sparseness of an NTFS file are put back on the new file
	// before its content is written.
	out, finish := rs.OpenOutput(tmp, p.Entry)
	_, cerr := io.Copy(io.MultiWriter(out, h), &countingReader{r: io.NewSectionReader(f, 0, f.Size()), onRead: onWrite})
	if e := finish(); cerr == nil {
		cerr = e
	}
	if e := tmp.Close(); cerr == nil {
		cerr = e
	}
	if cerr != nil {
		_ = os.Remove(tmp.Name())
		return false, false, cerr
	}
	if err := names.Place(tmp.Name(), p.Dest); err != nil {
		_ = os.Remove(tmp.Name())
		return false, false, err
	}
	placed = true
	if o.Verify {
		back, err := os.Open(osd)
		if err != nil {
			return false, false, fmt.Errorf("verify: %w", err)
		}
		hb := sha256.New()
		_, err = io.Copy(hb, back)
		_ = back.Close()
		if err != nil {
			return false, false, fmt.Errorf("verify: %w", err)
		}
		if !bytes.Equal(h.Sum(nil), hb.Sum(nil)) {
			return false, false, errors.New("the restored file does not match the disk image")
		}
		verified = true
	}
	// Streams and extended attributes first (writing a stream changes the
	// modification time), then the times, then the attributes (a read-only
	// file takes no more writes).
	rs.Data(p.Vol.Vol, p.Dest, p.Entry)
	applyMeta(p.Dest, p.Entry, o)
	rs.Created(p.Dest, p.Entry)
	return false, verified, nil
}

// applyMeta sets a restored file's or folder's time, and from a Linux volume
// its permissions and owner. What the platform cannot do is left undone.
func applyMeta(dest string, e Entry, o ExtractOptions) {
	if o.Perms && e.Mode != 0 && runtime.GOOS != "windows" {
		_ = os.Chmod(dest, os.FileMode(e.Mode&0o7777))
	}
	if o.Owners && e.HasOwner && runtime.GOOS != "windows" && os.Geteuid() == 0 {
		_ = os.Lchown(dest, int(e.UID), int(e.GID))
	}
	if o.Times && e.MTime > 0 {
		mt := time.Unix(UnixSeconds(e.MTime), (e.MTime%10000000)*100)
		_ = os.Chtimes(OSPath(dest), mt, mt)
	}
}

type countingReader struct {
	r      io.Reader
	onRead func(int64)
}

func (c *countingReader) Read(b []byte) (int, error) {
	n, err := c.r.Read(b)
	if n > 0 && c.onRead != nil {
		c.onRead(int64(n))
	}
	return n, err
}
