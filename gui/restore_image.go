package main

import (
	"crypto/sha256"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"pbscommon"

	"github.com/salvanza/salvanza_client/gui/imagefs"
)

// imagefs cannot import pbscommon, so it is handed the OS path mapping (the
// \\?\ form for a name ending in a dot or space, or a device name, and for a
// long path handed to Windows directly).
func init() {
	imagefs.OSPath = pbscommon.OSPath
	imagefs.APIPath = pbscommon.APIPath
	imagefs.NewNames = func() imagefs.Names { return new(pbscommon.RestoreNames) }
	imagefs.ReplaceWith = pbscommon.ReplaceWith
}

// Files from a machine (disk image) backup: a snapshot whose only archives
// are drive-*.img.fidx is browsed and restored by reading the partition
// table and the file systems inside the image (gui/imagefs: NTFS, FAT,
// exFAT, ext2/3/4, XFS) straight from the fixed index, fetching only the
// chunks that hold what is being read. The tree shows one folder per volume
// ("Partition 3 - Windows (NTFS, 127.3 GB)"); restore writes to another
// folder, never over the live disk.

// snapshotDetails remembers each listed snapshot's type and manifest files,
// keyed by server, datastore, namespace, ID and time, so the browse and
// restore calls (which carry only an ID and a time) can tell a vm/ snapshot
// or a disk image when they meet one.
var snapshotDetails sync.Map

func snapshotDetailsKey(baseURL, datastore, namespace, backupID string, unix int64) string {
	return fmt.Sprintf("%s|%s|%s|%s|%d", baseURL, datastore, namespace, backupID, unix)
}

func rememberSnapshot(baseURL, datastore, namespace string, info SnapshotInfo) {
	k := snapshotDetailsKey(baseURL, datastore, namespace, info.BackupID, info.BackupTime.Unix())
	// A host and a vm snapshot with the same ID and time: keep the one with
	// folder archives, which is what the restore tree has always shown.
	if prev, ok := snapshotDetails.Load(k); ok && hasDataArchive(prev.(SnapshotInfo).Files) && !hasDataArchive(info.Files) {
		return
	}
	snapshotDetails.Store(k, info)
}

func hasDataArchive(files []string) bool {
	for _, f := range files {
		if isDataArchive(f) {
			return true
		}
	}
	return false
}

// imageArchives lists a snapshot's disk images (drive-*.img.fidx), sorted.
func imageArchives(files []string) []string {
	var out []string
	for _, f := range files {
		if strings.HasSuffix(f, ".img.fidx") {
			out = append(out, f)
		}
	}
	sort.Strings(out)
	return out
}

// fillSnapshotKind sets opts.BackupType and the manifest file list from the
// snapshot list (listing the snapshots once if this one has not been seen).
// Best effort: on failure the options stay as they were ("host", no files),
// which is how every folder snapshot behaved before.
func fillSnapshotKind(opts *RestoreOptions) {
	if opts.snapshotFiles != nil || opts.BackupID == "" {
		return
	}
	k := snapshotDetailsKey(opts.BaseURL, opts.Datastore, opts.Namespace, opts.BackupID, opts.SnapshotTime.Unix())
	v, ok := snapshotDetails.Load(k)
	if !ok {
		if _, err := ListSnapshotsInline(opts.BaseURL, opts.AuthID, opts.Secret, opts.Ticket, opts.CSRFToken,
			opts.Datastore, opts.Namespace, opts.CertFingerprint, opts.BackupID); err != nil {
			writeBackupLog(fmt.Sprintf("Snapshot details for %s@%d not found: %v", opts.BackupID, opts.SnapshotTime.Unix(), err))
			return
		}
		if v, ok = snapshotDetails.Load(k); !ok {
			return
		}
	}
	info := v.(SnapshotInfo)
	if opts.BackupType == "" {
		opts.BackupType = info.BackupType
	}
	opts.snapshotFiles = append([]string{}, info.Files...)
}

func (o RestoreOptions) backupType() string {
	if o.BackupType == "" {
		return "host"
	}
	return o.BackupType
}

// isImageSnapshot: the snapshot holds disk images and no folder archive.
func isImageSnapshot(opts RestoreOptions) bool {
	return len(imageArchives(opts.snapshotFiles)) > 0 && !hasDataArchive(opts.snapshotFiles)
}

// imageVolume is one browsable volume of a disk-image snapshot.
type imageVolume struct {
	Display string // the folder name the tree shows it under
	Archive string // drive-sata0.img.fidx
	Start   int64  // partition offset in the image
	Size    int64
	FS      string          // "NTFS", "ext4"...
	Entries []imagefs.Entry // sorted by path, with what Open needs to find each file
	// CaseInsensitive: names match without regard to case (NTFS, FAT).
	CaseInsensitive bool
	// Serial is an NTFS volume's serial number (HasSerial), which finds a
	// machine set's folder after its partition moved (pickImagePart).
	Serial    uint64 `json:",omitempty"`
	HasSerial bool   `json:",omitempty"`
}

// imageListing keeps the volumes of the last image snapshot listed, so a
// restore right after browsing does not read the master file tables again.
var imageListing struct {
	sync.Mutex
	key  snapshotCacheKey
	vols []imageVolume
}

// imageSession is an open reader session on a disk-image snapshot.
type imageSession struct {
	client  *pbscommon.PBSClient
	readers map[string]*pbscommon.DIDXReaderAt
	sizes   map[string]int64
}

