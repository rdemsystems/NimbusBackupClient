package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/salvanza/salvanza_client/gui/api"
	"pbscommon"
)

// The restore side of the window works on the shared archive reader
// (pbscommon), the same one the desktop app's Restore page is built on: a
// snapshot's catalog gives the file tree quickly, and the data archive is read
// lazily, chunk by chunk, only for what is ticked.

const (
	classicSuffix = ".pxar.didx"
	splitMeta     = ".mpxar.didx"
	splitPayload  = ".ppxar.didx"
	catalogName   = "catalog.pcat1.didx"
)

// Access is what one PBS operation needs: the service hands it out
// (POST /pbs/access) so the window never holds a stored login.
type Access struct {
	BaseURL, Fingerprint, Datastore, Namespace string
	AuthID, Secret                             string
	Ticket, CSRF                               string
	// The encryption key of the server, when the service handed it over: the
	// key file's contents and the passphrase it remembers (may be empty).
	KeyData       []byte
	KeyPassphrase string
}

func accessFrom(a *api.PBSAccess) Access {
	return Access{
		BaseURL: a.BaseURL, Fingerprint: a.CertFingerprint, Datastore: a.Datastore, Namespace: a.Namespace,
		AuthID: a.AuthID, Secret: a.Secret, Ticket: a.Ticket, CSRF: a.CSRFToken,
		KeyData: a.KeyFileData, KeyPassphrase: a.KeyPassphrase,
	}
}

// ErrNeedPassphrase is returned for an encrypted snapshot whose key is
// protected by a passphrase that is not known yet: ask for it and try again.
var ErrNeedPassphrase = errors.New("this snapshot is encrypted with a key that needs its passphrase")

// ErrNoKey is returned for an encrypted snapshot when the server has no key.
var ErrNoKey = errors.New("this snapshot is encrypted, but no encryption key is set up for this server: add its key file in the desktop app (Preferences, Servers)")

// crypt unwraps the server's key for an encrypted snapshot. passphrase
// overrides the remembered one; it is only needed for a protected key.
func (a Access) crypt(passphrase string) (*pbscommon.CryptConfig, error) {
	if len(a.KeyData) == 0 {
		return nil, ErrNoKey
	}
	cfg := &pbscommon.KeyConfig{}
	if err := json.Unmarshal(a.KeyData, cfg); err != nil || cfg.Data == "" {
		return nil, fmt.Errorf("the server's key file cannot be read")
	}
	if passphrase == "" {
		passphrase = a.KeyPassphrase
	}
	if cfg.KDF != nil && passphrase == "" {
		return nil, ErrNeedPassphrase
	}
	crypt, err := cfg.CryptConfig([]byte(passphrase))
	if err != nil {
		if cfg.KDF != nil {
			return nil, fmt.Errorf("the key could not be unlocked: is the passphrase correct? (%w)", err)
		}
		return nil, err
	}
	return crypt, nil
}

// Group is a backup group on the server (a machine or Backup Set's backups).
type Group struct {
	Type, ID string
	Count    int
	Latest   time.Time
}

// SnapshotInfo is one backup of a group.
type SnapshotInfo struct {
	Type, BackupID string
	Time           time.Time
	Archives       []string // the data archives: "docs.pxar.didx" or the metadata half "docs.mpxar.didx"
	Images         []string // the disk images of a machine backup: "drive-scsi0.img.fidx"
	Size           int64
	Encrypted      bool
	HasCatalog     bool
}

// CatalogItem is a file or folder of a snapshot, its path starting with the archive's name.
type CatalogItem struct {
	Path string
	Dir  bool
	Size uint64
	Mod  time.Time
}

func (a Access) client(backupType, backupID string, t time.Time) *pbscommon.PBSClient {
	return &pbscommon.PBSClient{
		BaseURL: a.BaseURL, CertFingerPrint: a.Fingerprint, AuthID: a.AuthID, Secret: a.Secret,
		Ticket: a.Ticket, CSRFToken: a.CSRF, Datastore: a.Datastore, Namespace: a.Namespace,
		Insecure: a.Fingerprint != "", CompressionLevel: pbscommon.CompressionFastest,
		Manifest: pbscommon.BackupManifest{BackupID: backupID, BackupType: backupType, BackupTime: t.Unix()},
	}
}

