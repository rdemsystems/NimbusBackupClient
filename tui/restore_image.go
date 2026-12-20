package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/salvanza/salvanza_client/gui/imagefs"
	"pbscommon"
)

// Files from a disk image (a machine backup): the partition table and the file
// systems inside the image are read straight from the backup, chunk by chunk,
// by the same code as the desktop app's Restore page (gui/imagefs). The file
// tree shows one folder for each volume, "Partition 3 - Windows (NTFS, 127.3
// GB)", and what is ticked is written into a folder, never over a disk.

const imageSuffix = ".img.fidx"

func init() {
	imagefs.OSPath = pbscommon.OSPath
	imagefs.APIPath = pbscommon.APIPath
	imagefs.NewNames = func() imagefs.Names { return new(pbscommon.RestoreNames) }
	imagefs.ReplaceWith = pbscommon.ReplaceWith
}

// isImage says whether the snapshot is a machine backup: disk images and no
// folder archive.
func (s SnapshotInfo) isImage() bool { return len(s.Images) > 0 && len(s.Archives) == 0 }

// imageSession is an open connection to a disk image snapshot.
type imageSession struct {
	c     *pbscommon.PBSClient
	disks []imagefs.Disk
}

func (s *imageSession) close() { s.c.Close() }

// openImageSession connects to the snapshot and opens each of its disk
// images. An encrypted snapshot needs the server's key (and its passphrase,
// when the key has one that is not remembered): the same errors as the file
// list, ErrNoKey and ErrNeedPassphrase.
func openImageSession(a Access, s SnapshotInfo, passphrase string) (*imageSession, error) {
	c, err := a.clientFor(s, passphrase)
	if err != nil {
		return nil, err
	}
	c.Connect(true, s.Type)
	if err := pbscommon.CheckSnapshotKey(c); err != nil {
		c.Close()
		return nil, err
	}
	sess := &imageSession{c: c}
	for _, name := range s.Images {
		ra, size, err := c.NewFIDXReaderAt(name, 32, nil)
		if err != nil {
			c.Close()
			return nil, fmt.Errorf("opening the disk image %s: %w", name, err)
		}
		ra.SetBlobCacheBytes(pbscommon.ImageBrowseCacheBytes())
		sess.disks = append(sess.disks, imagefs.Disk{Name: name, R: ra, Size: size, SetPrefetch: ra.SetPrefetchEnabled})
	}
	return sess, nil
}

// The file lists of the last disk image snapshot listed, so a restore right
// after browsing does not read the file tables again.
var imageListing struct {
	sync.Mutex
	key     string
	entries map[string][]imagefs.Entry // by volume folder name
}

func imageKey(a Access, s SnapshotInfo) string {
	return fmt.Sprintf("%s|%s|%s|%s/%s|%d", a.BaseURL, a.Datastore, a.Namespace, s.Type, s.BackupID, s.Time.Unix())
}

func rememberImageListing(key string, vols []imagefs.ImageVolume) {
	m := map[string][]imagefs.Entry{}
	for _, v := range vols {
		m[v.Display] = v.Entries
	}
	imageListing.Lock()
	imageListing.key, imageListing.entries = key, m
	imageListing.Unlock()
}

// readImageCatalog lists the volumes of a disk image snapshot and the files in
// them, as the same items a folder backup's catalog gives: a volume's folder
// name first in every path.
func readImageCatalog(a Access, s SnapshotInfo, passphrase string) ([]CatalogItem, error) {
	sess, err := openImageSession(a, s, passphrase)
	if err != nil {
		return nil, err
	}
	defer sess.close()
	vols, _, err := imagefs.OpenVolumes(sess.disks, true, nil, nil)
	if err != nil {
		return nil, err
	}
	rememberImageListing(imageKey(a, s), vols)
	return imageItems(vols), nil
}

// imageItems turns listed volumes into catalog items, volume by volume.
func imageItems(vols []imagefs.ImageVolume) []CatalogItem {
	var out []CatalogItem
	for _, v := range vols {
		out = append(out, CatalogItem{Path: v.Display, Dir: true})
		for _, e := range v.Entries {
			it := CatalogItem{Path: v.Display + "/" + e.Path, Dir: e.IsDir, Size: e.Size}
			if sec := imagefs.UnixSeconds(e.MTime); sec > 0 {
				it.Mod = time.Unix(sec, 0)
			}
			out = append(out, it)
		}
	}
	return out
}