func openImageSession(opts RestoreOptions, cancel func() bool) (*imageSession, error) {
	client := &pbscommon.PBSClient{
		BaseURL: opts.BaseURL, CertFingerPrint: opts.CertFingerprint, AuthID: opts.AuthID, Secret: opts.Secret,
		Ticket: opts.Ticket, CSRFToken: opts.CSRFToken, Datastore: opts.Datastore, Namespace: opts.Namespace,
		Insecure: opts.CertFingerprint != "", Crypt: opts.Crypt,
		Manifest: pbscommon.BackupManifest{BackupID: opts.BackupID, BackupTime: opts.SnapshotTime.Unix()},
		Trace:    debugTrace(opts.Ctx), // debug logging: into the backup log
	}
	client.Connect(true, opts.backupType())
	s := &imageSession{client: client, readers: map[string]*pbscommon.DIDXReaderAt{}, sizes: map[string]int64{}}
	for _, a := range imageArchives(opts.snapshotFiles) {
		ra, size, err := client.NewFIDXReaderAt(a, 32, nil)
		if err != nil {
			client.Close()
			return nil, fmt.Errorf("open disk image %s: %w", a, err)
		}
		ra.SetBlobCacheBytes(pbscommon.ImageBrowseCacheBytes())
		ra.SetContext(opts.Ctx)
		ra.SetCancelCheck(cancel)
		s.readers[a], s.sizes[a] = ra, size
	}
	return s, nil
}

func (s *imageSession) close() { s.client.Close() }

// volumeName is the folder a volume is shown and restored under:
// "Partition 3 - Windows (NTFS, 127.3 GB)", with "Disk 2 " in front when the
// snapshot has more than one disk.
// The naming, the system-folder filter and the selection are shared with the
// text window (gui/imagefs/browse.go).
func volumeName(p imagefs.Partition, label, fsName string, disk, disks int) string {
	return imagefs.VolumeName(p, label, fsName, disk, disks)
}

// openImageVolumes finds the browsable volumes in every disk of the session
// and, when list is set, lists their files. Partitions that cannot be read
// (BitLocker, swap, LVM, unknown) are logged and left out.
func openImageVolumes(s *imageSession, opts RestoreOptions, list bool, cancel func() bool) ([]imageVolume, map[string]imagefs.Volume, error) {
	archives := imageArchives(opts.snapshotFiles)
	var vols []imageVolume
	opened := map[string]imagefs.Volume{}
	var skipped []string
	for di, a := range archives {
		ra := s.readers[a]
		parts, err := imagefs.ReadPartitions(ra, s.sizes[a])
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", a, err)
		}
		for _, p := range parts {
			if p.FS == "swap" || p.FS == "lvm" || p.FS == "" {
				skipped = append(skipped, a+" "+p.Label())
				continue
			}
			vol, err := imagefs.OpenVolume(p.FS, io.NewSectionReader(ra, p.Start, p.Size), p.Size)
			if err != nil {
				skipped = append(skipped, fmt.Sprintf("%s %s (%v)", a, p.Label(), err))
				continue
			}
			v := imageVolume{Display: volumeName(p, vol.Label(), vol.FSName(), di+1, len(archives)), Archive: a, Start: p.Start, Size: p.Size,
				FS: vol.FSName(), CaseInsensitive: vol.CaseInsensitive()}
			if p.FS == "ntfs" {
				v.Serial, v.HasSerial = imagefs.NTFSSerial(ra, p.Start)
			}
			if list {
				start := time.Now()
				last := time.Time{}
				// NTFS reads its file table in order, which read-ahead helps;
				// the Linux file systems jump between inode tables and folder
				// blocks all over the disk, where read-ahead only fetches
				// chunks nobody reads.
				sequential := v.FS == "NTFS"
				if !sequential {
					ra.SetPrefetchEnabled(false)
				}
				fetched0 := ra.Stats().ChunksFetched
				v.Entries, err = vol.List(cancel, func(done, total int64) {
					if time.Since(last) >= 2*time.Second {
						last = time.Now()
						writeBackupLog(fmt.Sprintf("Listing %s: %d of %d MB of the file table read", v.Display, done>>20, total>>20))
					}
				})
				if !sequential {
					ra.SetPrefetchEnabled(true)
				}
				if err != nil {
					return nil, nil, fmt.Errorf("%s: %w", v.Display, err)
				}
				v.Entries = withoutSystemFolders(v.Entries)
				writeBackupLog(fmt.Sprintf("Listed %s: %d entries in %v (%d chunks read)", v.Display, len(v.Entries),
					time.Since(start).Round(time.Millisecond), ra.Stats().ChunksFetched-fetched0))
			}
			vols = append(vols, v)
			opened[v.Display] = vol
		}
	}
	if len(skipped) > 0 {
		writeBackupLog("Disk image partitions not browsable: " + strings.Join(skipped, "; "))
	}
	if len(vols) == 0 {
		return nil, nil, fmt.Errorf("this disk image has no volume that can be browsed (found: %s)", strings.Join(skipped, "; "))
	}
	return vols, opened, nil
}

// withoutSystemFolders leaves out "System Volume Information" (shadow copy
// storage, restore points: often gigabytes, never wanted back, and never in a
// folder backup) and, on Linux volumes, the snapshot store a machine backup
// kept at the root (.pbs_snapshot_N.cow; its blocks are left out of newer
// images), keeping the entries' order.
func withoutSystemFolders(entries []imagefs.Entry) []imagefs.Entry {
	return imagefs.WithoutSystemFolders(entries)
}