// clientFor is client with the snapshot's key set when it is encrypted.
func (a Access) clientFor(s SnapshotInfo, passphrase string) (*pbscommon.PBSClient, error) {
	c := a.client(s.Type, s.BackupID, s.Time)
	if s.Encrypted {
		crypt, err := a.crypt(passphrase)
		if err != nil {
			return nil, err
		}
		c.Crypt = crypt
	}
	return c, nil
}

func isDataArchive(n string) bool {
	return strings.HasSuffix(n, classicSuffix) || strings.HasSuffix(n, splitMeta)
}

func archiveBase(n string) string {
	if strings.HasSuffix(n, splitMeta) {
		return strings.TrimSuffix(n, splitMeta)
	}
	return strings.TrimSuffix(n, classicSuffix)
}

func manifestToInfo(m pbscommon.BackupManifest) SnapshotInfo {
	s := SnapshotInfo{Type: m.BackupType, BackupID: m.BackupID, Time: time.Unix(m.BackupTime, 0)}
	for _, f := range m.Files {
		if isDataArchive(f.Filename) {
			s.Archives = append(s.Archives, f.Filename)
		}
		if strings.HasSuffix(f.Filename, imageSuffix) {
			s.Images = append(s.Images, f.Filename)
		}
		if f.Filename == catalogName {
			s.HasCatalog = true
		}
		if f.CryptMode == pbscommon.CryptModeEncrypt {
			s.Encrypted = true
		}
		s.Size += f.Size
	}
	sort.Strings(s.Archives)
	sort.Strings(s.Images)
	return s
}

// listGroups lists the backup groups of the datastore (and namespace).
func listGroups(a Access) ([]Group, error) {
	manifests, err := a.client("host", "", time.Now()).ListSnapshots()
	if err != nil {
		return nil, err
	}
	byKey := map[string]*Group{}
	for _, m := range manifests {
		k := m.BackupType + "/" + m.BackupID
		g := byKey[k]
		if g == nil {
			g = &Group{Type: m.BackupType, ID: m.BackupID}
			byKey[k] = g
		}
		g.Count++
		if t := time.Unix(m.BackupTime, 0); t.After(g.Latest) {
			g.Latest = t
		}
	}
	out := make([]Group, 0, len(byKey))
	for _, g := range byKey {
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Latest.After(out[j].Latest) })
	return out, nil
}