// restoreImage writes the ticked files of a disk image snapshot into the
// job's folder. Nothing ticked is every volume. A disk image is never put
// back in place.
func restoreImage(a Access, s SnapshotInfo, job RestoreJob, progress func(file string)) (RestoreResult, error) {
	var res RestoreResult
	if job.InPlace {
		return res, errImageInPlace
	}
	if job.Dest == "" {
		return res, fmt.Errorf("choose a folder to restore into")
	}
	if err := os.MkdirAll(job.Dest, 0o755); err != nil {
		return res, fmt.Errorf("the destination folder: %w", err)
	}
	sess, err := openImageSession(a, s, job.Passphrase)
	if err != nil {
		return res, err
	}
	defer sess.close()

	key := imageKey(a, s)
	vols, _, err := imagefs.OpenVolumes(sess.disks, false, nil, nil)
	if err != nil {
		return res, err
	}
	imageListing.Lock()
	cached := imageListing.key == key
	for i := range vols {
		if cached {
			vols[i].Entries = imageListing.entries[vols[i].Display]
		}
	}
	imageListing.Unlock()
	if !cached {
		if vols, _, err = imagefs.OpenVolumes(sess.disks, true, nil, nil); err != nil {
			return res, err
		}
		rememberImageListing(key, vols)
	}
	return extractImage(vols, job, progress)
}

// errImageInPlace is asked for by a restore that says "back where it came
// from" on a disk image.
var errImageInPlace = fmt.Errorf("files from a disk image go into a folder, never back over the disk: choose a folder")

// imagePicks is what a job covers in the listed volumes and where each item
// goes: below the folder with the folders above it, or (flat) with the ticked
// items straight in it.
// An entry whose name could lead out of the folder (imagefs.UnsafeEntryPath)
// is never picked: it is in refused, with the reason.
func imagePicks(vols []imagefs.ImageVolume, job RestoreJob) (picks []imagefs.Pick, refused []string) {
	includes := pbscommon.NormalizeIncludes(job.Includes)
	rewrite := func(p string) string { return filepath.Join(job.Dest, filepath.FromSlash(p)) }
	if job.Flat && len(includes) > 0 {
		rewrite = flatRewriter(job.Dest, job.Includes)
	}
	seen := map[string]bool{}
	add := func(v *imagefs.ImageVolume, rel string) {
		for _, e := range imagefs.PickEntries(v.Entries, rel) {
			k := v.Display + "/" + e.Path
			if seen[k] {
				continue
			}
			seen[k] = true
			if why := imagefs.UnsafeEntryPath(e.Path); why != "" {
				refused = append(refused, v.Display+": "+why)
				continue
			}
			if d := rewrite(k); d != "" {
				picks = append(picks, imagefs.Pick{Vol: v, Entry: e, Dest: d})
			}
		}
	}
	for i := range vols {
		v := &vols[i]
		if len(includes) == 0 {
			add(v, "")
			continue
		}
		for _, inc := range includes {
			inc = strings.ReplaceAll(inc, "\\", "/")
			if inc == v.Display {
				add(v, "")
			} else if strings.HasPrefix(inc, v.Display+"/") {
				add(v, strings.TrimPrefix(inc, v.Display+"/"))
			}
		}
	}
	return picks, refused
}

// extractImage writes a job's picks from listed volumes.
func extractImage(vols []imagefs.ImageVolume, job RestoreJob, progress func(file string)) (RestoreResult, error) {
	var res RestoreResult
	picks, refused := imagePicks(vols, job)
	if len(picks) == 0 {
		if len(refused) > 0 {
			return res, fmt.Errorf("nothing restored: %d entries have names that are not file names (%s)", len(refused), refused[0])
		}
		return res, fmt.Errorf("nothing in the disk image matches what was ticked")
	}
	ch := job.Choices
	// The same choices as a folder restore (pbscommon.RestoreChoices), each on
	// its own: permissions, extended attributes and streams, attributes,
	// times, owners.
	m := ch.MetaApply()
	out, err := imagefs.Extract(picks, imagefs.ExtractOptions{
		Overwrite: ch.Overwrite.Any(), KeepFiles: !ch.Overwrite.AllowFiles(), KeepLinks: !ch.Overwrite.AllowLinks(), Times: !ch.NoTimes, Perms: !ch.IgnorePermissions, Owners: !ch.IgnoreOwnership, Verify: job.Verify,
		Meta: imagefs.MetaChoices{ACLs: m.ACLs, Owners: !ch.IgnoreOwnership, Streams: m.Streams, EAs: m.Xattrs, Attrs: m.Attrs, Times: !ch.NoTimes},
	}, nil, progress, nil)
	res.Files, res.Folders, res.Kept, res.Verified = out.Files, out.Folders, out.Kept, out.Verified
	res.Targets = []string{job.Dest}
	var notes []string
	if n := len(out.Skipped); n > 0 {
		notes = append(notes, fmt.Sprintf("%d links not made (for example %s)", n, out.Skipped[0]))
	}
	notes = append(notes, out.Notes...)
	res.Note = strings.Join(notes, "; ")
	if err != nil {
		return res, err
	}
	failed := append(refused, out.Failed...)
	if n := len(failed); n > 0 {
		return res, fmt.Errorf("%d files restored, %d could not be, for example %s", res.Files, n, failed[0])
	}
	return res, nil
}