// listImageSnapshot is assembleSnapshotTree for a disk-image snapshot.
func listImageSnapshot(opts RestoreOptions, cancel func() bool) ([]SnapshotEntry, error) {
	key := buildSnapshotCacheKey(opts)
	vols, cached := loadImageVolumes(key)
	if cached {
		writeBackupLog(fmt.Sprintf("Disk image file lists of %s from the cache", opts.BackupID))
	} else {
		s, err := openImageSession(opts, cancel)
		if err != nil {
			return nil, err
		}
		defer s.close()
		if vols, _, err = openImageVolumes(s, opts, true, cancel); err != nil {
			return nil, err
		}
		if err := saveImageVolumes(key, vols); err != nil {
			writeBackupLog(fmt.Sprintf("Disk image file lists not cached: %v", err))
		}
	}
	imageListing.Lock()
	imageListing.key, imageListing.vols = key, vols
	imageListing.Unlock()

	var out []SnapshotEntry
	for _, v := range vols {
		out = append(out, SnapshotEntry{Path: v.Display, IsDir: true})
		for _, e := range v.Entries {
			out = append(out, SnapshotEntry{Path: v.Display + "/" + e.Path, IsDir: e.IsDir, Size: e.Size, ModTime: imagefs.UnixSeconds(e.MTime)})
		}
	}
	return out, nil
}

// pickEntries returns the entries a selection of rel (a volume-relative
// path, "" for the whole volume) covers: the entry itself and, for a folder,
// everything below it. entries are sorted by path.
func pickEntries(entries []imagefs.Entry, rel string) []imagefs.Entry {
	return imagefs.PickEntries(entries, rel)
}

