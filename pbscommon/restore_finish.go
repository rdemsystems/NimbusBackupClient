package pbscommon

// The choices a restore of a file archive takes, and the steps that finish
// one once its files are written, as salvanza-cli restore has them (and the
// official client's restore: --ignore-acls, --ignore-xattrs,
// --ignore-ownership, --ignore-permissions, --overwrite and its kinds). The
// command line, the app and the text window all decide with this one code, so
// an option means the same in each of them.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
)

// OverwriteKinds says what a restore may put in place of something that is
// already there: the archive's files, its symbolic links, its hard links.
// None: what is there is kept (and counted as kept).
type OverwriteKinds struct {
	Files     bool `json:"files"`
	Symlinks  bool `json:"symlinks"`
	Hardlinks bool `json:"hardlinks"`
}

// OverwriteAll is every kind: -overwrite.
func OverwriteAll() OverwriteKinds {
	return OverwriteKinds{Files: true, Symlinks: true, Hardlinks: true}
}

// Any reports whether anything may be replaced.
func (k OverwriteKinds) Any() bool { return k.Files || k.Symlinks || k.Hardlinks }

// Everything reports whether every entry may replace what is there, so no
// entry needs to be looked at by kind. Hard links are files to the check
// (salvanza-cli: -overwrite-files with -overwrite-symlinks is everything).
func (k OverwriteKinds) Everything() bool { return k.Files && k.Symlinks }

// AllowFiles and AllowLinks say whether a file (or hard link) and a symbolic
// link of the backup may replace what is there.
func (k OverwriteKinds) AllowFiles() bool { return k.Files || k.Hardlinks }
func (k OverwriteKinds) AllowLinks() bool { return k.Symlinks }

// RestoreChoices are the options of a file restore. The zero value restores
// everything the backup recorded and keeps what is already there.
type RestoreChoices struct {
	// IgnoreACLs leaves ACLs out: POSIX ACLs (Linux), NTFS owner and
	// permissions (Windows), the ACL (macOS).
	IgnoreACLs bool `json:"ignore_acls"`
	// IgnoreXattrs leaves extended attributes out (file capabilities stay);
	// on Windows the alternate data streams and NTFS extended attributes.
	IgnoreXattrs bool `json:"ignore_xattrs"`
	// IgnoreOwnership leaves owners and groups as the restoring account.
	// Owners are only ever put back by root on Linux, macOS and the BSDs.
	IgnoreOwnership bool `json:"ignore_ownership"`
	// IgnorePermissions leaves the permission bits out (files and folders
	// get the mode a new one gets here), and on Windows the file attributes,
	// on macOS, FreeBSD and NetBSD the file flags, on Solaris the system
	// attributes.
	IgnorePermissions bool `json:"ignore_permissions"`
	// NoTimes leaves files and folders with the time of the restore.
	NoTimes bool `json:"no_times"`
	// Overwrite: what may replace something already there.
	Overwrite OverwriteKinds `json:"overwrite"`
}

// CanSetOwners reports whether this process can put owners back at all:
// root on a Unix system. Elsewhere the owner option has no effect.
func CanSetOwners() bool { return runtime.GOOS != "windows" && os.Geteuid() == 0 }

// Owners reports whether this restore puts the recorded owners back.
func (c RestoreChoices) Owners() bool { return CanSetOwners() && !c.IgnoreOwnership }

// EntryMeta is which of the archive's own records extraction applies.
func (c RestoreChoices) EntryMeta() EntryMetaOptions {
	return EntryMetaOptions{Xattrs: true, Attributes: true, NoACLs: c.IgnoreACLs, NoPlainXattrs: c.IgnoreXattrs}
}

// MetaApply is which of the side-car's details ApplyFileMeta puts back.
func (c RestoreChoices) MetaApply() FileMetaApplyOptions {
	return FileMetaApplyOptions{
		ACLs:         !c.IgnoreACLs,
		Xattrs:       !c.IgnoreXattrs,
		Attrs:        !c.IgnorePermissions,
		Streams:      !c.IgnoreXattrs,
		Created:      (runtime.GOOS == "windows" || runtime.GOOS == "darwin" || runtime.GOOS == "solaris") && !c.NoTimes,
		KeepNewTimes: c.NoTimes,
	}
}