// listSnapshotsOf lists the snapshots of one group, newest first.
func listSnapshotsOf(a Access, backupType, backupID string) ([]SnapshotInfo, error) {
	manifests, err := a.client(backupType, backupID, time.Now()).ListGroupSnapshots(backupType, backupID)
	if err != nil {
		return nil, err
	}
	out := make([]SnapshotInfo, 0, len(manifests))
	for _, m := range manifests {
		out = append(out, manifestToInfo(m))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out, nil
}

// readCatalog lists the files of a snapshot from its catalog.
func readCatalog(a Access, s SnapshotInfo, passphrase string) ([]CatalogItem, error) {
	if s.isImage() {
		return readImageCatalog(a, s, passphrase) // restore_image.go
	}
	if !s.HasCatalog {
		return nil, fmt.Errorf("this snapshot has no catalog, so its files cannot be listed quickly")
	}
	c, err := a.clientFor(s, passphrase)
	if err != nil {
		return nil, err
	}
	c.Connect(true, s.Type)
	defer c.Close()
	ra, size, err := c.NewDIDXReaderAt(catalogName, 64, nil)
	if err != nil {
		return nil, fmt.Errorf("reading the catalog: %w", err)
	}
	buf := make([]byte, size)
	if _, err := ra.ReadAt(buf, 0); err != nil && err != io.EOF {
		return nil, fmt.Errorf("reading the catalog: %w", err)
	}
	entries, err := pbscommon.ParseCatalog(buf)
	if err != nil {
		return nil, err
	}
	out := make([]CatalogItem, 0, len(entries))
	for _, e := range entries {
		item := CatalogItem{Path: e.Path, Dir: e.IsDir, Size: e.Size}
		if e.ModTime > 0 {
			item.Mod = time.Unix(e.ModTime, 0)
		}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// restoreFiles extracts the ticked paths (catalog paths, archive name first;
// none means everything) below dest. Several archives each get a folder of
// their own below dest; one archive goes straight into it. It returns how many
// files were written; when some could not be, the error says how many and
// gives one of them with its reason.
func restoreFiles(a Access, s SnapshotInfo, includes []string, dest string, overwrite bool, passphrase string, progress func(file string)) (int, error) {
	job := RestoreJob{Includes: includes, Dest: dest, Passphrase: passphrase}
	if overwrite {
		job.Choices.Overwrite = pbscommon.OverwriteAll()
	}
	res, err := restoreFilesWith(a, s, job, progress)
	return res.Files, err
}

// RestoreJob is one restore of the Restore screen with its options: the same
// choices as salvanza-cli restore and the app (pbscommon.RestoreChoices), and
// where the files go as in the app.
type RestoreJob struct {
	Includes []string // catalog paths, archive name first; none: everything
	Dest     string   // the folder to restore into (not used in place)
	// InPlace restores to the folder each archive was backed up from (its
	// meta file says which), replacing what is there. A snapshot from
	// another computer is refused unless AllowCrossHost; one from another
	// system always.
	InPlace        bool
	AllowCrossHost bool
	// Flat puts the ticked items straight into Dest, without the folders
	// above them.
	Flat bool
	// Verify reads every restored file back and compares it with the backup.
	Verify     bool
	Choices    pbscommon.RestoreChoices
	Passphrase string
}

// RestoreResult is what a restore did.
type RestoreResult struct {
	Files, Folders, Kept int
	// Verified files matched the backup; VerifyFailed did not (path: why).
	Verified     int
	VerifyFailed []string
	// Targets are the folders written into (the original folders in place).
	Targets []string
	// Note says what details could not be put back, or "".
	Note string
}

// archiveIncludes is the part of the ticked paths in arch, archive-relative;
// nil with use true is the whole archive, use false nothing of it.
func archiveIncludes(arch string, includes []string) (mine []string, use bool) {
	if len(includes) == 0 {
		return nil, true
	}
	prefix := arch + "/"
	whole := false
	for _, p := range includes {
		p = strings.ReplaceAll(p, "\\", "/")
		switch {
		case p == arch:
			whole = true
		case strings.HasPrefix(p, prefix):
			mine = append(mine, strings.TrimPrefix(p, prefix))
		}
	}
	if whole {
		return nil, true
	}
	return mine, len(mine) > 0
}

// archiveTarget is the folder in dest that one archive's files go to, out of a
// snapshot of archives folders with something ticked in ticked of them. flat:
// ticked items without the folders above them, which need a folder of their own
// when others are ticked elsewhere: equal names would take each other's place.
func archiveTarget(dest, arch string, flat bool, archives, ticked int) string {
	if flat && ticked > 1 || !flat && archives > 1 {
		return filepath.Join(dest, archiveBase(arch))
	}
	return dest
}

// flatRewriter writes the ticked items (includes) straight into dest: the
// folders above their common parent are left out, as the app's restore
// without "keep the folder tree".
func flatRewriter(dest string, includes []string) pbscommon.PathRewriter {
	inc := pbscommon.NormalizeIncludes(includes)
	prefix := ""
	if len(inc) == 1 {
		prefix = parentOf(inc[0])
	} else if len(inc) > 1 {
		parts := strings.Split(inc[0], "/")
		for _, p := range inc[1:] {
			ps := strings.Split(p, "/")
			i := 0
			for i < len(parts) && i < len(ps) && parts[i] == ps[i] {
				i++
			}
			parts = parts[:i]
		}
		prefix = strings.Join(parts, "/")
	}
	return func(p string) string {
		if p == "" {
			return ""
		}
		if prefix == "" {
			return filepath.Join(dest, filepath.FromSlash(p))
		}
		rel := strings.TrimPrefix(p, prefix+"/")
		if p == prefix || rel == p {
			return "" // a folder above the ticked items
		}
		return filepath.Join(dest, filepath.FromSlash(rel))
	}
}

// sameHost compares host names without case and domain (WIN-A, win-a.local).
func sameHost(a, b string) bool {
	norm := func(s string) string {
		s = strings.ToLower(s)
		if i := strings.Index(s, "."); i >= 0 {
			s = s[:i]
		}
		return s
	}
	return norm(a) == norm(b)
}

// inPlaceRoot is the folder an archive goes back to in place, from its meta
// file, or why it cannot.
func inPlaceRoot(meta *pbscommon.BackupMeta, allowCrossHost bool) (string, error) {
	if meta == nil || meta.OriginalPath == "" {
		return "", fmt.Errorf("this backup does not record where its files came from, so it cannot go back in place: restore it into a folder")
	}
	if meta.OS != "" && meta.OS != runtime.GOOS {
		return "", fmt.Errorf("the backup was made on %s and this computer runs %s: restore it into a folder", meta.OS, runtime.GOOS)
	}
	if !allowCrossHost {
		host, _ := os.Hostname()
		if meta.Hostname != "" && !sameHost(meta.Hostname, host) {
			return "", fmt.Errorf("%w: the backup is from %s, this computer is %s", ErrOtherHost, meta.Hostname, host)
		}
	}
	return filepath.Clean(meta.OriginalPath), nil
}

// ErrOtherHost is an in-place restore of another computer's backup without
// AllowCrossHost.
var ErrOtherHost = errors.New("in-place restore of another computer's backup")

// readBackupMeta reads the meta file at the top of an archive, or nil.
func readBackupMeta(reader *pbscommon.PXARReader) *pbscommon.BackupMeta {
	raw, err := reader.ReadVirtualFile(pbscommon.BackupMetaFilename)
	if err != nil {
		return nil
	}
	var m pbscommon.BackupMeta
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return &m
}

// openArchiveReader opens a data archive of the connected snapshot for
// reading: a classic archive, or the metadata half of a split one with its
// payload half.
func openArchiveReader(c *pbscommon.PBSClient, arch string) (*pbscommon.PXARReader, error) {
	ra, size, err := c.NewDIDXReaderAt(arch, 64, nil)
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", arch, err)
	}
	if strings.HasSuffix(arch, splitMeta) {
		pra, psize, perr := c.NewDIDXReaderAt(strings.TrimSuffix(arch, splitMeta)+splitPayload, 64, nil)
		if perr != nil {
			return nil, fmt.Errorf("opening the payload of %s: %w", arch, perr)
		}
		pbscommon.ShareChunkCache(ra, pra)
		return pbscommon.NewSplitPXARReaderAt(ra, size, pra, psize)
	}
	return pbscommon.NewPXARReaderAt(ra, size), nil
}

// restoreFilesWith restores with every option of the Restore screen. The
// finishing steps (owners, times, the archive's records, the side-car,
// overwrite by kind) are the shared ones of salvanza-cli and the app
// (pbscommon/restore_finish.go). A key the snapshot was not made with, or a
// signed snapshot whose signature does not match, is refused first.
func restoreFilesWith(a Access, s SnapshotInfo, job RestoreJob, progress func(file string)) (RestoreResult, error) {
	defer pbscommon.SmallerHeap()()
	var res RestoreResult
	if s.isImage() {
		return restoreImage(a, s, job, progress) // restore_image.go
	}
	dest := job.Dest
	if !job.InPlace {
		if dest == "" {
			return res, fmt.Errorf("choose a folder to restore into")
		}
		// The destination itself is made by the restore, as salvanza-cli
		// restore has it, so that the archive's own top folder (its owner,
		// permissions and times) is put back on it. A folder that is already
		// there is left as it is. A flat restore puts files straight into it.
		mk := filepath.Dir(filepath.Clean(dest))
		if job.Flat {
			mk = dest
		}
		if err := os.MkdirAll(mk, 0o755); err != nil {
			return res, fmt.Errorf("the destination folder: %w", err)
		}
	}
	if len(s.Archives) == 0 {
		return res, fmt.Errorf("this snapshot holds no files to restore")
	}
	c, err := a.clientFor(s, job.Passphrase)
	if err != nil {
		return res, err
	}
	c.Connect(true, s.Type)
	defer c.Close()
	if err := pbscommon.CheckSnapshotKey(c); err != nil {
		return res, err
	}
	// The details this client records beside the archive (the side-car:
	// Windows permissions, attributes, creation times, streams and links;
	// Linux attributes the archive cannot hold, such as the SELinux label;
	// macOS ACLs, flags and birth times), put back as the app's restore does.
	// A snapshot without one (the official client's) gives nil. Only the
	// details of the ticked files are kept: those of a few folders out of a
	// large backup are a small part of all of them.
	sel := pbscommon.FileMetaSelection{}
	for _, arch := range s.Archives {
		if mine, use := archiveIncludes(arch, job.Includes); use {
			sel[archiveBase(arch)] = mine
		}
	}
	fileMeta, _ := c.DownloadFileMetaFor(sel)
	// Details of many files are kept in a temporary file: freed at the end.
	defer func() { _ = fileMeta.Close() }()
	ch := job.Choices
	if job.InPlace {
		ch.Overwrite = pbscommon.OverwriteAll() // in place replaces what is there
	}

	failed, firstFail := 0, ""
	var notes []string
	ticked := 0 // folders something is ticked in
	for _, arch := range s.Archives {
		if _, use := archiveIncludes(arch, job.Includes); use {
			ticked++
		}
	}
	// Before anything is written: a folder of the backup never goes through a
	// link that is at the destination under another case.
	for _, arch := range s.Archives {
		mine, use := archiveIncludes(arch, job.Includes)
		if t := archiveTarget(dest, arch, job.Flat && len(mine) > 0, len(s.Archives), ticked); use && !job.InPlace && t != dest {
			if why := pbscommon.LinkInPlaceOf(t); why != "" {
				return res, fmt.Errorf("nothing was restored: %s", why)
			}
		}
	}
	for _, arch := range s.Archives {
		mine, use := archiveIncludes(arch, job.Includes)
		if !use {
			continue // nothing ticked in this archive
		}
		reader, err := openArchiveReader(c, arch)
		if err != nil {
			return res, err
		}
		if progress != nil {
			reader.SetFileCallback(progress)
		}

		// Where this archive's files go.
		var meta *pbscommon.BackupMeta
		var base pbscommon.PathRewriter
		switch {
		case job.InPlace:
			meta = readBackupMeta(reader)
			root, err := inPlaceRoot(meta, job.AllowCrossHost)
			if err != nil {
				return res, err
			}
			res.Targets = append(res.Targets, root)
			base = func(p string) string {
				if p == "" {
					return root
				}
				return filepath.Join(root, filepath.FromSlash(p))
			}
		case job.Flat && len(mine) > 0:
			target := archiveTarget(dest, arch, true, len(s.Archives), ticked)
			res.Targets = append(res.Targets, target)
			base = flatRewriter(target, mine)
		default:
			target := archiveTarget(dest, arch, false, len(s.Archives), ticked)
			if target != dest {
				if err := os.MkdirAll(dest, 0o755); err != nil {
					return res, err
				}
			}
			res.Targets = append(res.Targets, target)
			base = func(p string) string { return filepath.Join(target, filepath.FromSlash(p)) }
		}
		archRoot := res.Targets[len(res.Targets)-1]

		var archMeta *pbscommon.BackupFileMeta
		if fileMeta != nil {
			archMeta = fileMeta.Archives[archiveBase(arch)]
		}
		// Owners (root on Unix), times, the archive's own records (extended
		// attributes, POSIX ACLs, file capabilities, file attributes, quota
		// project id) with the options to leave some out, placeholder
		// permissions of a Windows or pre-2.0 archive never applied, and
		// Windows links made again as the kind they were.
		ch.PrepareReader(reader, meta, archMeta)
		// Owners mapped in the Restore screen (ui_restore_owner.go).
		if ch.Owners() {
			reader.SetOwnerMap(restoreOwnerMap.Load())
		}
		reader.SetHashFiles(job.Verify)
		rewriter, err := ch.OverwriteRewriter(reader, mine, pbscommon.SkipBackupMeta(base))
		if err != nil {
			return res, fmt.Errorf("listing %s: %w", arch, err)
		}
		// What was restored, kept in a temporary file once the list is long
		// (pbscommon.ExtractedList), freed when this archive is done.
		files, err := reader.ExtractList(rewriter, pbscommon.NormalizeIncludes(mine), ch.Overwrite.Any())
		if err != nil {
			// Stopped before FinishDirs: a folder the extraction opened to
			// write into gets its earlier mode back, as in the app.
			if files != nil {
				_ = pbscommon.RelockDirsOf(files)
				_ = files.Close()
			}
			return res, err
		}
		// Every file is written: the chunks the reader holds are not needed
		// by the passes that follow, as in salvanza-cli restore.
		reader.DropCache()
		if err := finishArchive(files, func() error {
			if !job.InPlace && !job.Flat {
				_ = os.MkdirAll(archRoot, 0o755) // an archive with nothing selected
			}
			// Folder times and modes, the side-car's details, file attributes
			// such as immutable last (FinishDirs also closes again a folder the
			// extraction opened, so no RelockDirs here).
			fin, err := ch.FinishRestoreOf(files, archMeta)
			if err != nil {
				return err
			}
			if n := fin.MetaNote(); n != "" {
				notes = append(notes, n)
			}
			notes = append(notes, fin.Meta.DetailLines()...)
			notes = append(notes, fin.Relocked...)
			// A Unix backup restored on Windows: its owners and modes, which
			// Windows cannot hold, kept in a script that puts them back on Unix.
			if runtime.GOOS == "windows" && !ch.IgnoreOwnership && !ch.IgnorePermissions && reader.UnixPermsWanted(nil) {
				if _, err := pbscommon.WriteUnixPermsScriptOf(archRoot, s.Type+"/"+s.BackupID+"/"+s.Time.UTC().Format(time.RFC3339)+" "+arch, files); err != nil {
					return err
				}
			}
			if err := files.Each(func(_ int, f *pbscommon.PXARExtractedFile) bool {
				switch {
				case f.Skipped && f.Expected && f.SkipReason() == "already exists":
					res.Kept++
				case f.Skipped && !f.Expected:
					failed++
					if firstFail == "" {
						firstFail = f.Path + ": " + f.SkipReason()
					}
				case !f.Skipped && f.IsDir:
					res.Folders++
				case !f.Skipped:
					res.Files++
				}
				return true
			}); err != nil {
				return err
			}
			if job.Verify {
				rep, _ := pbscommon.VerifyRestoredOf(context.Background(), files, nil)
				res.Verified += rep.Verified
				res.VerifyFailed = append(res.VerifyFailed, rep.Failures...)
				if n := rep.Note(); n != "" {
					notes = append(notes, n)
				}
			}
			return nil
		}); err != nil {
			return res, err
		}
	}
	res.Note = strings.Join(notes, "; ")
	if failed > 0 {
		return res, fmt.Errorf("%d files restored, %d could not be, for example %s", res.Files, failed, firstFail)
	}
	if len(res.VerifyFailed) > 0 {
		return res, fmt.Errorf("%d restored files do not match the backup, for example %s", len(res.VerifyFailed), res.VerifyFailed[0])
	}
	return res, nil
}

// finishArchive runs the steps after one archive's files are written (do)
// and then frees their list, whatever do returns.
func finishArchive(files *pbscommon.ExtractedList, do func() error) error {
	defer func() { _ = files.Close() }()
	return do()
}