// restoreImageSnapshot is RestoreSnapshotInline for a disk-image snapshot.
// Files go to another folder (abs: dest/<volume>/<path>; flat: below the
// selection's common folder), or, for a caller that gives each volume a root
// (ArchiveRoots keyed by volume name, Mode original), under that root.
// Modification times are restored, on Linux a Linux volume's modes (and
// owners as root), and on Windows what an NTFS volume records, each as its own
// choice of the folder restore's (imagefs.Restorer): permissions and owners
// from $Secure, alternate data streams and extended attributes, the file
// attributes (read-only, hidden, system, archive and the rest Windows lets a
// program set, NTFS compression, sparse files), creation times, and symbolic
// links and junctions. An EFS-encrypted file is not written (its content in
// the image is the encrypted data) and is reported as failed with the reason.
func restoreImageSnapshot(opts RestoreOptions, mode RestoreMode, progress func(float64, string), stage func(string, string)) error {
	if mode == RestoreModeOriginal && opts.ArchiveRoots == nil {
		return fmt.Errorf("files from a disk image are restored to another folder: choose \"alternate location\"")
	}
	var rewriter pbscommon.PathRewriter
	if mode != RestoreModeOriginal {
		var err error
		if rewriter, err = buildPathRewriter(opts, nil); err != nil {
			return err
		}
	}
	cancelled := func() bool { return opts.Ctx != nil && opts.Ctx.Err() != nil }

	stage("locating", "")
	progress(0.03, "Opening the disk image...")
	s, err := openImageSession(opts, cancelled)
	if err != nil {
		return err
	}
	defer s.close()

	// Volumes and their file lists: from the browse just done, else read now.
	key := buildSnapshotCacheKey(opts)
	imageListing.Lock()
	var vols []imageVolume
	if imageListing.key == key {
		vols = imageListing.vols
	}
	imageListing.Unlock()
	_, opened, err := openImageVolumes(s, opts, false, cancelled)
	if err != nil {
		return err
	}
	if vols == nil {
		if c, ok := loadImageVolumes(key); ok {
			vols = c
		}
	}
	if vols == nil {
		progress(0.04, "Reading the disk image's file tables...")
		if vols, opened, err = openImageVolumes(s, opts, true, cancelled); err != nil {
			return err
		}
		if err := saveImageVolumes(key, vols); err != nil {
			writeBackupLog(fmt.Sprintf("Disk image file lists not cached: %v", err))
		}
	}

	// What to restore, and where each item goes. Three kinds of selection:
	//   - IncludePaths from the Restore tree: "<volume>/<path>", to another
	//     folder through the usual rewriter (abs or flat);
	//   - ArchiveIncludes keyed by a machine set's folder base ("drive-sata0
	//     .img.fidx@<offset>:<folder>", Undelete and Roll back): paths
	//     relative to that folder, back into it (ArchiveRoots, Mode original)
	//     or to dest/<folder name>/...;
	//   - ArchiveIncludes keyed by a volume name, like the tree.
	// No selection means everything.
	type pick struct {
		vol   *imageVolume
		entry imagefs.Entry
		dest  string
	}
	var picks []pick
	seen := map[string]bool{}
	// unsafe are the entries whose names could lead out of the folder
	// restored to (imagefs.UnsafeEntryPath): reported, never joined to a
	// destination.
	var unsafe []pbscommon.PXARExtractedFile
	add := func(v *imageVolume, rel string, dest func(e imagefs.Entry) string) {
		for _, e := range pickEntries(v.Entries, rel) {
			if k := v.Display + "/" + e.Path; !seen[k] {
				seen[k] = true
				if why := imagefs.UnsafeEntryPath(e.Path); why != "" {
					// Logged with the others (SKIPPED (error)) under its path
					// in the image, as it has no place to be restored to.
					unsafe = append(unsafe, pbscommon.PXARExtractedFile{Path: k, ArchivePath: k, Size: e.Size, IsDir: e.IsDir,
						Skipped: true, Ext: &pbscommon.PXARFileExtras{SkipReason: why}})
					continue
				}
				if d := dest(e); d != "" {
					picks = append(picks, pick{v, e, d})
				}
			}
		}
	}
	viaRewriter := func(v *imageVolume) func(imagefs.Entry) string {
		return func(e imagefs.Entry) string {
			if rewriter == nil {
				return ""
			}
			return rewriter(v.Display + "/" + e.Path)
		}
	}
	// volumeAt finds a machine set's folder volume: by the live folder's
	// volume serial number when root is known (the partition may have moved
	// since this snapshot), else by its offset.
	volumeAt := func(archive string, offset int64, root string) *imageVolume {
		var idx []int
		var cands []imagePart
		for i := range vols {
			if vols[i].Archive == archive {
				idx = append(idx, i)
				cands = append(cands, imagePart{start: vols[i].Start, serial: vols[i].Serial, hasSerial: vols[i].HasSerial})
			}
		}
		live, liveOK := uint32(0), false
		if root != "" {
			live, liveOK = liveVolumeSerial(root)
		}
		if k := pickImagePart(cands, offset, live, liveOK); k >= 0 {
			return &vols[idx[k]]
		}
		return nil
	}
	includes := pbscommon.NormalizeIncludes(opts.IncludePaths)
	switch {
	case opts.ArchiveIncludes != nil:
		for key, rels := range opts.ArchiveIncludes {
			if ib, ok := parseImageBase(key); ok {
				root := opts.ArchiveRoots[key]
				v := volumeAt(ib.archive, ib.offset, root)
				if v == nil {
					return fmt.Errorf("%s: no browsable volume at %d in the disk image, nor one with the volume serial number of %s", ib.archive, ib.offset, root)
				}
				sub := ib.sub
				if v.CaseInsensitive {
					sub = exactCasePath(v.Entries, ib.sub)
				}
				folderName := v.Display
				if sub != "" {
					folderName = sub[strings.LastIndexByte(sub, '/')+1:]
				}
				dest := func(e imagefs.Entry) string {
					rel := e.Path
					if sub != "" {
						rel = strings.TrimPrefix(e.Path, sub+"/")
					}
					if mode == RestoreModeOriginal {
						if root == "" {
							return ""
						}
						return filepath.Join(filepath.Clean(root), filepath.FromSlash(rel))
					}
					return rewriter(folderName + "/" + rel)
				}
				for _, rel := range rels {
					rel = strings.Trim(strings.ReplaceAll(rel, "\\", "/"), "/")
					if sub != "" {
						rel = sub + "/" + rel
					}
					add(v, rel, dest)
				}
				continue
			}
			for i := range vols {
				if vols[i].Display != key {
					continue
				}
				v := &vols[i]
				dest := viaRewriter(v)
				if mode == RestoreModeOriginal {
					root := opts.ArchiveRoots[key]
					dest = func(e imagefs.Entry) string {
						if root == "" {
							return ""
						}
						return filepath.Join(filepath.Clean(root), filepath.FromSlash(e.Path))
					}
				}
				for _, rel := range rels {
					add(v, strings.Trim(strings.ReplaceAll(rel, "\\", "/"), "/"), dest)
				}
			}
		}
	case len(includes) == 0:
		for i := range vols {
			add(&vols[i], "", viaRewriter(&vols[i]))
		}
	default:
		for i := range vols {
			v := &vols[i]
			for _, inc := range includes {
				inc = strings.ReplaceAll(inc, "\\", "/")
				if inc == v.Display {
					add(v, "", viaRewriter(v))
				} else if strings.HasPrefix(inc, v.Display+"/") {
					add(v, strings.TrimPrefix(inc, v.Display+"/"), viaRewriter(v))
				}
			}
		}
	}
	if len(picks) == 0 {
		if len(unsafe) > 0 {
			return fmt.Errorf("nothing restored: %d entries have names that are not file names (%s: %s)", len(unsafe), unsafe[0].Path, unsafe[0].Ext.SkipReason)
		}
		return fmt.Errorf("restore matched no files for the requested path(s): %s", strings.Join(opts.IncludePaths, ", "))
	}

	// Open the files in MFT order (their records are read in sequence),
	// then let read-ahead run over exactly the clusters they occupy.
	type job struct {
		pick
		dest string
		f    imagefs.FileReader
		at   int64 // first byte on the disk, for reading in disk order
		keep bool  // left as it was: its permissions are not touched either
	}
	var jobs []job
	var dirs []job
	var total int64
	sort.SliceStable(picks, func(i, j int) bool {
		if picks[i].vol != picks[j].vol {
			return picks[i].vol.Display < picks[j].vol.Display
		}
		return picks[i].entry.Record < picks[j].entry.Record
	})
	ranges := map[string][][2]int64{}
	extracted := unsafe
	// What of an NTFS file's details is put back: each choice on its own, as a
	// folder restore has them (permissions, owners, streams and extended
	// attributes, attributes, times).
	meta := opts.imageMetaChoices()
	rs := imagefs.NewRestorer(meta, writeBackupLog)
	names := imagefs.NewNames()
	if g, ok := names.(interface{ SetLinkGuard(func(string) string) }); ok && opts.LinkGuard != nil {
		g.SetLinkGuard(opts.LinkGuard)
	}
	if g, ok := names.(interface{ SetPlaceGuard(func(string) string) }); ok && opts.PlaceGuard != nil {
		g.SetPlaceGuard(opts.PlaceGuard)
	}
	var links, linkPicks []job // links made, and links to make
	for n, p := range picks {
		if cancelled() {
			return fmt.Errorf("restore cancelled")
		}
		dest := p.dest
		if p.entry.Symlink {
			// Made after the folders (making one makes the folder it is in).
			linkPicks = append(linkPicks, job{pick: p, dest: dest})
			continue
		}
		if p.entry.IsDir {
			dirs = append(dirs, job{pick: p, dest: dest})
			continue
		}
		if p.vol.FS == "NTFS" {
			if why := imagefs.NTFSSkipReason(p.entry); why != "" {
				extracted = append(extracted, pbscommon.PXARExtractedFile{Path: dest, ArchivePath: p.vol.Display + "/" + p.entry.Path,
					Size: p.entry.Size, Skipped: true, Ext: &pbscommon.PXARFileExtras{SkipReason: why}})
				continue
			}
		}
		f, err := opened[p.vol.Display].Open(p.entry)
		if err != nil {
			extracted = append(extracted, pbscommon.PXARExtractedFile{Path: dest, ArchivePath: p.vol.Display + "/" + p.entry.Path,
				Size: p.entry.Size, Skipped: true, Ext: &pbscommon.PXARFileExtras{SkipReason: err.Error()}})
			continue
		}
		j := job{pick: p, dest: dest, f: f, at: -1}
		for _, x := range f.Extents() {
			abs := [2]int64{p.vol.Start + x[0], p.vol.Start + x[1]}
			ranges[p.vol.Archive] = append(ranges[p.vol.Archive], abs)
			if j.at < 0 {
				j.at = abs[0]
			}
		}
		total += int64(p.entry.Size)
		jobs = append(jobs, j)
		if n%2000 == 0 {
			progress(0.05, fmt.Sprintf("Locating files in the disk image: %d of %d", n, len(picks)))
		}
	}
	for a, rs := range ranges {
		n := s.readers[a].LimitPrefetchToRanges(rs)
		writeBackupLog(fmt.Sprintf("Image restore: %d files, %s, in %d chunks of %s", len(jobs), formatByteSize(uint64(total)), n, a))
	}
	sort.SliceStable(jobs, func(i, k int) bool { return jobs[i].at < jobs[k].at })

	extractEnd := 0.95
	if opts.VerifyAfterRestore {
		extractEnd = 0.80
	}
	stage("transferring", "")

	buf := make([]byte, 1<<20)

	// A folder that is already there keeps its permissions unless the restore
	// may overwrite. Looked at before any is created: creating one creates
	// the missing folders above it.
	for i := range dirs {
		// With a link guard the folder's place is asked about first: Lstat
		// goes through the folders above it.
		if opts.LinkGuard != nil && names.Folder(dirs[i].entry.Path, dirs[i].dest) != "" {
			continue
		}
		if _, err := os.Lstat(pbscommon.OSPath(dirs[i].dest)); err == nil && !opts.Overwrite {
			dirs[i].keep = true
		}
	}
	// inPlace says why nothing is put in or on the folder or file p the
	// restore makes (NoLinksInPlace): a link is in its place, which would be
	// followed. "" without NoLinksInPlace.
	inPlace := func(p string) string {
		if !opts.NoLinksInPlace {
			return ""
		}
		return linkInPlaceOf(p)
	}
	made := dirs[:0]
	for _, d := range dirs {
		why := names.Folder(d.entry.Path, d.dest)
		if why == "" {
			why = inPlace(d.dest)
		}
		if why == "" {
			if err := os.MkdirAll(pbscommon.OSPath(d.dest), 0o755); err != nil {
				why = err.Error()
			}
		}
		if why == "" && opts.NoLinksInPlace {
			// Asked again once it is there, before its owner, mode and
			// streams are put on it.
			if why = inPlace(d.dest); why == "" && opts.PlaceGuard != nil {
				why = opts.PlaceGuard(d.dest)
			}
		}
		if why != "" {
			extracted = append(extracted, pbscommon.PXARExtractedFile{Path: d.dest, IsDir: true, Skipped: true, Ext: &pbscommon.PXARFileExtras{SkipReason: why}})
			continue
		}
		made = append(made, d)
		applyImageOwnerMode(d.dest, d.entry)
		rs.Data(opened[d.vol.Display], d.dest, d.entry)
		extracted = append(extracted, pbscommon.PXARExtractedFile{Path: d.dest, ArchivePath: d.vol.Display + "/" + d.entry.Path,
			IsDir: true, ModTime: imagefs.UnixSeconds(d.entry.MTime), ModNanos: filetimeNanos(d.entry.MTime), ModTimeSet: d.entry.MTime != 0})
	}

	dirs = made

	var written int64
	lastEmit := time.Time{}
	for i, j := range jobs {
		if cancelled() {
			return fmt.Errorf("restore cancelled")
		}
		if opts.OnFile != nil {
			opts.OnFile(j.vol.Display + "/" + j.entry.Path)
		}
		ef := writeImageFile(opts, rs, names, opened[j.vol.Display], j.dest, j.f, j.entry, buf, func(n int64) {
			written += n
			if time.Since(lastEmit) >= 250*time.Millisecond {
				lastEmit = time.Now()
				frac := 1.0
				if total > 0 {
					frac = float64(written) / float64(total)
				}
				progress(0.05+(extractEnd-0.05)*frac, fmt.Sprintf("Restoring from the disk image: %s of %s written", formatByteSize(uint64(written)), formatByteSize(uint64(total))))
				if opts.OnStats != nil {
					opts.OnStats(&RestoreProgressStats{BytesDone: uint64(written), BytesTotal: uint64(total), CurrentArchive: j.vol.Display})
				}
			}
		})
		ef.ArchivePath = j.vol.Display + "/" + j.entry.Path
		jobs[i].keep = ef.Skipped
		extracted = append(extracted, ef)
	}
	// Symbolic links and junctions, now that the folders and files are
	// made: no file is written through one. The deepest first: in a damaged or
	// crafted image one may be below another, and would be made where that leads.
	sort.SliceStable(linkPicks, func(i, k int) bool { return len(linkPicks[i].dest) > len(linkPicks[k].dest) })
	for _, l := range linkPicks {
		if cancelled() {
			return fmt.Errorf("restore cancelled")
		}
		if l.entry.ReparseTag != 0 {
			// Of an NTFS volume, made again as a folder restore makes them.
			ef := restoreImageNTFSLink(opts, rs, names, l.dest, l.entry, l.vol.Display)
			extracted = append(extracted, ef)
			if !ef.Skipped {
				links = append(links, l)
			}
			continue
		}
		extracted = append(extracted, restoreImageSymlink(opts, names, l.dest, l.entry, l.vol.Display))
	}

	if opts.OnStats != nil {
		opts.OnStats(&RestoreProgressStats{BytesDone: uint64(written), BytesTotal: uint64(total)})
	}

	// The passes below change files and folders by path: each is asked about
	// right before (RestoreOptions.PlaceGuard), as one may have been swapped
	// for a link since it was made.
	guarded := func(what, p string) bool {
		if opts.PlaceGuard == nil {
			return true
		}
		if why := opts.PlaceGuard(p); why != "" {
			writeBackupLog(fmt.Sprintf("%s not put back on %s: %s", what, p, why))
			return false
		}
		return true
	}
	// A folder or file the restore made (never a link of the backup): with
	// NoLinksInPlace, also not when a link is in its place now.
	guardedMade := func(what, p string) bool {
		if !guarded(what, p) {
			return false
		}
		if why := inPlace(p); why != "" {
			writeBackupLog(fmt.Sprintf("%s not put back on %s: %s", what, p, why))
			return false
		}
		return true
	}

	// Creation times of the folders, now that their contents are written;
	// their modification times are set by finishExtraction, deepest first,
	// after everything.
	for _, d := range dirs {
		if guardedMade("Creation time", d.dest) {
			rs.Created(d.dest, d.entry)
		}
	}

	if rs.Streams > 0 || rs.StreamErrs > 0 {
		writeBackupLog(fmt.Sprintf("Alternate data streams: %d restored on %d files and folders, %d could not be written", rs.Streams, rs.StreamFiles, rs.StreamErrs))
	}
	if rs.EAFiles > 0 || rs.EAErrs > 0 {
		writeBackupLog(fmt.Sprintf("Extended attributes: restored on %d files and folders, %d could not be written", rs.EAFiles, rs.EAErrs))
	}
	errorSkipCount, verifyFailures, err := finishExtraction(opts, pbscommon.FileSlice(extracted), extractEnd, progress, stage)
	if err != nil {
		return err
	}
	// Permissions last, as a folder restore does: a restrictive DACL must not
	// stop the verify or the folder times.
	if meta.ACLs || meta.Owners {
		stage("acls", "")
		apply := func(j job) {
			if j.keep || cancelled() {
				return
			}
			ask := guardedMade
			if j.entry.Symlink {
				ask = guarded // a link of the backup, made as one
			}
			if !ask("Permissions", j.dest) {
				return
			}
			_, _, _ = rs.Permissions(opened[j.vol.Display], j.dest, j.entry)
		}
		for _, some := range permissionOrder(func(j job) string { return j.dest }, dirs, jobs, links) {
			for _, j := range some {
				apply(j)
			}
		}
		if rs.ACLApplied > 0 || rs.ACLFailed > 0 {
			writeBackupLog(fmt.Sprintf("NTFS permissions from the disk image: applied %d (owner kept as the restoring account on %d), failed %d", rs.ACLApplied, rs.ACLOwnerKept, rs.ACLFailed))
		}
	}
	// The attributes last of all: changing a file's permissions sets its
	// archive attribute again, and a folder marked compressed would compress
	// what is made in it afterwards. A folder that was already there keeps
	// its attributes.
	if meta.Attrs {
		for _, j := range jobs {
			if !j.keep && guardedMade("Attributes", j.dest) {
				rs.Attributes(j.dest, j.entry)
			}
		}
		for _, j := range links {
			if guarded("Attributes", j.dest) {
				rs.Attributes(j.dest, j.entry)
			}
		}
		for _, d := range dirs {
			if !d.keep && guardedMade("Attributes", d.dest) {
				rs.Attributes(d.dest, d.entry)
			}
		}
		if rs.AttrErrs > 0 {
			writeBackupLog(fmt.Sprintf("Attributes from the disk image: %d could not be put back", rs.AttrErrs))
		}
	}
	progress(1.0, "Restore completed")
	if errorSkipCount > 0 {
		return fmt.Errorf("restore completed with %d failed files (see logs)", errorSkipCount)
	}
	if len(verifyFailures) > 0 {
		return fmt.Errorf("restore finished but %d restored file(s) failed verification against the snapshot (see logs)", len(verifyFailures))
	}
	return nil
}