// PrepareReader sets up reader for an extraction with these choices: owners,
// times, the archive's own records, the placeholder permissions of an archive
// that records none (meta, when known, says whether it was made on Windows),
// and the recorded kind of each Windows link (archMeta, the side-car's part
// for this archive; nil when there is none).
func (c RestoreChoices) PrepareReader(reader *PXARReader, meta *BackupMeta, archMeta *BackupFileMeta) {
	reader.SetRestoreOwnership(c.Owners())
	reader.SetRestoreTimes(!c.NoTimes)
	reader.SetRestoreDetails(c.EntryMeta())
	if fm := reader.PlaceholderFileMode(meta); fm != 0 {
		reader.SetFixedPermissions(fm)
	}
	reader.SetLinkInfo(LinkInfoFor(archMeta))
	// Sparse files are marked sparse as they are written, and a raw EFS export
	// is recreated as the encrypted file (or saved as <name>.efs).
	reader.SetFileMetaInfo(FileMetaInfoFor(archMeta))
	// On a Synology volume with ACLs an entry that was in ACL mode gets no
	// mode, which would take it out of ACL mode (filemeta_syno.go).
	reader.SetSynoACL(archMeta)
	// A case-sensitive Windows folder is made so before anything goes in it.
	// This is the folder's structure, not a permission: with it off, sub and
	// SUB would merge and a file be lost, so it is put back whatever the
	// choice of restoring attributes and permissions.
	reader.SetDirInit(DirInitFor(archMeta))
}

// OverwriteRewriter wraps base so that, when only some kinds may replace
// what is there, an entry of another kind is left out where something
// already exists. It returns base itself when no such check is needed. includes
// is the selection the extraction gets: only that part of the archive is looked
// through for its links, and no content is read.
func (c RestoreChoices) OverwriteRewriter(reader *PXARReader, includes []string, base PathRewriter) (PathRewriter, error) {
	k := c.Overwrite
	if !k.Any() || k.Everything() {
		return base, nil
	}
	links := map[string]bool{}
	if err := reader.eachSelectedLazy(includes, func(e PXARTreeEntry) error {
		if e.IsSymlink {
			links[e.Path] = true
		}
		return nil
	}); err != nil {
		return nil, err
	}
	allowLinks, allowFiles := k.AllowLinks(), k.AllowFiles()
	reader.keepFiles = !allowFiles
	return func(p string) string {
		dst := base(p)
		if dst == "" {
			return ""
		}
		// The place first: nothing is looked at through a link that is not
		// followed (throughOtherLink, a link guard).
		if reader.placeRefused(p, dst, false) != "" {
			return dst // the extraction reports it
		}
		fi, err := os.Lstat(OSPath(dst))
		if err != nil || fi.IsDir() || reader.takenByAnother(dst) || reader.underCreatedLink(dst) {
			return dst // the extraction writes or reports it
		}
		if links[p] && !allowLinks || !links[p] && !allowFiles {
			reader.keptThere = true
			reader.noteCaseKept(dst)
			if links[p] && !deferWindowsLinks && fi.Mode()&os.ModeSymlink != 0 {
				reader.noteLink(dst, false)
			}
			return ""
		}
		return dst
	}, nil
}

// CheckRestoreTarget refuses a target that is a file, or a folder that
// already holds something when allowExisting is off (as the official
// client's restore without --allow-existing-dirs).
func CheckRestoreTarget(target string, allowExisting bool) error {
	fi, err := os.Stat(OSPath(target))
	if err != nil {
		return nil
	}
	if !fi.IsDir() {
		return fmt.Errorf("the target %s is a file, not a folder", target)
	}
	if !allowExisting {
		if ents, _ := os.ReadDir(OSPath(target)); len(ents) > 0 {
			return fmt.Errorf("the target folder %s is not empty: allow existing folders to restore into it (folders already there are merged into)", target)
		}
	}
	return nil
}

// RestoreFinish is what FinishRestore did.
type RestoreFinish struct {
	// Notes: what of the archive's own records could not be applied, one per
	// line with the path.
	Notes []string
	// Meta: what of the side-car was put back.
	Meta FileMetaApplyResult
	// EFS: what became of encrypted (EFS) files; its Lines are for the result.
	EFS EFSSummary
	// Relocked: one line for each folder whose protective flags the
	// extraction lifted to write into it and the restore put back
	// (RelockFolderFlags).
	Relocked []string
}

// MetaNote is a short sentence on what was not put back, or "".
func (f RestoreFinish) MetaNote() string {
	note := ""
	if n := f.Meta.Failed + f.Meta.StreamsFailed + f.Meta.CreatedFailed; n > 0 && len(f.Meta.Errors) > 0 {
		note = fmt.Sprintf("recorded permissions or attributes not put back on %d (for example %s)", n, f.Meta.Errors[0])
	}
	if len(f.Notes) > 0 {
		if note != "" {
			note += "; "
		}
		note += fmt.Sprintf("%d details from the archive not applied (for example %s)", len(f.Notes), f.Notes[0])
	}
	return note
}