// writeImageFile writes one file from the image to dest through a .part
// file, then calls afterData (when set, for its streams and extended
// attributes), then sets its times (and attributes with RestoreACLs): last,
// because writing a stream changes the modification time. A file that
// exists is left alone unless Overwrite. Errors are reported in the result
// (Skipped), as the pxar extractor does, so one bad file does not stop the rest.
func writeImageFile(opts RestoreOptions, rs *imagefs.Restorer, names imagefs.Names, vol imagefs.Volume, dest string, f imagefs.FileReader, e imagefs.Entry, buf []byte, onWrite func(int64)) pbscommon.PXARExtractedFile {
	res := pbscommon.PXARExtractedFile{Path: dest, Size: e.Size, ModTime: imagefs.UnixSeconds(e.MTime), ModNanos: filetimeNanos(e.MTime)}
	skip := func(expected bool, why string) pbscommon.PXARExtractedFile {
		res.Skipped, res.Expected, res.Extras().SkipReason = true, expected, why
		return res
	}
	osd := pbscommon.OSPath(dest) // the \\?\ form for a name ending in a dot or space
	if why, expected := names.Claim(e.Path, dest, opts.imageOverwrite(false)); why != "" {
		return skip(expected, why)
	}
	fail := func(err error) pbscommon.PXARExtractedFile {
		names.Drop(dest)
		return skip(false, err.Error())
	}
	tmp, err := os.CreateTemp(filepath.Dir(osd), pbscommon.PartTempPattern(filepath.Base(dest)))
	if err != nil {
		return fail(err)
	}
	var h hash.Hash
	// An NTFS file's compression and sparseness are put back on the new file
	// before its content is written (the attributes choice).
	w, finish := rs.OpenOutput(tmp, e)
	if opts.VerifyAfterRestore {
		h = sha256.New()
		w = io.MultiWriter(w, h)
	}
	_, cerr := io.CopyBuffer(w, &progressReader{r: io.NewSectionReader(f, 0, f.Size()), onRead: onWrite}, buf)
	if err := finish(); cerr == nil {
		cerr = err
	}
	if err := tmp.Close(); cerr == nil {
		cerr = err
	}
	if cerr != nil {
		_ = os.Remove(tmp.Name()) // the copy error is the one to report
		return fail(cerr)
	}
	if err := names.Place(tmp.Name(), dest); err != nil {
		_ = os.Remove(tmp.Name())
		return fail(err)
	}
	if opts.NoLinksInPlace {
		// Swapped for a link since it was put there: nothing is put on
		// where that leads.
		if why := linkInPlaceOf(dest); why != "" {
			return skip(false, why)
		}
	}
	applyImageOwnerMode(osd, e)
	// Streams and extended attributes first (writing a stream changes the
	// modification time), then the times, then the attributes (a read-only
	// file takes no more writes).
	rs.Data(vol, dest, e)
	if !opts.KeepNewTimes {
		mt := time.Unix(res.ModTime, int64(res.ModNanos))
		if err := os.Chtimes(osd, mt, mt); err != nil {
			writeBackupLog(fmt.Sprintf("Time not set on %s: %v", dest, err))
		}
	}
	rs.Created(dest, e)
	// The attributes come last of all (see the end of restoreImageSnapshot).
	if h != nil {
		res.Extras().SHA256 = h.Sum(nil)
	}
	return res
}

// restoreImageSymlink recreates a symbolic link from a Linux volume. Where
// links cannot be made (Windows without the privilege, or a target the
// reader does not give), it is listed as skipped with the reason.
func restoreImageSymlink(opts RestoreOptions, names imagefs.Names, dest string, e imagefs.Entry, vol string) pbscommon.PXARExtractedFile {
	res := pbscommon.PXARExtractedFile{Path: dest, ArchivePath: vol + "/" + e.Path, Mode: os.ModeSymlink | 0o777,
		ModTime: imagefs.UnixSeconds(e.MTime), ModNanos: filetimeNanos(e.MTime), ModTimeSet: e.MTime != 0}
	if e.LinkTarget == "" {
		res.Skipped, res.Extras().SkipReason = true, "symbolic link whose target this file system reader does not give"
		return res
	}
	if why := imageLinkRefused(opts, dest, e.LinkTarget); why != "" {
		res.Skipped, res.Extras().SkipReason = true, why
		return res
	}
	if why := pbscommon.LinkTargetRefused(opts.linkTargetGuard(), dest, e.LinkTarget); why != "" {
		res.Skipped, res.Extras().SkipReason = true, why
		return res
	}
	if why, expected := names.Claim(e.Path, dest, opts.imageOverwrite(true)); why != "" {
		res.Skipped, res.Expected, res.Extras().SkipReason = true, expected, why
		return res
	}
	if err := imagefs.MakeLink(dest, func() error { return os.Symlink(e.LinkTarget, pbscommon.OSPath(dest)) }); err != nil {
		names.Drop(dest)
		res.Skipped, res.Extras().SkipReason = true, "symbolic link to "+e.LinkTarget+" not created: "+err.Error()
		return res
	}
	return res
}