// FinishRestore runs the steps after one archive's files are written, in
// the order the official client has them: folder times, then each folder's
// mode, owner and recorded details, the default modes with
// IgnorePermissions, the side-car's details (archMeta, may be nil), and the
// file attributes such as immutable, and on Windows the folders' times
// (ApplyFolderTimesLast), last, since nothing can change those files
// afterwards. A folder whose protective flags the extraction lifted to write
// into it gets them back at the very end, unless the backup's own protect it
// by then (RelockFolderFlags), also when the restore stops early. Only a
// cancelled side-car apply returns an error.
func (c RestoreChoices) FinishRestore(files []PXARExtractedFile, archMeta *BackupFileMeta) (RestoreFinish, error) {
	return c.FinishRestoreOf(FileSlice(files), archMeta)
}

// FinishRestoreOf is FinishRestore for any list of files, such as the
// ExtractedList an extraction kept on disk. A failure to read the list or the
// details back from disk is returned as well, after the steps that could run.
func (c RestoreChoices) FinishRestoreOf(files RestoredFiles, archMeta *BackupFileMeta) (out RestoreFinish, _ error) {
	defer func() { out.Relocked = RelockFolderFlags(files) }()
	var readErr error
	keep := func(err error) {
		if err != nil && readErr == nil {
			readErr = err
		}
	}
	if !c.NoTimes {
		_, _, err := ApplyDirTimesOf(files)
		keep(err)
	}
	notes, err := MetaNotesOf(files)
	keep(err)
	dirNotes, err := FinishDirsOf(files, c.Owners())
	keep(err)
	out.Notes = append(notes, dirNotes...)
	if c.IgnorePermissions {
		keep(DefaultModesOf(files))
	}
	res, err := ApplyFileMetaOf(archMeta, files, c.MetaApply())
	out.Meta = res
	efs, eerr := SummarizeEFSOf(files, archMeta)
	out.EFS = efs
	keep(eerr)
	if err != nil {
		return out, err
	}
	flagNotes, err := ApplyEntryFlagsOf(files)
	keep(err)
	out.Notes = append(out.Notes, flagNotes...)
	// Folder times really last (Windows): short names, object IDs, streams and
	// permissions given to what is inside a folder would change them again.
	_, _, err = ApplyFolderTimesLastOf(files, archMeta, c.MetaApply())
	keep(err)
	return out, readErr
}

// CheckManifestKey refuses a key that is not the one the snapshot was
// signed or encrypted with, as the official client's check_fingerprint.
func CheckManifestKey(m *BackupManifest, crypt *CryptConfig) error {
	if crypt == nil || m.Unprotected.KeyFingerprint == nil {
		return nil
	}
	want := strings.ToLower(strings.TrimSpace(*m.Unprotected.KeyFingerprint))
	if want != "" && want != crypt.Fingerprint() {
		return fmt.Errorf("incorrect key: the snapshot was made with the key %s, and the key given is %s", want, crypt.Fingerprint())
	}
	return nil
}

// CheckSnapshotKey reads the snapshot's manifest through c (a reader
// session on it) and, when c has a key, refuses a key the snapshot was not
// made with (signed or encrypted) and a signed manifest whose signature does
// not match, before anything is restored, as salvanza-cli restore does. A
// snapshot read without a key passes (an encrypted one is refused by
// CheckArchiveKey as before), and so does one whose manifest cannot be read:
// the restore then fails, if it must, as before.
func CheckSnapshotKey(c *PBSClient) error {
	if c == nil || c.Crypt == nil {
		return nil
	}
	raw, err := c.DownloadBlob(ManifestBlobName)
	if err != nil {
		return nil
	}
	return CheckManifestKeyRaw(raw, c.Crypt)
}

// CheckManifestKeyRaw is CheckManifestKey and VerifyManifestSignature on a
// manifest as stored. A wrong key for an encrypted snapshot is a
// *SnapshotKeyError, as CheckArchiveKey gives.
func CheckManifestKeyRaw(raw []byte, crypt *CryptConfig) error {
	if crypt == nil {
		return nil
	}
	var m BackupManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return errors.New("the snapshot's manifest cannot be read: " + err.Error())
	}
	if err := CheckManifestKey(&m, crypt); err != nil {
		for _, f := range m.Files {
			if f.CryptMode == CryptModeEncrypt {
				return &SnapshotKeyError{Archive: f.Filename, SnapshotKey: strings.ToLower(strings.TrimSpace(*m.Unprotected.KeyFingerprint)), GivenKey: crypt.Fingerprint()}
			}
		}
		return err
	}
	return VerifyManifestSignature(raw, crypt)
}