// imageLinkRefused says why a restore with a link guard (the web page's) does
// not make the symbolic link dest of a Linux volume, pointing to target, on
// Windows: os.Symlink looks at the target to choose a file or folder link,
// which for a target on another computer would reach that computer. "" when
// it may be made (always elsewhere).
func imageLinkRefused(opts RestoreOptions, dest, target string) string {
	if opts.LinkGuard == nil {
		return ""
	}
	t := filepath.FromSlash(target)
	resolved := t
	if filepath.VolumeName(t) == "" && !strings.HasPrefix(t, string(filepath.Separator)) {
		resolved = filepath.Join(filepath.Dir(dest), t)
	}
	if pbscommon.LinkTargetRemote(t) || filepath.VolumeName(resolved) != "" && opts.LinkGuard(resolved) != "" {
		return "symbolic link to " + target + " not made from the web page: its target may be on another computer"
	}
	return ""
}

// restoreImageNTFSLink recreates a symbolic link or junction of an NTFS
// volume as a folder restore does (imagefs.Restorer.Link). Where links cannot
// be made (no privilege, a Windows link restored on another system) it is
// listed as skipped with the reason.
func restoreImageNTFSLink(opts RestoreOptions, rs *imagefs.Restorer, names imagefs.Names, dest string, e imagefs.Entry, vol string) pbscommon.PXARExtractedFile {
	res := pbscommon.PXARExtractedFile{Path: dest, ArchivePath: vol + "/" + e.Path, Mode: os.ModeSymlink | 0o777,
		ModTime: imagefs.UnixSeconds(e.MTime), ModNanos: filetimeNanos(e.MTime), Ext: &pbscommon.PXARFileExtras{LinkTarget: e.LinkTarget}}
	reason, expected := pbscommon.LinkTargetRefused(opts.linkTargetGuard(), dest, e.LinkTarget), false
	if reason == "" {
		reason, expected = names.Claim(e.Path, dest, opts.imageOverwrite(true))
	}
	if reason == "" {
		if reason, expected = rs.Link(dest, e, opts.imageOverwrite(true)); reason != "" {
			names.Drop(dest)
		}
	}
	if reason != "" {
		res.Skipped, res.Expected, res.Extras().SkipReason = true, expected, reason
	}
	return res
}

// linkTargetGuard is the guard asked about where a restored link leads:
// LinkTargetGuard, or PlaceGuard without one.
func (o RestoreOptions) linkTargetGuard() func(string) string {
	if o.LinkTargetGuard != nil {
		return o.LinkTargetGuard
	}
	return o.PlaceGuard
}

// imageOverwrite says whether a file, or a link, of the image may replace what
// is there (the choice of kinds, as a folder restore has it).
func (o RestoreOptions) imageOverwrite(link bool) bool {
	if !o.Overwrite || o.Choices == nil {
		return o.Overwrite
	}
	if link {
		return o.Choices.Overwrite.AllowLinks()
	}
	return o.Choices.Overwrite.AllowFiles()
}

// imageMetaChoices is which details of an NTFS file the restore puts back,
// each of the folder restore's choices on its own: permissions (ACLs),
// owners, alternate data streams and extended attributes, attributes
// (including compression and sparseness) and creation times.
func (o RestoreOptions) imageMetaChoices() imagefs.MetaChoices {
	m := o.fileMetaApplyOptions(true)
	owners := m.ACLs // without the choices the owner goes with the permissions
	if o.Choices != nil {
		owners = !o.Choices.IgnoreOwnership
	}
	return imagefs.MetaChoices{
		ACLs:    m.ACLs,
		Owners:  owners,
		Streams: m.Streams,
		EAs:     m.Streams, // streams and extended attributes are one choice
		Attrs:   m.Attrs,
		Times:   !m.KeepNewTimes,
	}
}

// filetimeNanos is the sub-second part of a FILETIME, in nanoseconds.
func filetimeNanos(ft int64) uint32 {
	if ft <= 0 {
		return 0
	}
	return uint32((ft % 10000000) * 100)
}

type progressReader struct {
	r      io.Reader
	onRead func(int64)
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 && p.onRead != nil {
		p.onRead(int64(n))
	}
	return n, err
}

// exactCasePath returns sub as the volume spells it (NTFS and FAT names are
// case-insensitive; a folder typed in a set may differ in case), or sub
// unchanged when the volume has no such folder.
func exactCasePath(entries []imagefs.Entry, sub string) string {
	if sub == "" {
		return ""
	}
	want := strings.ToLower(sub)
	for _, e := range entries {
		if e.IsDir && len(e.Path) == len(sub) && strings.ToLower(e.Path) == want {
			return e.Path
		}
	}
	return sub
}

// permissionOrder is the order in which the folders, files and links of a disk
// image get their permissions. A folder before what is in it: setting it passes
// its entries on to all that does not refuse them, and a file with an old style
// list, set already, would gain them.
func permissionOrder[J any](dest func(J) string, dirs, files, links []J) [][]J {
	sort.SliceStable(dirs, func(i, k int) bool { return len(dest(dirs[i])) < len(dest(dirs[k])) })
	return [][]J{dirs, files, links}
}
