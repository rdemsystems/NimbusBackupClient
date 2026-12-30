package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"pbscommon"
	"security"
)

// parallelExtractWorkers is how many files a parallel extraction writes at once.
const parallelExtractWorkers = 4

// RestoreMode picks where extracted files land on disk.
//
// Original restores back to the original filesystem location captured in the
// backup metadata sidecar (requires hostname + OS to match). The two Alternate
// modes write under opts.DestPath: Abs preserves the archive's full directory
// layout, Flat strips the longest common prefix of the user's selection so a
// single file lands at dest/<basename>.
type RestoreMode string

const (
	RestoreModeOriginal      RestoreMode = "original"
	RestoreModeAlternateAbs  RestoreMode = "alternate_abs"
	RestoreModeAlternateFlat RestoreMode = "alternate_flat"
)

// RestoreOptions contains all parameters for a restore operation.
//
// IncludePaths is the list of archive-relative paths to extract. Empty means
// "extract everything in the snapshot". Selecting a directory implies all
// descendants. Paths use forward slashes (archive style); backslashes are
// accepted and normalized.
//
// RestoreACLs re-applies the captured NTFS ACLs/DOS attributes (Windows) or
// POSIX ACLs/xattrs (Linux) from the snapshot's metadata blob. File mtimes,
// and folder mtimes in a final pass, are restored unless KeepNewTimes is set.
// On Windows, alternate data streams and NTFS extended attributes recorded in
// the blob are written back unless SkipStreams is set.
type RestoreOptions struct {
	BaseURL         string
	AuthID          string
	Secret          string
	Ticket          string // PBS session ticket (u/p login); preferred over AuthID/Secret when set
	CSRFToken       string
	Datastore       string
	Namespace       string
	CertFingerprint string
	BackupID        string
	SnapshotTime    time.Time
	DestPath        string

	// BackupType is the snapshot's PBS type: "host" (the default when empty:
	// folder and machine backups) or "vm" (a machine backup made as a Proxmox
	// VE VM). Filled from the snapshot list by fillSnapshotKind when unset.
	BackupType string
	// snapshotFiles is the snapshot's manifest file list, also from the
	// snapshot list; it tells a disk image (only .img.fidx archives) apart.
	snapshotFiles []string

	// Crypt unlocks an encrypted snapshot. Nil means a plain snapshot. Every
	// chunk fetch goes through pbscommon.PBSClient.GetChunkData, which needs
	// it to decrypt and to recompute the index's sha256(plaintext || id_key)
	// digests for verification.
	Crypt *pbscommon.CryptConfig

	// Mode selects the destination policy. Empty defaults to alternate_abs
	// (legacy behaviour: dest + full archive path).
	Mode RestoreMode

	// AllowCrossHost permits an in-place restore even when the snapshot was
	// taken on a different machine. Honored only in RestoreModeOriginal.
	AllowCrossHost bool

	IncludePaths []string
	Overwrite    bool
	RestoreACLs  bool // applies NTFS ACLs/attributes (Windows) or POSIX ACLs/xattrs (Linux)
	// SkipStreams leaves recorded alternate data streams and extended
	// attributes out ("Restore alternate data streams" unticked). The zero
	// value restores them, so Undelete, Roll back and other callers do.
	SkipStreams bool
	// KeepNewTimes leaves restored files and folders with the time they were
	// written ("Restore modification times" unticked). The zero value restores
	// the backed-up times, so every other caller keeps doing that.
	KeepNewTimes bool
	// Choices, when set, are the Restore page's finer options, the same as
	// salvanza-cli restore's (pbscommon.RestoreChoices): ACLs, extended
	// attributes, owners, permissions, times and what may replace what is
	// already there, each on its own. Nil keeps the switches above as they
	// always were, so Undelete, Roll back and other callers are unchanged.
	// restoreChoicesInto sets the switches above to match.
	Choices *pbscommon.RestoreChoices
	// OwnerMap, when set, changes the owners a root restore on Unix puts back
	// (restore_owner.go); nil restores the recorded ones.
	OwnerMap *pbscommon.OwnerMap

	// Ctx, when set, bounds the whole restore: cancelling it aborts an
	// in-flight chunk fetch immediately (see DIDXReaderAt.SetContext) instead
	// of only stopping between chunks. RestoreSnapshotInline sets this itself
	// via newRestoreContext() when the caller leaves it nil, mirroring how
	// BackupOptions.Ctx/newBackupContext work for backups (added 2026-09-22
	// after a live restore hung forever with no way to cancel it — see
	// GetChunkData's doc comment for the underlying bug).
	Ctx context.Context

	OnProgress func(percent float64, message string)

	// OnStage reports the current phase of the restore ("preparing",
	// "locating", "transferring", "dirtimes", "acls") so the GUI can label it under the
	// progress bar. detail is "i/n" while several archives are being
	// restored, otherwise empty.
	OnStage func(stage, detail string)

	// OnFile reports the archive path of the file currently being written.
	// May be called from several goroutines and very often; the receiver
	// is expected to throttle.
	OnFile func(path string)

	// OnStats delivers structured live progress (bytes transferred) so the GUI
	// can show a real transfer rate, mirroring BackupOptions.OnStats. Restore
	// has no chunk-reuse/failure concept (every needed chunk is downloaded
	// fresh from the reader's perspective), so this is narrower than
	// BackupProgressStats — just bytes done/total and which archive is
	// currently being fetched.
	OnStats func(*RestoreProgressStats)

	// OnSummary, when set, is called once extraction has finished with the
	// number of files written, directories created and file bytes written
	// (Reports-tab history). Not called when extraction fails outright.
	OnSummary func(files, dirs int, bytes int64)

	// OnNameChange, when set, is told of each entry restored under another
	// name because Windows refuses its own (a backup made on Linux or macOS
	// restored on Windows): its path in the archive and the path it was
	// restored to. Each is also written to the log.
	OnNameChange func(archivePath, path string)

	// VerifyAfterRestore re-reads every restored file once extraction is done
	// and checks size and SHA-256 against what the snapshot delivered (stage
	// "verifying"). A mismatch fails the restore but never deletes anything.
	VerifyAfterRestore bool
	// OnVerifySummary reports the outcome of that pass: how many files matched
	// and one "path: reason" line per file that did not.
	OnVerifySummary func(verified int, failures []string)

	// ParallelExtraction opts into pbscommon.PXARReader.ExtractWithRewriterParallel
	// instead of the original ExtractWithRewriter — see Config.ParallelRestore's
	// doc comment. Defaults to false (the proven sequential path).
	ParallelExtraction bool

	// ArchiveIncludes, when set, selects files per archive by the archive's
	// raw manifest name ("f__data.mpxar.didx") and archive-relative paths,
	// instead of IncludePaths' display-name-prefixed form. Archives not in
	// the map are skipped. Used by Undelete and Roll back, which already know
	// exactly which archive and path each file comes from.
	ArchiveIncludes map[string][]string

	// ArchiveRoots, with Mode original, gives each archive's restore root
	// (the Backup Set's own folder for it) by raw archive name, instead of
	// the OriginalPath in the snapshot's metadata. Archives not in the map
	// are skipped.
	ArchiveRoots map[string]string

	// TargetRoot, when set, is called with each folder a Mode original
	// restore takes from the snapshot's metadata (OriginalPath, one per
	// folder of a multi-folder snapshot), before anything is written there;
	// an error ends the restore. The web page's restores check the folder
	// and connect to it there when it is on a network share (restore_app.go).
	TargetRoot func(root string) error

	// LinkGuard, when set, is asked about each symbolic link or junction met
	// in the place of a folder below where the restore writes, before anything
	// is looked at or written through it, and about the place a restored link
	// without a recorded kind points to before that is looked at: "" lets it
	// be followed, otherwise what is below it is left out with that reason
	// (pbscommon.PXARReader.SetLinkGuard). The web page's restores refuse a
	// link that leads to another computer (actor.linkGuard).
	LinkGuard func(dir string) string

	// PlaceGuard, when set, is asked about the place of each file, folder
	// and link before it is made there: "" lets it be made, otherwise it is
	// left out with that reason (pbscommon.PXARReader.SetPlaceGuard). The web
	// page's restores refuse the service's own folders (actor.placeGuard).
	PlaceGuard func(fullPath string) string

	// LinkTargetGuard, when set, is asked about the place a restored link
	// leads to instead of PlaceGuard (pbscommon.LinkTargetRefused), for a
	// restore from a disk image. Undelete and Roll back in a machine set's
	// folders give who's own guard there (setLinkGuard.Target): the links of
	// the backup are made again wherever they lead.
	LinkTargetGuard func(fullPath string) string

	// NoLinksInPlace: a folder or file a restore from a disk image makes, or
	// puts details on, that is a symbolic link or junction (one there before,
	// or swapped in since) is left as it is (linkInPlaceOf), and nothing is
	// written through it. The links of the backup are made as links. Undelete
	// and Roll back in a machine set's folders.
	NoLinksInPlace bool

	// ExpectedSkip, when set, says of the reason an entry was left out
	// whether it is left out as expected, with a warning, not as failed (a
	// link or junction on the way: setLinkGuard.Expected).
	ExpectedSkip func(why string) bool

	// KeepExisting stops Mode original from forcing Overwrite: a file that
	// exists at its target path is left alone and reported as skipped.
	KeepExisting bool

	// OnExtracted, when set, receives every extracted entry (files written,
	// folders created, skips) once extraction has finished.
	OnExtracted func(files []pbscommon.PXARExtractedFile)
}

// RestoreProgressStats is the structured payload behind RestoreOptions.OnStats.
// BytesDone/BytesTotal are estimated from chunk-fetch counts against the
// archive's total size (chunks vary somewhat in size, so this is an
// approximation, not an exact byte count) — good enough for a progress UI's
// transfer-rate display, the same standard BackupProgressStats is held to.
//
// For a directory restore BytesDone/BytesTotal cover every folder being
// restored (restorePlan), and the Folder fields the one being restored now:
// its number of FolderCount (from 1), its original path, and how much of it is
// written. FolderCount is 0 when there are no folders to tell apart (a disk
// image restore).
type RestoreProgressStats struct {
	BytesDone      uint64 `json:"bytes_done"`
	BytesTotal     uint64 `json:"bytes_total"`
	CurrentArchive string `json:"current_archive,omitempty"`
	FolderIndex    int    `json:"folder_index,omitempty"`
	FolderCount    int    `json:"folder_count,omitempty"`
	FolderPath     string `json:"folder_path,omitempty"`
	FolderDone     uint64 `json:"folder_done,omitempty"`
	FolderTotal    uint64 `json:"folder_total,omitempty"`
}

// restoreStatsEvent is the restore:stats event's payload for the GUI.
func restoreStatsEvent(s *RestoreProgressStats) map[string]interface{} {
	return map[string]interface{}{
		"bytesDone":      s.BytesDone,
		"bytesTotal":     s.BytesTotal,
		"currentArchive": s.CurrentArchive,
		"folderIndex":    s.FolderIndex,
		"folderCount":    s.FolderCount,
		"folderPath":     s.FolderPath,
		"folderDone":     s.FolderDone,
		"folderTotal":    s.FolderTotal,
	}
}

// CancelRestore and CancelRestoreRun: restore_runs.go.

// SnapshotInfo contains information about a backup snapshot.
type SnapshotInfo struct {
	BackupType string
	BackupID   string
	BackupTime time.Time
	Size       int64
	Owner      string
	Protected  bool
	Files      []string
}

// SnapshotEntry is a single file or directory inside a snapshot, suitable for
// driving a tree view in the GUI.
type SnapshotEntry struct {
	Path    string `json:"path"`
	IsDir   bool   `json:"is_dir"`
	Size    uint64 `json:"size"`
	ModTime int64  `json:"mtime"`
	// Origin is set on each archive's top row only: the folder the archive
	// was made from (its own metadata's original path, "C:\" or "/" for a
	// drive root). The tree shows a drive root by it and builds each row's
	// original location on it, so every folder of a set uses its own.
	Origin string `json:"origin,omitempty"`
}

// isClientMetaEntry reports whether a listed path is this program's own
// record at the top of an archive (BackupMetaFilename): wrapped, the path
// starts with the archive's name in the tree. It is not one of the user's
// files and is never restored (pbscommon.SkipBackupMeta), so it is not
// listed: ticked alone, it made a restore that matched nothing.
func isClientMetaEntry(p string, wrapped bool) bool {
	if !wrapped {
		return p == BackupMetaFilename
	}
	_, rest, ok := strings.Cut(p, "/")
	return ok && rest == BackupMetaFilename
}

// withoutClientMeta is entries without the archives' own records
// (isClientMetaEntry).
func withoutClientMeta(entries []SnapshotEntry, wrapped bool) []SnapshotEntry {
	out := entries[:0]
	for _, e := range entries {
		if !e.IsDir && isClientMetaEntry(e.Path, wrapped) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// ListSnapshotsInline lists available snapshots from PBS.
// SECURITY: Only lists snapshots from the specified PBS server/datastore/namespace
// to prevent cross-server snapshot access.
func ListSnapshotsInline(baseURL, authID, secret, ticket, csrf, datastore, namespace, certFingerprint, backupID string) ([]SnapshotInfo, error) {
	writeBackupLog(fmt.Sprintf("Listing snapshots for backup ID: %s on %s/%s/%s", backupID, security.SanitizeURL(baseURL), datastore, namespace))

	client := &pbscommon.PBSClient{
		BaseURL:          baseURL,
		CertFingerPrint:  certFingerprint,
		AuthID:           authID,
		Secret:           secret,
		Ticket:           ticket,
		CSRFToken:        csrf,
		Datastore:        datastore,
		Namespace:        namespace,
		Insecure:         certFingerprint != "",
		CompressionLevel: pbscommon.CompressionFastest,
		Manifest: pbscommon.BackupManifest{
			BackupID: backupID,
		},
	}

	manifests, err := client.ListSnapshots()
	if err != nil {
		writeBackupLog(fmt.Sprintf("Failed to list snapshots: %v", err))
		return nil, fmt.Errorf("failed to list snapshots: %v", err)
	}

	result := make([]SnapshotInfo, 0)
	for _, m := range manifests {
		// Partial match supports split backups: searching "JDS-SRV-1" matches
		// "JDS-SRV-1_D_DATA" or "JDS-SRV-1_PART-A".
		if backupID != "" && !strings.Contains(m.BackupID, backupID) {
			continue
		}

		info := SnapshotInfo{
			BackupType: m.BackupType,
			BackupID:   m.BackupID,
			BackupTime: time.Unix(m.BackupTime, 0),
			Size:       m.Size,
			Owner:      m.Owner,
			Protected:  m.Protected,
			Files:      make([]string, 0, len(m.Files)),
		}
		for _, f := range m.Files {
			info.Files = append(info.Files, f.Filename)
		}
		rememberSnapshot(baseURL, datastore, namespace, info)
		result = append(result, info)
	}

	writeBackupLog(fmt.Sprintf("Found %d snapshots", len(result)))
	return result, nil
}

// resolveArchiveNames returns the real data-archive filenames (".pxar.didx")
// actually present in this snapshot's manifest, in manifest order.
//
// This exists because every "backup.pxar.didx" default and hardcoded literal
// in this file predates the 2026-09-21 single-session multi-archive backend
// restructure: before that, a directory backup always produced exactly one
// archive, always named literally "backup.pxar.didx", so a hardcoded default
// was harmless. It no longer is — every archive since that restructure is
// named after the source folder (archiveBaseName in backup_inline.go), so
// opening "backup.pxar.didx" directly (as opposed to going through the
// catalog, which stores the real name and doesn't care what it's called)
// fails with a dynamic-index-not-found error. Browsing/listing/meta-reading
// were unaffected because assembleSnapshotTree's catalog fast path never
// needed the literal name to be real — only RestoreSnapshotInline's own final
// extraction step opened an index directly by that hardcoded name.
//
// Filters out non-pxar manifest entries (the ACL/status blobs, index.json
// itself) by suffix — no other file type in this fork's manifests ends in
// ".pxar.didx".
// Data archives come in two forms: a classic single-stream archive
// ("<name>.pxar.didx") and a split one written by the official client's data
// or metadata change-detection modes ("<name>.mpxar.didx" for the metadata
// stream plus "<name>.ppxar.didx" for the file contents). A split archive is
// named by its metadata stream everywhere in this file; the payload stream is
// derived from it when the archive is opened.
const (
	classicArchiveSuffix = ".pxar.didx"
	splitMetaSuffix      = ".mpxar.didx"
	splitPayloadSuffix   = ".ppxar.didx"
)

// isDataArchive reports whether a manifest filename is a data archive this
// client can restore (classic, or the metadata half of a split pair).
func isDataArchive(name string) bool {
	return strings.HasSuffix(name, classicArchiveSuffix) || strings.HasSuffix(name, splitMetaSuffix)
}

// isSplitArchive reports whether name is the metadata half of a split archive.
func isSplitArchive(name string) bool { return strings.HasSuffix(name, splitMetaSuffix) }

// splitPayloadName returns the payload stream that belongs to a split
// archive's metadata stream.
func splitPayloadName(metaName string) string {
	return strings.TrimSuffix(metaName, splitMetaSuffix) + splitPayloadSuffix
}

// archiveBaseOf strips the data-archive suffix: "docs.pxar.didx" and
// "docs.mpxar.didx" both give "docs" (the key the ACL side-car uses).
func archiveBaseOf(name string) string {
	if isSplitArchive(name) {
		return strings.TrimSuffix(name, splitMetaSuffix)
	}
	return strings.TrimSuffix(name, classicArchiveSuffix)
}

func resolveArchiveNames(opts RestoreOptions) ([]string, error) {
	names, _, err := resolveArchives(opts)
	return names, err
}

// archiveSelection is one archive's share of a restore's selection, as paths
// relative to the archive, and whether the selection touches it at all.
//
// The GUI's browse tree shows every path prefixed with the archive's display
// name (wrapper; see resolveArchiveDisplayNames), but the archive itself only
// holds raw, unprefixed paths (PXAR's own root is always unnamed), so passing
// the wrapped paths straight to ExtractWithRewriter would never match anything
// and restore nothing. That applies to every restore mode. An empty overall
// selection means everything, in every archive. opts.ArchiveIncludes, when
// set, gives each archive's paths directly instead.
//
// An archive the selection does not touch must be skipped, not given an empty
// list: ExtractWithRewriter takes an empty list as "extract everything".
//
// The archive's own top folder ("") stands for all of it: what is selected
// below it as well is left out, or the extraction, which drops the empty path,
// would restore only that.
func archiveSelection(opts RestoreOptions, wrapper, archiveName string, includes []string) ([]string, bool) {
	if opts.ArchiveIncludes != nil {
		own := opts.ArchiveIncludes[archiveName]
		if slices.Contains(own, "") {
			return []string{""}, true
		}
		return own, len(own) > 0
	}
	referenced := len(includes) == 0
	var own []string
	for _, inc := range includes {
		norm := strings.ReplaceAll(inc, "\\", "/")
		switch {
		case norm == wrapper:
			return []string{""}, true
		case strings.HasPrefix(norm, wrapper+"/"):
			rel := strings.TrimPrefix(norm, wrapper+"/")
			if rel == BackupMetaFilename {
				// The archive's own record is never restored (SkipBackupMeta):
				// asked for alone, it must not make the archive's list empty,
				// which would restore all of it.
				continue
			}
			own = append(own, rel)
			referenced = true
		}
	}
	return own, referenced
}

// wholeArchiveSelected reports whether an archive's own selection (from
// archiveSelection) is the whole archive: everything was selected (no paths
// at all), or the archive's own top folder is. raw: the paths were given per
// archive (ArchiveIncludes), where an empty list never means everything.
func wholeArchiveSelected(own, overall []string, raw bool) bool {
	if !raw && len(overall) == 0 {
		return true
	}
	for _, p := range own {
		if p == "" {
			return true
		}
	}
	return false
}

// wrappedIncludesFor is the part of a GUI selection (paths as the browse
// tree shows them, under each archive's display name) inside one archive.
func wrappedIncludesFor(paths []string, wrapper string) []string {
	var out []string
	for _, p := range paths {
		norm := strings.ReplaceAll(p, "\\", "/")
		if norm == wrapper || strings.HasPrefix(norm, wrapper+"/") {
			out = append(out, p)
		}
	}
	return out
}

// resolveArchives is resolveArchiveNames plus each archive's size from the
// manifest: for a split archive, its metadata and payload streams together.
// A restore weighs each folder's share of the progress bar by it.
func resolveArchives(opts RestoreOptions) ([]string, map[string]int64, error) {
	client := &pbscommon.PBSClient{
		BaseURL:          opts.BaseURL,
		CertFingerPrint:  opts.CertFingerprint,
		AuthID:           opts.AuthID,
		Secret:           opts.Secret,
		Ticket:           opts.Ticket,
		CSRFToken:        opts.CSRFToken,
		Datastore:        opts.Datastore,
		Namespace:        opts.Namespace,
		Insecure:         opts.CertFingerprint != "",
		CompressionLevel: pbscommon.CompressionFastest,
	}
	manifests, err := client.ListSnapshots()
	if err != nil {
		return nil, nil, fmt.Errorf("failed to look up snapshot manifest: %w", err)
	}
	target := opts.SnapshotTime.Unix()
	for _, m := range manifests {
		if m.BackupID != opts.BackupID || m.BackupTime != target {
			continue
		}
		names := make([]string, 0, len(m.Files))
		fileSize := make(map[string]int64, len(m.Files))
		for _, f := range m.Files {
			fileSize[f.Filename] = f.Size
			if isDataArchive(f.Filename) {
				names = append(names, f.Filename)
			}
		}
		if len(names) == 0 {
			return nil, nil, fmt.Errorf("snapshot manifest has no data archive (.pxar.didx or .mpxar.didx) — nothing to restore")
		}
		sizes := make(map[string]int64, len(names))
		for _, n := range names {
			sizes[n] = fileSize[n]
			if isSplitArchive(n) {
				sizes[n] += fileSize[splitPayloadName(n)]
			}
		}
		return names, sizes, nil
	}
	return nil, nil, fmt.Errorf("snapshot %s/%s not found while resolving its archive name",
		opts.BackupID, opts.SnapshotTime.Format(time.RFC3339))
}

// withSnapshotReader opens a snapshot archive over a LAZY chunk-backed reader and
// hands it to fn. Chunks are fetched from PBS on demand (with an LRU cache) as fn
// reads, instead of downloading and reassembling the whole archive into a temp
// file first. This removes the "free %TEMP% space == archive size" requirement
// and lets selective restore skip the chunks of files the caller did not select.
// The PBS reader session stays open for the duration of fn.
// archiveIncludes is THIS archive's own archive-relative selection (already
// stripped of the display-name wrapper — see the caller's own comment on
// archiveIncludes), used ONLY to narrow progress reporting to the actual
// selection instead of the whole archive — see the archiveSize/effective*
// comment below. Pass nil when there's no progress callback to feed (the
// MetaCheap/other read-only callers) or when the caller doesn't have a
// single clean selection to offer; either way this never changes what gets
// extracted, only what the progress bar reports while it happens.
func withSnapshotReader(opts RestoreOptions, archiveName, logTag string, archiveIncludes []string, progress func(done, total int, bytesDone, bytesTotal int64), cancel func() bool, fn func(*pbscommon.PXARReader) error) error {
	if archiveName == "" {
		archiveName = "backup.pxar.didx"
	}
	if opts.BaseURL == "" || ((opts.AuthID == "" || opts.Secret == "") && opts.Ticket == "") {
		return fmt.Errorf("PBS connection parameters required")
	}
	if opts.BackupID == "" {
		return fmt.Errorf("backup ID required")
	}
	if opts.Datastore == "" {
		return fmt.Errorf("datastore required")
	}

	client := &pbscommon.PBSClient{
		BaseURL:          opts.BaseURL,
		CertFingerPrint:  opts.CertFingerprint,
		AuthID:           opts.AuthID,
		Secret:           opts.Secret,
		Ticket:           opts.Ticket,
		CSRFToken:        opts.CSRFToken,
		Datastore:        opts.Datastore,
		Namespace:        opts.Namespace,
		Insecure:         opts.CertFingerprint != "",
		CompressionLevel: pbscommon.CompressionFastest,
		Crypt:            opts.Crypt,
		Manifest: pbscommon.BackupManifest{
			BackupID:   opts.BackupID,
			BackupTime: opts.SnapshotTime.Unix(),
		},
		// With debug logging on, the protocol trace (redacted) goes into
		// the backup log.
		Trace: debugTrace(opts.Ctx),
	}
	client.Connect(true, opts.backupType())
	defer client.Close()

	// archiveSize is set right below, before any chunk fetch can happen
	// (NewDIDXReaderAt only downloads the index and returns — chunks are
	// fetched lazily by fn's later reads) — safe for this closure to capture.
	//
	// effectiveSize/effectiveChunks narrow progress reporting to the actual
	// SELECTION instead of the whole archive, when archiveIncludes resolves
	// to exactly one clean target below — found live 2026-09-30 (a user
	// restoring one subfolder out of a 458GB combined archive): bytesTotal
	// was always the whole archive's size regardless of IncludePaths, making
	// a small selection's progress bar look like it was restoring everything.
	// Both default to 0 (meaning "use the whole-archive values", today's
	// original behavior) and are only set once, further down, after the
	// reader exists and ResolveArchivePathBST has had a chance to run — safe
	// for this closure to capture by reference since it only ever FIRES
	// later, during real chunk fetches triggered by fn, same as archiveSize
	// above already relies on.
	var archiveSize int64
	var effectiveSize int64
	var effectiveChunks int
	// resolvingSpan suppresses progress reporting entirely while
	// ResolveArchivePathBST (below) is navigating the GOODBYE tables to find
	// the selection's span — that navigation itself fetches/caches a few
	// chunks, which would otherwise report against the not-yet-narrowed
	// whole-archive totals for a brief, misleading moment. Better to emit
	// nothing for that handful of chunks than emit something wrong; the
	// synthetic post-resolution update (below) always reports the first real
	// number the caller sees whenever a single clean selection is in play.
	var resolvingSpan bool
	// For a split archive the bulk of the data is the payload stream, so that
	// is the stream progress is reported against; the small metadata stream
	// is opened separately below.
	split := isSplitArchive(archiveName)
	dataName := archiveName
	if split {
		dataName = splitPayloadName(archiveName)
	}
	ra, size, err := client.NewDIDXReaderAt(dataName, 64, func(fetched, total int) {
		if fetched == total || fetched%32 == 0 {
			writeBackupLog(fmt.Sprintf("%s: fetched %d/%d chunks of %s", logTag, fetched, total, dataName))
		}
		if progress != nil && !resolvingSpan {
			reportSize := archiveSize
			reportTotal := total
			if effectiveSize > 0 {
				reportSize = effectiveSize
			}
			if effectiveChunks > 0 {
				reportTotal = effectiveChunks
			}
			if fetched > reportTotal {
				fetched = reportTotal
			}
			var bytesDone int64
			if reportTotal > 0 {
				bytesDone = int64(float64(reportSize) * float64(fetched) / float64(reportTotal))
				if bytesDone > reportSize {
					// fetched exceeded our narrowed estimate — the fast path
					// (see ResolveArchivePathBST below) wasn't actually used
					// for some reason and the walk touched more than this
					// selection alone. Clamp rather than show >100%.
					bytesDone = reportSize
				}
			}
			progress(fetched, reportTotal, bytesDone, reportSize)
		}
	})
	if err != nil {
		writeBackupLog(fmt.Sprintf("Failed to open snapshot reader (%s): %v", logTag, err))
		return fmt.Errorf("failed to open snapshot archive: %w", err)
	}
	archiveSize = size
	// Bounds each individual chunk fetch (chunkFetchTimeout) and lets a
	// cancelled opts.Ctx abort one that's already in flight — see
	// GetChunkData's doc comment. Safe to call even when opts.Ctx is nil
	// (SetContext falls back to context.Background()).
	ra.SetContext(opts.Ctx)
	// Combine the caller's own cancel predicate (if any, e.g. a cross-snapshot
	// search's own stop button) with the restore context so EITHER aborts
	// between-chunk reads immediately, not just a hung in-flight one.
	ra.SetCancelCheck(func() bool {
		if cancel != nil && cancel() {
			return true
		}
		return opts.Ctx != nil && opts.Ctx.Err() != nil
	})

	var reader *pbscommon.PXARReader
	var metaRA *pbscommon.DIDXReaderAt
	if split {
		var metaSize int64
		var merr error
		metaRA, metaSize, merr = client.NewDIDXReaderAt(archiveName, 64, nil)
		if merr != nil {
			writeBackupLog(fmt.Sprintf("Failed to open metadata stream (%s): %v", logTag, merr))
			return fmt.Errorf("failed to open snapshot archive metadata: %w", merr)
		}
		pbscommon.ShareChunkCache(metaRA, ra)
		metaRA.SetContext(opts.Ctx)
		metaRA.SetCancelCheck(func() bool {
			if cancel != nil && cancel() {
				return true
			}
			return opts.Ctx != nil && opts.Ctx.Err() != nil
		})
		var serr error
		reader, serr = pbscommon.NewSplitPXARReaderAt(metaRA, metaSize, ra, size)
		if serr != nil {
			writeBackupLog(fmt.Sprintf("Split archive %s is not readable (%s): %v", archiveName, logTag, serr))
			return fmt.Errorf("failed to open split archive %s: %w", archiveName, serr)
		}
	} else {
		reader = pbscommon.NewPXARReaderAt(ra, size)
	}

	// A selection is narrowed to the byte ranges of the data stream it will
	// actually read (PXARReader.LimitToSelection): the selected subtrees' spans
	// for a classic archive, each selected file's payload for a split one
	// (found by walking the small metadata stream only). Read-ahead is then
	// held inside those ranges and progress is sized to them. When the
	// selection cannot be narrowed (a classic archive whose includes do not
	// all resolve through the GOODBYE BST), effectiveSize/effectiveChunks stay
	// 0 and progress reports against the whole archive exactly as before.
	// This only changes what is fetched ahead and how progress is sized,
	// never what is extracted (that is entirely ExtractWithRewriter's call).
	// Until 2026-10-07 this covered only one include in a classic archive;
	// a split snapshot restore of 4 folders (8.6 GB of a 480 GB snapshot)
	// reported against the whole archive and read ahead without bound.
	if len(pbscommon.NormalizeIncludes(archiveIncludes)) > 0 {
		resolvingSpan = true
		selected, rerr := reader.LimitToSelection(archiveIncludes)
		resolvingSpan = false
		if rerr != nil {
			writeBackupLog(fmt.Sprintf("%s: selection not narrowed (%v); progress counts the whole archive", logTag, rerr))
		} else {
			effectiveSize = selected.Bytes
			effectiveChunks = selected.Chunks
			if split {
				// Progress counts selected files' content, the same bytes
				// selected.Bytes sums.
				reader.SetSelectedProgress(true)
			}
			writeBackupLog(fmt.Sprintf("%s: selection is %s in %d chunks (%d ranges) of %s",
				logTag, formatByteSize(uint64(selected.Bytes)), effectiveChunks, selected.Ranges, dataName))
			if effectiveSize < 1 {
				// Nothing but empty files and folders: avoid a zero total.
				effectiveSize = 1
			}

			// Resolution ran with reporting suppressed (resolvingSpan,
			// above), so the caller hasn't seen anything yet. If extraction
			// below finds everything it needs already cached from
			// resolution (common for a small target), no "new chunk" event
			// will fire at all to give it its first update. Emit one
			// synthetic update now, with the real fetched-so-far count
			// (ra.Stats()) against the narrowed totals, so the caller always
			// sees at least one accurate data point regardless of what
			// extraction does next.
			if progress != nil {
				fetchedSoFar := ra.Stats().ChunksFetched
				reportTotal := effectiveChunks
				if reportTotal < 1 {
					reportTotal = 1
				}
				if fetchedSoFar > reportTotal {
					fetchedSoFar = reportTotal
				}
				bytesDone := int64(float64(effectiveSize) * float64(fetchedSoFar) / float64(reportTotal))
				if bytesDone > effectiveSize {
					bytesDone = effectiveSize
				}
				progress(fetchedSoFar, reportTotal, bytesDone, effectiveSize)
			}
		}
	}
	fnErr := fn(reader)

	// Diagnostic timing breakdown (added 2026-09-23, alongside the chunk
	// prefetch work): FetchNanos/HashNanos are summed across however many
	// concurrent prefetch fetches ran, so they can exceed real elapsed time —
	// CopyNanos/FSOverheadNanos are real wall-clock (extraction is
	// single-threaded), so they're the more direct signal for "is the
	// filesystem side now the bottleneck".
	rs := ra.Stats()
	ps := reader.Stats()
	writeBackupLog(fmt.Sprintf(
		"%s: timing breakdown for %s — chunk fetch %.2fs (network+decompress, %d chunks, %d of them fetched again after leaving the cache), hash verify %.2fs, archive copy %.2fs, filesystem overhead %.2fs (create/close/rename/chtimes)",
		logTag, archiveName,
		time.Duration(rs.FetchNanos).Seconds(), rs.ChunksFetched, rs.ChunksRefetched,
		time.Duration(rs.HashNanos).Seconds(),
		time.Duration(ps.CopyNanos).Seconds(),
		time.Duration(ps.FSOverheadNanos).Seconds(),
	))

	return fnErr
}

// listSnapshotViaCatalog lists a snapshot's file tree from the compact
// catalog.pcat1.didx instead of walking the multi-GB data archive. The catalog
// holds only names, sizes and mtimes, so a full listing fetches a few MB rather
// than re-reading the whole backup — the difference between seconds and hours
// on large datastores.
//
// Returns ok=false (with no error) when the snapshot has no usable catalog
// (legacy snapshots predating catalog upload, or a parse failure) so the caller
// can fall back to the PXAR walk. meta is read separately and cheaply from the
// start of the data archive; it is best-effort and may be nil.
func listSnapshotViaCatalog(opts RestoreOptions, cancel func() bool) (entries []SnapshotEntry, meta *BackupMeta, ok bool) {
	client := &pbscommon.PBSClient{
		BaseURL:          opts.BaseURL,
		CertFingerPrint:  opts.CertFingerprint,
		AuthID:           opts.AuthID,
		Secret:           opts.Secret,
		Ticket:           opts.Ticket,
		CSRFToken:        opts.CSRFToken,
		Datastore:        opts.Datastore,
		Namespace:        opts.Namespace,
		Insecure:         opts.CertFingerprint != "",
		CompressionLevel: pbscommon.CompressionFastest,
		Crypt:            opts.Crypt,
		Manifest: pbscommon.BackupManifest{
			BackupID:   opts.BackupID,
			BackupTime: opts.SnapshotTime.Unix(),
		},
		Trace: debugTrace(opts.Ctx), // debug logging: into the backup log
	}
	client.Connect(true, opts.backupType())
	defer client.Close()

	ra, size, err := client.NewDIDXReaderAt("catalog.pcat1.didx", 64, nil)
	if err != nil {
		writeBackupLog(fmt.Sprintf("Catalog unavailable for %s@%d (%v), falling back to data-archive walk",
			opts.BackupID, opts.SnapshotTime.Unix(), err))
		return nil, nil, false
	}
	ra.SetContext(opts.Ctx)
	ra.SetCancelCheck(func() bool {
		if cancel != nil && cancel() {
			return true
		}
		return opts.Ctx != nil && opts.Ctx.Err() != nil
	})

	buf := make([]byte, size)
	if _, rerr := ra.ReadAt(buf, 0); rerr != nil && rerr != io.EOF {
		writeBackupLog(fmt.Sprintf("Catalog read failed for %s@%d: %v, falling back", opts.BackupID, opts.SnapshotTime.Unix(), rerr))
		return nil, nil, false
	}

	catEntries, perr := pbscommon.ParseCatalog(buf)
	if perr != nil {
		writeBackupLog(fmt.Sprintf("Catalog parse failed for %s@%d: %v, falling back", opts.BackupID, opts.SnapshotTime.Unix(), perr))
		return nil, nil, false
	}

	// Every entry is now prefixed by its own archive's RAW name (e.g.
	// "c__testdata_backup_of_compaq_486_laptop.pxar.didx/BLOCKB") — see
	// ParseCatalog's doc comment. Collect the distinct top-level archive
	// names so they can be remapped to a human-readable one derived from each
	// archive's own meta sidecar, instead of showing the internal slug (or,
	// for a genuinely multi-folder job, showing several archives' contents
	// unlabelled and merged together — the actual bug this fixes).
	archiveNameSet := make(map[string]bool)
	for _, e := range catEntries {
		if e.IsDir && !strings.Contains(e.Path, "/") {
			archiveNameSet[e.Path] = true
		}
	}
	archiveNames := make([]string, 0, len(archiveNameSet))
	for name := range archiveNameSet {
		archiveNames = append(archiveNames, name)
	}
	displayNames, metaByArchive := resolveArchiveDisplayNames(opts, archiveNames, cancel)

	entries = make([]SnapshotEntry, 0, len(catEntries))
	for _, e := range catEntries {
		archiveName, rest, _ := strings.Cut(e.Path, "/")
		display := displayNames[archiveName]
		if display == "" {
			display = archiveName
		}
		path := display
		if rest != "" {
			path = display + "/" + rest
		}
		entry := SnapshotEntry{Path: path, IsDir: e.IsDir, Size: e.Size, ModTime: e.ModTime}
		if rest == "" && e.IsDir {
			entry.Origin = archiveOrigin(metaByArchive[archiveName])
		}
		entries = append(entries, entry)
	}

	// Origin banner meta: best-effort, whichever archive has one. A genuinely
	// per-archive banner (for a real multi-folder job) would need real UI
	// work beyond tonight's scope — this keeps the existing single-banner
	// behavior, now sourced from resolveArchiveDisplayNames' own reads
	// instead of a separate readSnapshotMetaCheap call.
	for _, name := range archiveNames {
		if m := metaByArchive[name]; m != nil {
			meta = m
			break
		}
	}

	writeBackupLog(fmt.Sprintf("Catalog listing for %s@%d: %d entries via fast path (%d catalog bytes, %d archive(s))",
		opts.BackupID, opts.SnapshotTime.Unix(), len(entries), size, len(archiveNames)))
	return entries, meta, true
}

// resolveArchiveDisplayNames maps each archive's own raw name (as stored in
// the manifest/catalog, e.g. "c__testdata_....pxar.didx") to a human-readable
// display name derived from that archive's own meta sidecar
// (originalFolderName(OriginalPath): the originally-selected folder's own name,
// which PXAR's archive format itself never records; see WriteDir's toplevel
// doc comment). Falls back to the raw archive name when no meta / no
// OriginalPath is available (legacy snapshots, or a best-effort read
// failure). Collisions (two archives whose original folders share a
// basename) are disambiguated with a " (2)", " (3)", ... suffix, walked in
// sorted archive-name order so the mapping is deterministic — this exact
// function is called again at restore time (RestoreSnapshotInline) to
// translate the GUI's displayed selection back to real archive-relative
// paths, so both calls must produce an identical mapping for the same
// snapshot.
func resolveArchiveDisplayNames(opts RestoreOptions, archiveNames []string, cancel func() bool) (displayNames map[string]string, metaByArchive map[string]*BackupMeta) {
	sorted := append([]string(nil), archiveNames...)
	sort.Strings(sorted)

	displayNames = make(map[string]string, len(sorted))
	metaByArchive = make(map[string]*BackupMeta, len(sorted))
	used := make(map[string]bool, len(sorted))

	for _, archiveName := range sorted {
		meta := readArchiveMetaCheap(opts, archiveName, cancel)
		metaByArchive[archiveName] = meta

		name := archiveName
		if meta != nil {
			if base := originalFolderName(meta.OriginalPath); base != "" {
				name = base
			}
		}
		final := name
		for n := 2; used[final]; n++ {
			final = fmt.Sprintf("%s (%d)", name, n)
		}
		used[final] = true
		displayNames[archiveName] = final
	}
	return displayNames, metaByArchive
}

// originalFolderName is the last element of a backed-up folder's original
// path, whichever system took the backup: "/" and "\" both end an element,
// so a Windows backup browsed on Linux shows "Docs" for C:\Users\me\Docs,
// not the whole path. (filepath.Base splits only on the running system's
// separators; the whole Windows path then became the name, and as the
// selection's "\" are made "/" before it is matched to this name, a restore
// of it on Linux matched nothing, found 2026-11-07.) "" for a drive or share
// root ("C:\", "/") or no path, which are no folder name: the archive's own
// name is used then.
func originalFolderName(p string) string { return pbscommon.OriginalFolderName(p) }

// readArchiveMetaCheap reads only the meta sidecar from a specific archive.
// A multi-folder job's snapshot has one archive per originally-selected
// folder, each carrying its OWN meta sidecar (GenerateBackupMeta is called
// per-directory at backup time — see backup_inline.go) — needed to reconstruct
// each archive's own original folder name on restore (see
// wrapRewriterForArchive) and for browse-tree display (see
// resolveArchiveDisplayNames). PXARReader.ReadVirtualFile stops walking as
// soon as the root-level sidecar is found, and since it is written before any
// real file content the walk fetches just the first chunk(s). Best-effort:
// any failure returns nil.
func readArchiveMetaCheap(opts RestoreOptions, archiveName string, cancel func() bool) *BackupMeta {
	var meta *BackupMeta
	err := withSnapshotReader(opts, archiveName, "MetaCheap", nil, nil, cancel, func(reader *pbscommon.PXARReader) error {
		meta = tryReadBackupMeta(reader)
		return nil
	})
	if err != nil {
		writeBackupLog(fmt.Sprintf("Cheap meta read failed for %s@%d archive=%s: %v", opts.BackupID, opts.SnapshotTime.Unix(), archiveName, err))
		return nil
	}
	return meta
}

// assembleSnapshotTree returns a snapshot's full file tree plus its meta
// sidecar, preferring the compact catalog and falling back to walking the data
// archive only for snapshots without a usable catalog. Callers are responsible
// for caching the result.
//
// The catalog only describes the default data archive (backup.pxar.didx), so
// the fast path is taken only for that archive; any other archiveName goes
// straight to the walk.
func assembleSnapshotTree(opts RestoreOptions, archiveName, logTag string, cancel func() bool) ([]SnapshotEntry, *BackupMeta, error) {
	fillSnapshotKind(&opts)
	if isImageSnapshot(opts) {
		entries, err := listImageSnapshot(opts, cancel)
		return entries, nil, err
	}
	if archiveName == "" {
		archiveName = "backup.pxar.didx"
	}
	if archiveName == "backup.pxar.didx" {
		if entries, meta, ok := listSnapshotViaCatalog(opts, cancel); ok {
			return withoutClientMeta(entries, true), meta, nil
		}
		// A cancelled catalog read surfaces as ok=false (treated as "no catalog").
		// Bail before the expensive data-archive walk instead of falling back.
		if cancel != nil && cancel() {
			return nil, nil, pbscommon.ErrReadCancelled
		}
	}

	if archiveName == "backup.pxar.didx" {
		// No usable catalog. The literal "backup.pxar.didx" only exists for
		// CLI snapshots, and split snapshots made by the official client
		// carry no catalog at all, so walk every data archive the manifest
		// lists, each under the same display name the catalog path uses.
		entries, meta, err := listSnapshotByWalking(opts, logTag, cancel)
		return withoutClientMeta(entries, true), meta, err
	}

	var entries []SnapshotEntry
	var meta *BackupMeta
	err := withSnapshotReader(opts, archiveName, logTag, nil, nil, cancel, func(reader *pbscommon.PXARReader) error {
		es, lerr := reader.ListEntriesLazy()
		if lerr != nil {
			return fmt.Errorf("failed to parse archive: %v", lerr)
		}
		entries = make([]SnapshotEntry, 0, len(es))
		for _, e := range es {
			entries = append(entries, SnapshotEntry{Path: e.Path, IsDir: e.IsDir, Size: e.Size, ModTime: e.ModTime})
		}
		meta = tryReadBackupMeta(reader)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return withoutClientMeta(entries, false), meta, nil
}

// archiveOrigin is the folder an archive was made from, for its top row
// (SnapshotEntry.Origin): "" without metadata.
func archiveOrigin(m *BackupMeta) string {
	if m == nil {
		return ""
	}
	return m.OriginalPath
}

// listSnapshotByWalking lists every data archive of a snapshot by walking it,
// prefixing each archive's entries with its display name exactly as
// listSnapshotViaCatalog does, so restore's include translation (which uses
// the same resolveArchiveDisplayNames mapping) matches what the tree shows.
func listSnapshotByWalking(opts RestoreOptions, logTag string, cancel func() bool) ([]SnapshotEntry, *BackupMeta, error) {
	names, err := resolveArchiveNames(opts)
	if err != nil {
		return nil, nil, err
	}
	displayNames, metaByArchive := resolveArchiveDisplayNames(opts, names, cancel)

	var entries []SnapshotEntry
	var meta *BackupMeta
	for _, name := range names {
		display := displayNames[name]
		if display == "" {
			display = name
		}
		entries = append(entries, SnapshotEntry{Path: display, IsDir: true, Origin: archiveOrigin(metaByArchive[name])})
		werr := withSnapshotReader(opts, name, logTag, nil, nil, cancel, func(reader *pbscommon.PXARReader) error {
			es, lerr := reader.ListEntriesLazy()
			if lerr != nil {
				return fmt.Errorf("failed to parse archive %s: %v", name, lerr)
			}
			for _, e := range es {
				entries = append(entries, SnapshotEntry{Path: display + "/" + e.Path, IsDir: e.IsDir, Size: e.Size, ModTime: e.ModTime})
			}
			return nil
		})
		if werr != nil {
			return nil, nil, werr
		}
		if meta == nil && metaByArchive[name] != nil {
			meta = metaByArchive[name]
		}
	}
	writeBackupLog(fmt.Sprintf("Walk listing for %s@%d: %d entries across %d archive(s)",
		opts.BackupID, opts.SnapshotTime.Unix(), len(entries), len(names)))
	return entries, meta, nil
}

// buildSnapshotCacheKey is the canonical cache key for a given snapshot.
// Centralized so list/meta/restore all hit the same envelope.
func buildSnapshotCacheKey(opts RestoreOptions) snapshotCacheKey {
	return snapshotCacheKey{
		PBSID:      opts.BaseURL,
		Datastore:  opts.Datastore,
		Namespace:  opts.Namespace,
		BackupType: opts.backupType(),
		BackupID:   opts.BackupID,
		SnapshotAt: opts.SnapshotTime.Unix(),
	}
}

// ListSnapshotContentsInline downloads a snapshot's PXAR archive and returns
// its tree of entries (files + directories) without extracting anything to disk.
// Used by the GUI to power the restore navigation tree.
//
// Results are cached locally per snapshot — a snapshot's contents are immutable
// once written, so the cache never goes stale, only ages out. Set forceRefresh
// to bypass the cache (e.g. for a manual "Reload" button).
//
// As a side effect, the snapshot's `.proxmox_backup_client_meta.json` sidecar is parsed
// and cached too, so a subsequent ReadSnapshotMetaInline call is free.
//
// archiveName defaults to "backup.pxar.didx" when empty.
func ListSnapshotContentsInline(opts RestoreOptions, archiveName string, forceRefresh bool) ([]SnapshotEntry, error) {
	if archiveName == "" {
		archiveName = "backup.pxar.didx"
	}
	writeBackupLog(fmt.Sprintf("Listing contents: backupID=%s snapshot=%s archive=%s force=%v",
		opts.BackupID, opts.SnapshotTime.Format(time.RFC3339), archiveName, forceRefresh))

	fillSnapshotKind(&opts)
	cacheKey := buildSnapshotCacheKey(opts)
	if !forceRefresh {
		if cached, ok := loadSnapshotTreeCache(cacheKey); ok {
			writeBackupLog(fmt.Sprintf("Restore cache hit: %d entries (skipping download)", len(cached.Entries)))
			return cached.Entries, nil
		}
	}

	result, meta, err := assembleSnapshotTree(opts, archiveName, "Listing", nil)
	if err != nil {
		return nil, err
	}
	writeBackupLog(fmt.Sprintf("Listed %d entries in snapshot", len(result)))

	// Best-effort cache write — a failure here just means the next listing pays
	// the assembly cost again. Meta is cached alongside so a later
	// GetSnapshotMeta call doesn't re-download anything.
	if werr := saveSnapshotTreeCache(cacheKey, result, meta); werr != nil {
		writeBackupLog(fmt.Sprintf("Restore cache write failed: %v", werr))
	}

	return result, nil
}

// tryReadBackupMeta extracts the .proxmox_backup_client_meta.json sidecar from an
// already-parsed archive. Returns nil on any failure (legacy snapshots,
// corrupted JSON, missing file) — meta is informational, never fatal.
func tryReadBackupMeta(reader *pbscommon.PXARReader) *BackupMeta {
	raw, err := reader.ReadVirtualFile(BackupMetaFilename)
	if err != nil {
		// os.ErrNotExist is expected for legacy snapshots created before the
		// sidecar shipped — log at debug volume only.
		writeBackupLog(fmt.Sprintf("Backup meta sidecar not available: %v", err))
		return nil
	}
	var meta BackupMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		writeBackupLog(fmt.Sprintf("Backup meta sidecar malformed: %v", err))
		return nil
	}
	return &meta
}

// ReadSnapshotMetaInline returns the .proxmox_backup_client_meta.json sidecar stored
// at the root of a snapshot, or nil with a non-nil error when no sidecar is
// present (legacy snapshots created before the sidecar shipped).
//
// Hits the local cache first — if ListSnapshotContentsInline has run for this
// snapshot, the meta is already there and no download is performed. Otherwise
// the archive is downloaded + assembled (same cost as a listing).
func ReadSnapshotMetaInline(opts RestoreOptions, forceRefresh bool) (*BackupMeta, error) {
	if opts.BaseURL == "" || opts.AuthID == "" || opts.Secret == "" {
		return nil, fmt.Errorf("PBS connection parameters required")
	}
	if opts.BackupID == "" {
		return nil, fmt.Errorf("backup ID required")
	}
	if opts.Datastore == "" {
		return nil, fmt.Errorf("datastore required")
	}

	fillSnapshotKind(&opts)
	cacheKey := buildSnapshotCacheKey(opts)
	if !forceRefresh {
		if cached, ok := loadSnapshotTreeCache(cacheKey); ok {
			if cached.Meta != nil {
				writeBackupLog("Snapshot meta: cache hit")
				return cached.Meta, nil
			}
			// Cache exists but predates meta capture (or this snapshot has no
			// sidecar). Don't bother re-downloading just to confirm — caller
			// can pass forceRefresh=true explicitly if they want to retry.
			writeBackupLog("Snapshot meta: cache hit without meta — no sidecar in this snapshot")
			return nil, nil
		}
	}

	writeBackupLog(fmt.Sprintf("Snapshot meta: reading for backupID=%s snapshot=%s",
		opts.BackupID, opts.SnapshotTime.Format(time.RFC3339)))

	// Assemble via the catalog fast path when possible; this also returns the
	// tree, so refresh the full listing cache while we have it.
	entries, meta, err := assembleSnapshotTree(opts, "backup.pxar.didx", "Meta", nil)
	if err != nil {
		return nil, err
	}
	if werr := saveSnapshotTreeCache(cacheKey, entries, meta); werr != nil {
		writeBackupLog(fmt.Sprintf("Restore cache write failed: %v", werr))
	}

	return meta, nil
}

// buildPathRewriter validates the requested mode against the snapshot metadata
// (when needed) and returns a rewriter that maps archive paths to filesystem
// paths on this host.
//
// Validation rules:
//   - original: requires a meta sidecar with OriginalPath. OS must match
//     runtime.GOOS (no Windows-on-Linux). Hostname must match unless
//     opts.AllowCrossHost is set.
//   - alternate_abs / alternate_flat: requires opts.DestPath.
//   - flat with no IncludePaths is equivalent to abs — flat needs a selection
//     to derive a common root from.
func buildPathRewriter(opts RestoreOptions, meta *BackupMeta) (pbscommon.PathRewriter, error) {
	mode := opts.Mode
	if mode == "" {
		mode = RestoreModeAlternateAbs
	}

	switch mode {
	case RestoreModeOriginal:
		if meta == nil {
			return nil, fmt.Errorf("in-place restore not possible: this snapshot has no metadata (.proxmox_backup_client_meta.json missing), choose \"alternate location\" instead")
		}
		if meta.OriginalPath == "" {
			return nil, fmt.Errorf("in-place restore not possible: the original path is not set in the metadata")
		}
		if meta.OS != "" && meta.OS != runtime.GOOS {
			return nil, fmt.Errorf("in-place restore not possible: backup was made on %s, current machine is %s", meta.OS, runtime.GOOS)
		}
		if !opts.AllowCrossHost {
			localHost, err := os.Hostname()
			if err != nil {
				return nil, fmt.Errorf("could not read local hostname: %w", err)
			}
			if meta.Hostname != "" && !equalHostnames(meta.Hostname, localHost) {
				return nil, fmt.Errorf("in-place restore blocked: backup from %q, current machine %q — tick \"force cross-host\" if intentional", meta.Hostname, localHost)
			}
		}
		// Materialize the original root once, with native separators.
		root := filepath.Clean(meta.OriginalPath)
		if opts.TargetRoot != nil {
			if err := opts.TargetRoot(root); err != nil {
				return nil, err
			}
		}
		return func(archivePath string) string {
			if archivePath == "" {
				return root
			}
			return filepath.Join(root, filepath.FromSlash(archivePath))
		}, nil

	case RestoreModeAlternateAbs:
		if opts.DestPath == "" {
			return nil, fmt.Errorf("destination folder required")
		}
		dest := opts.DestPath
		return func(archivePath string) string {
			return filepath.Join(dest, filepath.FromSlash(archivePath))
		}, nil

	case RestoreModeAlternateFlat:
		if opts.DestPath == "" {
			return nil, fmt.Errorf("destination folder required")
		}
		// Empty selection means "restore everything" — flat is meaningless,
		// fall back to abs so the user gets a sensible result instead of
		// hundreds of files colliding at the dest root.
		if len(opts.IncludePaths) == 0 {
			dest := opts.DestPath
			return func(archivePath string) string {
				return filepath.Join(dest, filepath.FromSlash(archivePath))
			}, nil
		}
		prefix := commonAncestorDir(pbscommon.NormalizeIncludes(opts.IncludePaths))
		dest := opts.DestPath
		return func(archivePath string) string {
			// Drop archive entries above the selection root (e.g. parent
			// directory entries the walker emits as scaffolding). The walker
			// also matches ancestors of includes for mkdir scaffolding —
			// skip those so they don't pollute the flat root.
			if archivePath == "" {
				return ""
			}
			if prefix == "" {
				return filepath.Join(dest, filepath.FromSlash(archivePath))
			}
			if archivePath == prefix {
				return ""
			}
			rel := strings.TrimPrefix(archivePath, prefix+"/")
			if rel == archivePath {
				// Not a descendant of the common prefix → ancestor scaffolding,
				// drop silently.
				return ""
			}
			return filepath.Join(dest, filepath.FromSlash(rel))
		}, nil

	default:
		return nil, fmt.Errorf("unknown restore mode: %q", string(mode))
	}
}

// wrapRewriterForArchive extends an alternate_abs rewriter so restored files
// land under dest/<original folder name>/... instead of dest/... directly.
//
// PXAR's own archive format has no concept of a named root: WriteDir(toplevel)
// on the originally-selected folder writes only that folder's CONTENTS as the
// archive's top level, never the folder's own name (see WriteDir's own doc
// comment). Without this, an alternate_abs restore of a single selected folder
// silently drops that folder's own name — e.g. selecting "Backup of Compaq 486
// Laptop" restores BLOCKB/CPC/DEFENDER/... directly under dest, with no
// "Backup of Compaq 486 Laptop" wrapper — which is genuinely surprising versus
// what the user selected. Each archive's own meta sidecar still has the
// original folder's full path (captured per-directory at backup time), so
// this reconstructs the name from there instead of touching the archive
// format itself.
//
// Original mode needs no help: meta.OriginalPath IS already the absolute restore
// root there. For alternate_flat see flatUsesFolderNames.
//
// wrapper is the SAME name resolveArchiveDisplayNames computed for this
// archive (including its collision-disambiguation suffix, e.g. "Data (2)")
// — deliberately not re-derived here from meta.OriginalPath independently,
// which would let two archives whose original folders share a basename
// silently write into the same output subfolder.
func wrapRewriterForArchive(base pbscommon.PathRewriter, wrapper string) pbscommon.PathRewriter {
	if wrapper == "" {
		return base
	}
	return func(archivePath string) string {
		if archivePath == "" {
			return base(wrapper)
		}
		return base(wrapper + "/" + archivePath)
	}
}

// flatUsesFolderNames reports whether an alternate_flat restore gives its
// rewriter paths that start with the backed up folder's name, as the selection
// has them (wrapRewriterForArchive). Without it no selected file had the
// selection's common path, so none was restored, and equal names out of two
// folders took each other's place. Only one whole folder goes into the
// destination without its name.
func flatUsesFolderNames(selection []string, wrapper string, severalFolders bool) bool {
	inc := pbscommon.NormalizeIncludes(selection)
	return severalFolders || len(inc) > 0 && (len(inc) != 1 || inc[0] != wrapper)
}

// archiveRewriterFor is the rewriter of one archive of an alternate restore of
// folders archives, from the one of the whole restore (base). wrapper is the
// archive's name in the tree (and in the selection), onDisk the folder its
// files go into below the destination (diskFolderNames).
func archiveRewriterFor(base pbscommon.PathRewriter, mode RestoreMode, selection []string, wrapper, onDisk string, folders int) pbscommon.PathRewriter {
	switch {
	case mode == RestoreModeAlternateAbs:
		return wrapRewriterForArchive(base, onDisk)
	case mode == RestoreModeAlternateFlat && flatUsesFolderNames(selection, wrapper, folders > 1):
		if onDisk != wrapper && commonAncestorDir(pbscommon.NormalizeIncludes(selection)) == "" {
			// No folder in common: each archive keeps its tree from its top,
			// as with the folder tree kept, so a drive root's goes in onDisk.
			return wrapRewriterForArchive(base, onDisk)
		}
		return wrapRewriterForArchive(base, wrapper)
	}
	return base
}

// diskFolderNames is the folder each archive of an alternate restore puts its
// files in below the destination, by archive name: the archive's name in the
// tree (displayNames), as a folder backed up as a whole goes into a folder of
// its own name. An archive made from a drive or file system root ("C:\", "/")
// has no folder name: its files go straight into the destination, as they
// were below the root, the way the "keep the folder tree" hint shows
// (dest/Users/alice/doc.txt for C:\Users\alice\doc.txt). It used to go into
// a folder named after the archive's index (dest\c.mpxar.didx\Users\...).
// When a restore takes more than one root, each goes into a folder named
// after its drive ("C", "D"), so two drives are not merged into one.
func diskFolderNames(archives []string, displayNames map[string]string, metaByArchive map[string]*BackupMeta) map[string]string {
	out := make(map[string]string, len(archives))
	used := make(map[string]bool, len(archives))
	var roots []string
	for _, name := range archives {
		if isRootArchive(metaByArchive[name]) {
			roots = append(roots, name)
			continue
		}
		out[name] = displayNames[name]
		used[strings.ToLower(out[name])] = true
	}
	for _, name := range roots {
		if len(roots) == 1 {
			out[name] = ""
			continue
		}
		base := driveFolderName(metaByArchive[name].OriginalPath)
		if base == "" {
			base = displayNames[name]
		}
		final := base
		for n := 2; used[strings.ToLower(final)]; n++ {
			final = fmt.Sprintf("%s (%d)", base, n)
		}
		used[strings.ToLower(final)] = true
		out[name] = final
	}
	return out
}

// isRootArchive reports whether an archive was made from a drive or file
// system root, which has no folder name (originalFolderName).
func isRootArchive(m *BackupMeta) bool {
	return m != nil && m.OriginalPath != "" && originalFolderName(m.OriginalPath) == ""
}

// driveFolderName is "C" for a drive root "C:\" (or "C:"), "" for any other
// path.
func driveFolderName(p string) string {
	p = strings.TrimRight(p, `/\`)
	if len(p) == 2 && p[1] == ':' {
		return strings.ToUpper(p[:1])
	}
	return ""
}

// ownFolder is the folder an alternate restore makes in dest for one archive,
// "" when the archive's files go straight into dest.
func ownFolder(mode RestoreMode, dest, wrapper string, folders int) string {
	if wrapper == "" || mode != RestoreModeAlternateAbs && (mode != RestoreModeAlternateFlat || folders < 2) {
		return ""
	}
	return filepath.Join(dest, filepath.FromSlash(wrapper))
}

// selectionMatched reports whether an archive held something of its selection
// (own, from archiveSelection). whereTo is its rewriter before it leaves out
// what is kept; kept: something was, which is in no list but was matched.
func selectionMatched(own []string, whereTo pbscommon.PathRewriter, kept bool, files pbscommon.RestoredFiles) (matched bool, err error) {
	if kept || slices.Contains(own, "") { // the whole archive, which may be empty
		return true, nil
	}
	for _, inc := range own {
		want := whereTo(inc)
		if want == "" {
			continue
		}
		if err := files.Each(func(_ int, f *pbscommon.PXARExtractedFile) bool {
			// By the archive path too: an entry Windows refuses the name of is
			// restored under another one (pbscommon winnames.go).
			matched = f.Path == want || strings.HasPrefix(f.Path, want+string(os.PathSeparator)) ||
				f.ArchivePath == inc || strings.HasPrefix(f.ArchivePath, inc+"/")
			return !matched
		}); err != nil || matched {
			return matched, err
		}
	}
	return false, nil
}

// commonAncestorDir returns the longest path prefix shared by all includes,
// using forward-slash archive convention. Returns "" when the includes have
// no common directory (e.g. "a/x.txt" and "b/y.txt").
func commonAncestorDir(includes []string) string {
	if len(includes) == 0 {
		return ""
	}
	if len(includes) == 1 {
		// Single selection: parent dir is the common root. A single file
		// `a/b/c.txt` becomes flat as `c.txt`; a single dir `a/b/c` becomes
		// flat as `c/...` because the trim prefix is `a/b`.
		return parentDir(includes[0])
	}
	parts := strings.Split(includes[0], "/")
	for _, p := range includes[1:] {
		ps := strings.Split(p, "/")
		max := len(parts)
		if len(ps) < max {
			max = len(ps)
		}
		i := 0
		for i < max && parts[i] == ps[i] {
			i++
		}
		parts = parts[:i]
		if len(parts) == 0 {
			return ""
		}
	}
	return strings.Join(parts, "/")
}

func parentDir(archivePath string) string {
	i := strings.LastIndex(archivePath, "/")
	if i < 0 {
		return ""
	}
	return archivePath[:i]
}

// equalHostnames compares hostnames tolerant of case and trailing dot/domain
// (so "WIN-A" == "win-a" == "WIN-A.local").
func equalHostnames(a, b string) bool {
	norm := func(s string) string {
		s = strings.ToLower(s)
		if dot := strings.Index(s, "."); dot >= 0 {
			s = s[:dot]
		}
		return s
	}
	return norm(a) == norm(b)
}

// RestoreWarnings is what RestoreSnapshotInline returns when every file was
// restored but the details of some entries were not put back because the
// place guard refused them right before (a folder swapped for a link
// meanwhile): a restore completed with warnings, not a failure.
type RestoreWarnings struct {
	DetailsRefused int
}

func (w *RestoreWarnings) Error() string { return w.Message("Restore") }

// Message is the outcome for what (Restore, Undelete, Roll back).
func (w *RestoreWarnings) Message(what string) string {
	return completedWithWarnings(what, []string{w.Detail()})
}

// Detail says what was left out.
func (w *RestoreWarnings) Detail() string {
	n := "entries"
	if w.DetailsRefused == 1 {
		n = "entry"
	}
	return fmt.Sprintf("details were not put back on %d %s", w.DetailsRefused, n)
}

// completedWithWarnings is the outcome of a run that completed with the
// warnings given: shown in amber, not green.
func completedWithWarnings(what string, warns []string) string {
	return fmt.Sprintf("%s completed with warnings: %s. See the log.", what, strings.Join(warns, "; "))
}

// renamedMessage says how many entries were restored under another name,
// because Windows refuses theirs.
func renamedMessage(n int) string {
	if n == 1 {
		return "1 name was changed so that Windows accepts it:"
	}
	return fmt.Sprintf("%d names were changed so that Windows accepts them:", n)
}

// restoreWarningsOf is err as RestoreWarnings (nil when it is not one).
func restoreWarningsOf(err error) *RestoreWarnings {
	var w *RestoreWarnings
	if errors.As(err, &w) {
		return w
	}
	return nil
}

// RestoreSnapshotInline restores a snapshot from PBS.
// SECURITY: Only restores from the configured PBS server/datastore/namespace.
// Snapshots from other servers will fail with HTTP 404.
//
// When opts.IncludePaths is non-empty, only the matching files and directories
// are extracted. Otherwise the whole snapshot is restored.
func RestoreSnapshotInline(opts RestoreOptions) error {
	defer pbscommon.SmallerHeap()()
	// Wire a shared, user-cancellable context for this run (Stop/Cancel
	// button) — mirrors RunBackupInline's identical setup. Also bounds every
	// individual chunk fetch (see GetChunkData's doc comment for why that
	// matters on its own, independent of whether anyone clicks cancel).
	// A caller that passes its own Ctx (the restore card's restore, Undelete,
	// Roll back) has registered its run for Stop already (restore_runs.go).
	if opts.Ctx == nil {
		run, restoreCtx := newRestoreRun()
		run.start()
		defer run.done()
		opts.Ctx = restoreCtx
	}

	mode := opts.Mode
	if mode == "" {
		mode = RestoreModeAlternateAbs
	}
	writeBackupLog(fmt.Sprintf("Starting restore: snapshot=%s, mode=%s, dest=%s, includes=%d, overwrite=%v, allowCrossHost=%v from %s/%s/%s",
		opts.SnapshotTime.Format("2006-01-02T15:04:05Z"), mode, opts.DestPath, len(opts.IncludePaths), opts.Overwrite, opts.AllowCrossHost,
		security.SanitizeURL(opts.BaseURL), opts.Datastore, opts.Namespace))
	if debugOn() {
		// Its lines in the debug log, marked with the restore and counted
		// against its own limit.
		opts.Ctx = withDebugBudget(opts.Ctx, "restore "+opts.BackupID+" "+time.Now().Format("20060102-150405"))
		writeBackupLog("Debug logging is on: this restore's detail is in " + debugLogName() + ", its lines marked [" + debugLabel(opts.Ctx) + "]")
		dest := []string{}
		if opts.DestPath != "" {
			dest = append(dest, opts.DestPath)
		}
		logDebugHeader(func(l string) { writeDebugDetail(opts.Ctx, "%s", l) }, dest)
		writeDebugDetail(opts.Ctx, "Restore options: backup id %q, type %q, includes %q, keep existing %v, encrypted %v, parallel %v, verify %v",
			opts.BackupID, opts.backupType(), opts.IncludePaths, opts.KeepExisting, opts.Crypt != nil, opts.ParallelExtraction, opts.VerifyAfterRestore)
	}

	progress := func(pct float64, msg string) {
		// A message of two lines (restoreWrittenMessage) is one line in the log.
		writeBackupLog(fmt.Sprintf("Restore progress: %.1f%% - %s", pct*100, strings.ReplaceAll(msg, "\n", "; ")))
		if opts.OnProgress != nil {
			opts.OnProgress(pct, msg)
		}
	}

	stage := func(name, detail string) {
		writeBackupLog(fmt.Sprintf("Restore stage: %s %s", name, detail))
		if opts.OnStage != nil {
			opts.OnStage(name, detail)
		}
	}
	stage("preparing", "")

	if opts.BaseURL == "" || ((opts.AuthID == "" || opts.Secret == "") && opts.Ticket == "") {
		return fmt.Errorf("PBS connection parameters required")
	}
	if opts.BackupID == "" {
		return fmt.Errorf("backup ID required")
	}
	if opts.Datastore == "" {
		return fmt.Errorf("datastore required for security")
	}
	// DestPath is required for alternate modes only — original reads the
	// target from the backup metadata sidecar.
	if mode != RestoreModeOriginal && opts.DestPath == "" {
		return fmt.Errorf("destination path required")
	}

	// A machine backup: files come out of the disk image (restore_image.go).
	fillSnapshotKind(&opts)
	// A key the snapshot was not made with, or a signed snapshot whose
	// signature does not match, is refused before anything is written.
	if err := checkRestoreKey(opts); err != nil {
		return err
	}
	if isImageSnapshot(opts) {
		return restoreImageSnapshot(opts, mode, progress, stage)
	}

	// In-place restores need the sidecar up front to validate before we burn
	// time on the multi-GB download. Cheap if the snapshot was listed first.
	var meta *BackupMeta
	if mode == RestoreModeOriginal && opts.ArchiveRoots != nil {
		// The caller gives each archive's root itself (a Backup Set's own
		// folders), so the snapshot's metadata is not needed to place files.
		if !opts.KeepExisting {
			opts.Overwrite = true
		}
		writeBackupLog(fmt.Sprintf("In-place targets from the Backup Set: %d archive(s)", len(opts.ArchiveRoots)))
	} else if mode == RestoreModeOriginal {
		var err error
		meta, err = ReadSnapshotMetaInline(opts, false)
		if err != nil {
			return fmt.Errorf("reading the snapshot's file list for an in-place restore: %w", err)
		}
		// Validate immediately so the user sees the cross-host / cross-OS
		// refusal before any chunk is downloaded. The folder itself goes to
		// TargetRoot once the archives to restore are known (below): this is
		// the first archive's, which a multi-folder restore may not take.
		check := opts
		check.TargetRoot = nil
		if _, err := buildPathRewriter(check, meta); err != nil {
			return err
		}
		// In-place implies overwrite. Files in OriginalPath are by definition
		// candidates for replacement; skipping them would be confusing.
		// Undelete asks for the opposite (KeepExisting): never replace a file
		// that has reappeared.
		if !opts.KeepExisting {
			opts.Overwrite = true
		}
		writeBackupLog(fmt.Sprintf("In-place target: %s (host=%s, os=%s)", meta.OriginalPath, meta.Hostname, meta.OS))
	}
	if c := opts.Choices; c != nil && opts.Overwrite && !c.Overwrite.Any() {
		// In place replaces what is there (above): every kind.
		cc := *c
		cc.Overwrite = pbscommon.OverwriteAll()
		opts.Choices = &cc
	}

	progress(0.02, "Preparing restore...")

	// Build the rewriter before downloading so a misconfiguration (missing
	// dest, cross-host refusal) fails fast. For alternate modes meta is unused;
	// for in-place, meta was read above before download.
	var rewriter pbscommon.PathRewriter
	if mode != RestoreModeOriginal || opts.ArchiveRoots == nil {
		var err error
		noTarget := opts
		noTarget.TargetRoot = nil // given below, for the archives restored
		rewriter, err = buildPathRewriter(noTarget, meta)
		if err != nil {
			return err
		}
	}

	// Resolve the snapshot's REAL archive name(s) instead of assuming the old
	// single-archive "backup.pxar.didx" literal (see resolveArchiveNames' doc
	// comment) — one job's snapshot can hold several named archives since the
	// multi-archive backend restructure, and each needs its own extraction
	// pass. Ordinary single-folder backups (the common case) just resolve to
	// one name and loop once, exactly as before.
	archiveNames, archiveSizes, err := resolveArchives(opts)
	if err != nil {
		return err
	}
	writeBackupLog(fmt.Sprintf("Resolved %d archive(s) for this snapshot: %v", len(archiveNames), archiveNames))

	restoreCreated := runtime.GOOS == "windows" || runtime.GOOS == "darwin"

	progress(0.05, "Downloading backup archive...")
	// AssembleDIDXToFile downloads the .didx index and reassembles the actual
	// PXAR stream chunk-by-chunk into a temp file (bounded memory), then we walk
	// it from disk and stream each file payload to its destination.
	// Same display names the browse tree showed (resolveArchiveDisplayNames
	// is deterministic given the same archive list, so this reproduces
	// exactly what listSnapshotViaCatalog computed when the user was
	// selecting paths) — needed to translate the GUI's wrapper-prefixed
	// selection back to real archive-relative paths below.
	displayNames, metaByArchive := resolveArchiveDisplayNames(opts, archiveNames, nil)

	// What each archive's extraction wrote, one list after the other. A long
	// list is kept in a temporary file rather than in memory
	// (pbscommon.ExtractedList, issue #180), freed when the restore ends.
	var extracted pbscommon.RestoredSet
	var extractedLists []*pbscommon.ExtractedList
	defer func() {
		for _, l := range extractedLists {
			_ = l.Close()
		}
	}()
	// A folder whose protective flags (immutable, append only, no unlink on
	// macOS, the BSDs and Solaris) an extraction lifted to write into it gets
	// them back last, unless the backup's own flags protect it by then; also
	// when the restore stops early. Deferred before the folder modes below,
	// so it runs after them.
	defer func() {
		for _, l := range pbscommon.RelockFolderFlags(extracted) {
			writeBackupLog(l)
		}
	}()
	// The folders an extraction had to open to write into (a read-only
	// folder of an earlier restore) get their recorded mode back in
	// finishExtraction (FinishDirs). If the restore stops before it, they
	// get their earlier mode back here.
	dirsFinished := false
	defer func() {
		if !dirsFinished {
			_ = pbscommon.RelockDirsOf(extracted)
		}
	}()
	type aclJob struct {
		name  string
		meta  *BackupFileMeta
		files pbscommon.RestoredFiles
	}
	var aclJobs []aclJob
	// The archives whose details are not put back: only their Synology part.
	var synoJobs []aclJob
	// What the last pass puts the folders' times back on (every archive).
	var lastTimes []aclJob
	includesToCheck := pbscommon.NormalizeIncludes(opts.IncludePaths)
	anyIncludesMatched := false
	// Extraction fills 0.05 to extractEnd; verify (when asked for) takes the
	// slice up to 0.95 and the ACL phase the last 5%, so 100% means verified.
	extractEnd := 0.95
	if opts.VerifyAfterRestore {
		extractEnd = 0.80
	}
	extractSpan := extractEnd - 0.05

	// The archives this restore takes files from, with each one's own
	// selection (archiveSelection), in manifest order. An archive nothing in
	// the selection touches is skipped entirely.
	type plannedArchive struct {
		name     string
		includes []string
	}
	var planned []plannedArchive
	// unixPerms: every archive restored was made on Unix, so a restore on
	// Windows keeps its owners and modes (pbscommon.WriteUnixPermsScript).
	unixPerms := true
	for _, archiveName := range archiveNames {
		wrapper := displayNames[archiveName]
		includes, referenced := archiveSelection(opts, wrapper, archiveName, includesToCheck)
		if !referenced {
			writeBackupLog(fmt.Sprintf("Skipping archive %s (%s): nothing in the selection references it", archiveName, wrapper))
			continue
		}
		if mode == RestoreModeOriginal && opts.ArchiveRoots != nil && opts.ArchiveRoots[archiveName] == "" {
			writeBackupLog(fmt.Sprintf("Skipping archive %s: no folder given for it", archiveName))
			continue
		}
		planned = append(planned, plannedArchive{name: archiveName, includes: includes})
	}

	// Before anything is written: a folder of the backup never goes through a
	// link that is at the destination under another case. That archive is left
	// out and reported at the end; the others are restored.
	var refusedFolders []string
	// Where each archive goes is decided by how many were asked for, so that
	// one left out does not move the others out of their own folders.
	layoutFolders := len(planned)
	plannedNames := make([]string, 0, len(planned))
	for _, pa := range planned {
		plannedNames = append(plannedNames, pa.name)
	}
	onDiskNames := diskFolderNames(plannedNames, displayNames, metaByArchive)
	kept := planned[:0]
	for _, pa := range planned {
		if f := ownFolder(mode, opts.DestPath, onDiskNames[pa.name], len(planned)); f != "" {
			if why := pbscommon.LinkInPlaceOf(f); why != "" {
				writeBackupLog(fmt.Sprintf("Not restored, archive %s: %s", pa.name, why))
				refusedFolders = append(refusedFolders, why)
				continue
			}
		}
		kept = append(kept, pa)
	}
	planned = kept
	if len(planned) == 0 && len(refusedFolders) > 0 {
		return fmt.Errorf("nothing was restored: %s", strings.Join(refusedFolders, "; "))
	}
	// In place, each folder of a multi-folder snapshot goes back to its own
	// original path: all of them are checked (and given to TargetRoot) before
	// the first is written, so one refused does not leave the others half done.
	// Only the folders of the archives restored are: another folder of the
	// snapshot, not selected, is neither checked nor connected to. One
	// without metadata of its own goes where the first archive's does.
	if mode == RestoreModeOriginal && opts.ArchiveRoots == nil {
		for _, pa := range planned {
			m := metaByArchive[pa.name]
			if len(archiveNames) <= 1 || m == nil || m.OriginalPath == "" {
				if opts.TargetRoot == nil {
					continue // checked above
				}
				m = meta
			}
			if _, err := buildPathRewriter(opts, m); err != nil {
				return err
			}
		}
	}

	// The details recorded beside the archives: NTFS permissions and
	// attributes (applied on Windows when opts.RestoreACLs asks), creation
	// times (put back on Windows like the modification time, and the birth
	// time on macOS), and which files are raw exports of encrypted (EFS)
	// files, which must never be written out as if they were the plain
	// content; so they are fetched for every restore. Captured during backup
	// into one combined record per snapshot (gui/backup_meta_windows.go) and
	// fetched once here, after the plan and before any archive. Best effort:
	// nil on any failure (none recorded, a snapshot from another system, a
	// network error) means files restore without these details, and never
	// fails the restore. Only the details of what the plan extracts are kept:
	// those of a few folders out of a large backup are a small part of all.
	var combinedACLMeta *CombinedBackupFileMeta
	{
		aclClient := &pbscommon.PBSClient{
			BaseURL: opts.BaseURL, CertFingerPrint: opts.CertFingerprint,
			AuthID: opts.AuthID, Secret: opts.Secret, Ticket: opts.Ticket, CSRFToken: opts.CSRFToken,
			Datastore: opts.Datastore, Namespace: opts.Namespace, Insecure: opts.CertFingerprint != "",
			Crypt:    opts.Crypt, // the metadata blob is encrypted when the snapshot is
			Manifest: pbscommon.BackupManifest{BackupID: opts.BackupID, BackupTime: opts.SnapshotTime.Unix()},
			Trace:    debugTrace(opts.Ctx), // debug logging: into the backup log
		}
		aclClient.Connect(true, opts.backupType())
		sel := pbscommon.FileMetaSelection{}
		for _, pa := range planned {
			sel[archiveBaseOf(pa.name)] = pa.includes
		}
		if m, aerr := downloadCombinedBackupFileMeta(aclClient, sel); aerr == nil {
			combinedACLMeta = m
			// The details of many files are kept in a temporary file: freed
			// when the restore ends.
			defer func() { _ = m.Close() }()
		} else {
			writeBackupLog(fmt.Sprintf("WARNING: the file details of this snapshot could not be read (%v): restoring without NTFS permissions, attributes and alternate data streams", aerr))
		}
		// Open until the restore ends: alternate data streams too large for the
		// details file are read from the snapshot through it.
		defer aclClient.Close()
	}

	if opts.ArchiveIncludes != nil {
		// Raw archive-relative paths were given: there are no wrapped paths
		// to check against what was extracted (the check below the loop).
		includesToCheck = nil
	}
	// Each folder's share of the bar, the bytes and the time left is its size
	// (restorePlan): a whole folder's from the manifest; part of one from the
	// browse tree the selection was made in (its sizes are still in memory);
	// otherwise unknown, and the plan falls back to equal shares.
	planSizes := make([]int64, len(planned))
	var treeIdx *snapshotTreeIndex
	if len(planned) > 1 && opts.ArchiveIncludes == nil {
		treeIdx = peekSnapshotIndex(opts)
	}
	for i, pa := range planned {
		if wholeArchiveSelected(pa.includes, includesToCheck, opts.ArchiveIncludes != nil) {
			planSizes[i] = archiveSizes[pa.name]
		} else if treeIdx != nil {
			planSizes[i] = int64(treeIdx.selectionBytes(wrappedIncludesFor(opts.IncludePaths, displayNames[pa.name])))
		}
	}
	plan := newRestorePlan(planSizes)
	writeBackupLog(fmt.Sprintf("Restore plan: %d folder(s), sizes %v, weighted by size: %v", len(planned), planSizes, plan.weighted()))

	for i, pa := range planned {
		archiveName, archiveIncludes := pa.name, pa.includes
		wrapper := displayNames[archiveName]
		folderPath := wrapper
		if m := metaByArchive[archiveName]; m != nil && m.OriginalPath != "" {
			folderPath = m.OriginalPath
		}

		// Reconstruct THIS archive's own originally-selected folder name on
		// disk (alternate_abs only — see wrapRewriterForArchive's doc
		// comment). Each archive has its own meta sidecar, so a multi-folder
		// job wraps each folder under its own name, not just a single global
		// one.
		archiveRewriter := archiveRewriterFor(rewriter, mode, opts.IncludePaths, wrapper, onDiskNames[archiveName], layoutFolders)
		if mode == RestoreModeOriginal && opts.ArchiveRoots == nil && len(archiveNames) > 1 {
			// Each folder of a multi-folder snapshot goes back to its own
			// original path (its own metadata), not the first folder's.
			if m := metaByArchive[archiveName]; m != nil && m.OriginalPath != "" {
				if rw, rerr := buildPathRewriter(opts, m); rerr == nil {
					archiveRewriter = rw
				} else {
					return rerr
				}
			}
		}
		if mode == RestoreModeOriginal && opts.ArchiveRoots != nil {
			// Archives without a folder were left out of planned above.
			root := filepath.Clean(opts.ArchiveRoots[archiveName])
			archiveRewriter = func(archivePath string) string {
				if archivePath == "" {
					return root
				}
				return filepath.Join(root, filepath.FromSlash(archivePath))
			}
		}

		var extractedHere *pbscommon.ExtractedList
		whereTo, keptThere := archiveRewriter, false // before it leaves out what is kept
		synoActive := false                          // the extraction made Synology ACL decisions
		archiveDetail := ""
		if len(planned) > 1 {
			archiveDetail = fmt.Sprintf("%d/%d", i+1, len(planned))
		}
		stage("locating", archiveDetail)

		// The bar tracks bytes WRITTEN to disk (reported by the extractors as
		// each file completes), not chunks fetched: download runs ahead of
		// the writers, so a fetch-driven bar parked at its ceiling while
		// files were still being created. Each archive's share of the
		// 0.05-0.95 range is its share of the bytes (restorePlan), and
		// reaches its end only when its last file is on disk. Chunk counts
		// stay in the message (and the speed/Data line) as the separate
		// download indicator.
		var (
			uiMu          sync.Mutex
			uiPct         = 0.05 + extractSpan*plan.fraction(i, 0)
			uiTotal       int64
			uiWritten     int64
			uiFetched     int64
			uiChunksDone  int
			uiChunksTotal int
			uiLastEmit    time.Time
		)
		// statsNow: the figures for the GUI. Downloaded is the folders before
		// this one in full plus this one's share fetched so far, of every
		// folder's size (this folder's own when the sizes are not all known);
		// the Folder fields are this folder's. Caller holds uiMu.
		statsNow := func() *RestoreProgressStats {
			done, total := uiFetched, uiTotal
			if plan.weighted() {
				done, total = plan.bytesAt(i, ratio(uiFetched, uiTotal)), plan.total()
			}
			return &RestoreProgressStats{
				BytesDone:      uint64(done),
				BytesTotal:     uint64(total),
				CurrentArchive: archiveName,
				FolderIndex:    i + 1,
				FolderCount:    len(planned),
				FolderPath:     folderPath,
				FolderDone:     uint64(uiWritten),
				FolderTotal:    uint64(uiTotal),
			}
		}
		// emitUI reports whether it sent anything. Caller holds uiMu.
		emitUI := func(force bool) bool {
			if uiTotal <= 0 {
				return false
			}
			now := time.Now()
			if !force && now.Sub(uiLastEmit) < 250*time.Millisecond {
				return false
			}
			uiLastEmit = now
			progress(uiPct, restoreWrittenMessage(uiWritten, uiTotal, uiChunksDone, uiChunksTotal))
			return true
		}

		err = withSnapshotReader(opts, archiveName, "Restore", archiveIncludes, func(done, total int, bytesDone, bytesTotal int64) {
			if total == 0 {
				return
			}
			uiMu.Lock()
			uiTotal = bytesTotal
			uiFetched = bytesDone
			uiChunksDone, uiChunksTotal = done, total
			emitUI(false)
			st := statsNow()
			uiMu.Unlock()
			if opts.OnStats != nil {
				opts.OnStats(st)
			}
		}, nil, func(reader *pbscommon.PXARReader) error {
			stage("transferring", archiveDetail)
			reader.SetHashFiles(opts.VerifyAfterRestore)
			if opts.LinkGuard != nil {
				reader.SetLinkGuard(opts.LinkGuard)
			}
			if opts.PlaceGuard != nil {
				reader.SetPlaceGuard(opts.PlaceGuard)
			}
			reader.SetRestoreOwnership(opts.restoreOwners())
			if opts.OwnerMap != nil && opts.restoreOwners() {
				reader.SetOwnerMap(opts.OwnerMap)
				writeBackupLog(fmt.Sprintf("Owners of %s: %s", archiveName, opts.OwnerMap))
			}
			reader.SetRestoreTimes(!opts.KeepNewTimes)
			// The details the archive records itself (Linux extended
			// attributes, POSIX ACLs, file capabilities, file attributes such
			// as immutable, quota project id), with the permissions option.
			reader.SetRestoreDetails(opts.entryMetaOptions())
			if fm := reader.PlaceholderFileMode(metaByArchive[archiveName]); fm != 0 {
				reader.SetFixedPermissions(fm)
				writeBackupLog(fmt.Sprintf("%s records no real permissions or owners (made on Windows, or by a client before 2.0): files restored as %04o, folders as created, owned by the restoring account", archiveName, fm))
			}
			if m := metaByArchive[archiveName]; m != nil && m.OS == "windows" {
				reader.SetMadeOnWindows(true)
			}
			if !reader.UnixPermsWanted(metaByArchive[archiveName]) {
				unixPerms = false
			}
			if combinedACLMeta != nil {
				// Windows links are made again as the kind they were (file or
				// folder symbolic link, junction) with their exact names.
				reader.SetLinkInfo(linkInfoFor(combinedACLMeta.Archives[archiveBaseOf(archiveName)]))
				// Sparse files are marked sparse as they are written, and a raw
				// EFS export is recreated as the encrypted file (or saved as
				// <name>.efs when it cannot be).
				reader.SetFileMetaInfo(pbscommon.FileMetaInfoFor(combinedACLMeta.Archives[archiveBaseOf(archiveName)]))
				// On a Synology volume with ACLs an entry that was in ACL mode
				// gets no mode, which would take it out of ACL mode.
				reader.SetSynoACL(combinedACLMeta.Archives[archiveBaseOf(archiveName)])
				// A case-sensitive folder is made so before anything goes in it.
				// It is the folder's structure, so it comes back whatever the
				// choice on attributes and permissions.
				reader.SetDirInit(pbscommon.DirInitFor(combinedACLMeta.Archives[archiveBaseOf(archiveName)]))
			}
			if opts.OnFile != nil {
				reader.SetFileCallback(opts.OnFile)
			}
			// A name Windows refuses is changed so that Windows takes it,
			// and each change is logged.
			reader.SetNameChangeCallback(func(archivePath, path string) {
				writeBackupLog(pbscommon.NameChangeLine(archivePath, path))
				if opts.OnNameChange != nil {
					opts.OnNameChange(archivePath, path)
				}
			})
			reader.SetProgressCallback(func(doneBytes int64) {
				uiMu.Lock()
				defer uiMu.Unlock()
				if doneBytes <= uiWritten { // parallel workers can report out of order
					return
				}
				uiWritten = doneBytes
				if uiTotal > 0 {
					uiPct = 0.05 + extractSpan*plan.fraction(i, ratio(doneBytes, uiTotal))
				}
				// Writing goes on after the last chunk is fetched, so this
				// folder's written figure is sent from here too.
				if emitUI(false) && opts.OnStats != nil {
					opts.OnStats(statsNow())
				}
			})
			// The backup's own details file is not one of the user's files.
			archiveRewriter = pbscommon.SkipBackupMeta(archiveRewriter)
			// Only some kinds may replace what is there (the Restore page's
			// finer overwrite choice): the others are left out where
			// something already exists.
			if opts.Choices != nil {
				rw, rerr := opts.Choices.OverwriteRewriter(reader, archiveIncludes, archiveRewriter)
				if rerr != nil {
					return fmt.Errorf("listing %s: %w", archiveName, rerr)
				}
				archiveRewriter = rw
			}
			var eerr error
			if opts.ParallelExtraction {
				extractedHere, eerr = reader.ExtractListParallel(archiveRewriter, archiveIncludes, opts.Overwrite, parallelExtractWorkers)
			} else {
				extractedHere, eerr = reader.ExtractList(archiveRewriter, archiveIncludes, opts.Overwrite)
			}
			if extractedHere != nil {
				extractedLists = append(extractedLists, extractedHere)
				if extractedHere.OnDisk() {
					writeBackupLog(fmt.Sprintf("List of the %d restored entries of %s kept in a temporary file, not in memory", extractedHere.Len(), archiveName))
				}
			}
			if eerr != nil {
				writeBackupLog(fmt.Sprintf("PXAR extraction failed for %s: %v", archiveName, eerr))
				return fmt.Errorf("failed to extract archive %s: %v", archiveName, eerr)
			}
			// Every file of this archive is written: the chunks its readers
			// hold, and their read-ahead, are not needed by the passes that
			// follow (as in salvanza-cli restore).
			reader.DropCache()
			keptThere = reader.KeptThere()
			synoActive = reader.SynoActive()
			// Extraction returned, so this archive's last file is on disk.
			uiMu.Lock()
			uiPct = 0.05 + extractSpan*plan.fraction(i, 1)
			uiWritten = uiTotal
			uiFetched = uiTotal
			emitUI(true)
			if opts.OnStats != nil && uiTotal > 0 {
				opts.OnStats(statsNow())
			}
			uiMu.Unlock()
			return nil
		})
		if err != nil {
			return err
		}

		// NTFS ACLs/DOS attributes are re-applied after every archive's files
		// are on disk (see the ACL phase below the loop), so the bar's last
		// stretch can show real ACL progress. archiveName carries PBS's
		// manifest filename suffix (".pxar.didx"); the combined blob keys its
		// Archives map by the bare archive base name (see archiveBaseName /
		// where combinedACLs.Archives is populated in backup_inline.go).
		var efsMeta *BackupFileMeta
		if combinedACLMeta != nil {
			bareArchive := archiveBaseOf(archiveName)
			if archiveMeta, ok := combinedACLMeta.Archives[bareArchive]; ok && archiveMeta != nil {
				switch detailsPassFor(opts.RestoreACLs, restoreCreated, synoActive) {
				case detailsAll:
					aclJobs = append(aclJobs, aclJob{name: archiveName, meta: archiveMeta, files: extractedHere})
				case detailsSynoOnly:
					synoJobs = append(synoJobs, aclJob{name: archiveName, meta: archiveMeta, files: extractedHere})
				}
				efsMeta = archiveMeta
			}
		}
		lastTimes = append(lastTimes, aclJob{name: archiveName, meta: efsMeta, files: extractedHere})
		// What became of encrypted (EFS) files, for the log and the result.
		efsSummary, efsErr := pbscommon.SummarizeEFSOf(extractedHere, efsMeta)
		if efsErr != nil {
			return efsErr
		}
		for _, l := range efsSummary.Lines {
			writeBackupLog(l)
		}

		// v2-H-09's match check (below the loop) must use the SAME rewriter an
		// archive was actually extracted with, against this archive's own
		// STRIPPED includes (archiveIncludes) — not the raw, wrapper-prefixed
		// includesToCheck, which would double the wrapper (archiveRewriter
		// already re-adds it) and never match anything real. This loop can
		// hand different archives different (wrapped) rewriters and different
		// stripped includes, so the check has to happen per-archive, right
		// here, against archiveRewriter + archiveIncludes + extractedHere.
		if !anyIncludesMatched {
			if anyIncludesMatched, err = selectionMatched(archiveIncludes, whereTo, keptThere, extractedHere); err != nil {
				return err
			}
		}

		if mode != RestoreModeOriginal {
			logLinksKeptTargets(extractedHere)
		}
		extracted = append(extracted, extractedHere)
	}

	dirsFinished = true
	errorSkipCount, verifyFailures, err := finishExtraction(opts, extracted, extractEnd, progress, stage)
	if err != nil {
		return err
	}

	// A Unix backup restored on Windows: its owners and modes, which Windows
	// cannot hold, kept in a script that puts them back on Unix.
	if runtime.GOOS == "windows" && unixPerms && opts.Mode != RestoreModeOriginal && opts.DestPath != "" {
		if p, err := pbscommon.WriteUnixPermsScriptOf(opts.DestPath, opts.BackupID+" "+opts.SnapshotTime.UTC().Format(time.RFC3339), extracted); err != nil {
			writeBackupLog("Unix owners and permissions not kept: " + err.Error())
		} else if p != "" {
			writeBackupLog("Unix owners and permissions, which Windows cannot hold, are kept in " + p + ": run it as root after copying the folder to a Unix system")
		}
	}

	// detailsRefused counts the entries the place guard refused in the details
	// passes: the restore then completes with warnings (RestoreWarnings).
	detailsRefused := 0
	// Best-effort per file: an apply failure is logged, never fails the
	// restore, since the file's content is already safely on disk.
	if len(aclJobs) > 0 {
		// The list keeps where each file and its entry are rather than a copy
		// of both, which for millions of files took more memory than the
		// details themselves.
		var items pbscommon.FileMetaList
		for _, j := range aclJobs {
			if err := items.AddFiles(j.meta, j.files); err != nil {
				return err
			}
		}
		if items.Len() > 0 {
			label := "Restoring ACLs and attributes"
			if opts.RestoreACLs {
				stage("acls", "")
			} else {
				stage("created", "")
				label = "Restoring creation times"
			}
			lastEmit := time.Time{}
			// The one apply every restore uses (pbscommon.ApplyFileMetaList):
			// streams, creation time and attributes first, the permissions in a
			// second pass, because a folder's permissions reach what inherits
			// from it at once and may take away the right to write the rest.
			applyOpts := opts.fileMetaApplyOptions(restoreCreated)
			applyOpts.Ctx = opts.Ctx
			applyOpts.Log = writeBackupLog
			applyOpts.Progress = func(pass, passes, n, total int) {
				if time.Since(lastEmit) < 250*time.Millisecond {
					return
				}
				lastEmit = time.Now()
				done := float64(pass*total+n+1) / float64(passes*total)
				progress(0.95+0.05*done, fmt.Sprintf("%s: %d of %d files", label, n+1, total))
			}
			res, aerr := pbscommon.ApplyFileMetaList(&items, applyOpts)
			if aerr != nil {
				return aerr
			}
			detailsRefused += res.Refused
		}
	}
	if len(synoJobs) > 0 {
		var items pbscommon.FileMetaList
		for _, j := range synoJobs {
			if err := items.AddFiles(j.meta, j.files); err != nil {
				return err
			}
		}
		synoOpts := opts.fileMetaApplyOptions(false)
		synoOpts.Ctx = opts.Ctx
		synoOpts.Log = writeBackupLog
		res, err := pbscommon.ApplySynoList(&items, synoOpts)
		if err != nil {
			return err
		}
		detailsRefused += res.Refused
	}

	// File attributes such as immutable and append-only last: nothing can
	// change those files and folders afterwards.
	flagNotes, err := pbscommon.ApplyEntryFlagsOf(extracted)
	if err != nil {
		return err
	}
	logMetaNotes("File attributes", flagNotes)

	// The folders' times really last (Windows): a short name, object ID or
	// stream given to something inside a folder, or its own permissions, would
	// change them again.
	if runtime.GOOS == "windows" {
		timeOpts := opts.fileMetaApplyOptions(restoreCreated)
		tApplied, tFailed := 0, 0
		for _, j := range lastTimes {
			a, f, terr := pbscommon.ApplyFolderTimesLastOf(j.files, j.meta, timeOpts)
			if terr != nil {
				return terr
			}
			tApplied += a
			tFailed += f
		}
		if tApplied+tFailed > 0 {
			writeBackupLog(fmt.Sprintf("Folder times, last pass: applied %d, failed %d", tApplied, tFailed))
		}
	}

	progress(1.0, "Restore completed")

	// v2-H-09: a selective restore is a success only if at least one REQUESTED path
	// (the include itself or a descendant) was actually present in the snapshot.
	// Ancestor directories are auto-created for context and must NOT count, otherwise
	// a stale/mis-cased leaf under existing folders would falsely report success with
	// the file never materialized. anyIncludesMatched was computed inside the
	// per-archive loop above, against each archive's OWN (possibly wrapped)
	// rewriter and its own extracted results — using the single unwrapped
	// `rewriter` here instead was the bug that made a genuinely successful
	// alternate_abs restore report "matched no files" (the wrapper folder name
	// sits between dest and the archive path, so the unwrapped want-path was
	// never a prefix of the real, wrapped, extracted path).
	if len(refusedFolders) > 0 {
		return fmt.Errorf("restore completed, but not into %d folder(s): %s", len(refusedFolders), strings.Join(refusedFolders, "; "))
	}
	if len(includesToCheck) > 0 && !anyIncludesMatched {
		return fmt.Errorf("restore matched no files for the requested path(s): %s",
			strings.Join(opts.IncludePaths, ", "))
	}
	// Only genuine failures fail the restore. Files left in place because
	// overwrite was disabled are the requested behaviour, not an error.
	if errorSkipCount > 0 {
		return fmt.Errorf("restore completed with %d failed files (see logs)", errorSkipCount)
	}
	if len(verifyFailures) > 0 {
		return fmt.Errorf("restore finished but %d restored file(s) failed verification against the snapshot (see logs)", len(verifyFailures))
	}
	if detailsRefused > 0 {
		return &RestoreWarnings{DetailsRefused: detailsRefused}
	}
	return nil
}

// logMetaNotes writes to the job log what a restore could not apply of the
// details recorded in the archive (extended attributes, ACLs, file
// attributes...), the first 50 lines and a count. These never fail a restore.
func logMetaNotes(what string, notes []string) {
	for i, n := range notes {
		if i >= 50 {
			writeBackupLog(fmt.Sprintf("%s not restored: ... and %d more", what, len(notes)-i))
			break
		}
		writeBackupLog(fmt.Sprintf("%s not restored: %s", what, n))
	}
}

// finishExtraction runs what every restore does once its files are on disk,
// whatever they came from (a pxar archive or a disk image): OnExtracted, the
// counts and OnSummary, folder times (and owners on a Linux root restore),
// and the optional verify pass, which fills the bar from extractEnd to 0.95.
// It returns how many files failed (not counting deliberate skips) and the
// files that failed verification.
func finishExtraction(opts RestoreOptions, extracted pbscommon.RestoredFiles, extractEnd float64,
	progress func(float64, string), stage func(string, string)) (errorSkipCount int, verifyFailures []string, err error) {
	// The passes below ask the place guard about each folder and file right
	// before they change it (a list the reader made has it already).
	guard := opts.PlaceGuard
	if opts.NoLinksInPlace {
		guard = noLinksInPlaceGuard(extracted, guard)
	}
	extracted = pbscommon.WithPlaceGuard(extracted, guard)
	if opts.OnExtracted != nil {
		// Undelete and Roll back keep the list of what they restored (a
		// selection, so a short one): a copy of it, read from disk if need be.
		var all []pbscommon.PXARExtractedFile
		if err := extracted.Each(func(_ int, f *pbscommon.PXARExtractedFile) bool {
			all = append(all, *f)
			return true
		}); err != nil {
			return 0, nil, err
		}
		opts.OnExtracted(all)
	}

	successCount := 0
	skipCount := 0 // deliberate skips (e.g. already exists with overwrite off)
	dirCount := 0
	var bytesRestored int64
	dbg := debugOn()
	if err := extracted.Each(func(_ int, f *pbscommon.PXARExtractedFile) bool {
		if dbg {
			writeDebugEntry(opts.Ctx, f.DebugLine())
		}
		if f.Skipped {
			if f.Expected || opts.ExpectedSkip != nil && opts.ExpectedSkip(f.SkipReason()) {
				skipCount++
				writeBackupLog(fmt.Sprintf("SKIPPED (expected): %s - %s", f.Path, f.SkipReason()))
			} else {
				errorSkipCount++
				writeBackupLog(fmt.Sprintf("SKIPPED (error): %s - %s", f.Path, f.SkipReason()))
			}
		} else if f.IsDir {
			dirCount++
		} else {
			successCount++
			bytesRestored += int64(f.Size)
		}
		return true
	}); err != nil {
		return errorSkipCount, nil, err
	}
	if opts.OnSummary != nil {
		opts.OnSummary(successCount, dirCount, bytesRestored)
	}

	writeBackupLog(fmt.Sprintf("Extraction complete: %d files, %d dirs, %d skipped (expected), %d failed",
		successCount, dirCount, skipCount, errorSkipCount))
	progress(extractEnd, fmt.Sprintf("Extracted %d files", successCount))
	fileNotes, err := pbscommon.MetaNotesOf(extracted)
	if err != nil {
		return errorSkipCount, nil, err
	}
	logMetaNotes("File details", fileNotes)

	if dirCount > 0 {
		if opts.KeepNewTimes {
			writeBackupLog("Folder timestamps: not restored (option off)")
		} else {
			stage("dirtimes", "")
			dApplied, dFailed, derr := applyDirectoryTimesOf(extracted,
				func() bool { return opts.Ctx != nil && opts.Ctx.Err() != nil },
				func(done, total int) {
					progress(extractEnd, fmt.Sprintf("Setting folder timestamps: %d of %d", done, total))
				})
			if derr != nil {
				return errorSkipCount, nil, derr
			}
			writeBackupLog(fmt.Sprintf("Folder timestamps: applied %d, failed %d", dApplied, dFailed))
		}
		// Folder modes (and owners for a root restore), now that their
		// contents are written, with the folders' recorded extended
		// attributes and ACLs.
		dirNotes, derr := pbscommon.FinishDirsOf(extracted, opts.restoreOwners())
		if derr != nil {
			return errorSkipCount, nil, derr
		}
		logMetaNotes("Folder details", dirNotes)
		if opts.Ctx != nil && opts.Ctx.Err() != nil {
			return errorSkipCount, nil, fmt.Errorf("restore cancelled while setting folder timestamps")
		}
	}
	if opts.Choices != nil && opts.Choices.IgnorePermissions {
		// No recorded permission bits: what was written gets the mode a new
		// file or folder gets here (the umask), as salvanza-cli restore.
		if err := pbscommon.DefaultModesOf(extracted); err != nil {
			return errorSkipCount, nil, err
		}
		writeBackupLog("Permissions: not restored (option off), new files and folders have the default mode")
	}

	if opts.VerifyAfterRestore {
		stage("verifying", "")
		var vMu sync.Mutex
		var vLast time.Time
		vrep, verr := verifyRestored(opts.Ctx, extracted, func(done, total int, path string) {
			if opts.OnFile != nil {
				opts.OnFile(path)
			}
			vMu.Lock()
			defer vMu.Unlock()
			if total > 0 && time.Since(vLast) >= 250*time.Millisecond {
				vLast = time.Now()
				progress(extractEnd+(0.95-extractEnd)*float64(done)/float64(total),
					fmt.Sprintf("Verifying restored files: %d of %d", done, total))
			}
		})
		if verr != nil {
			return errorSkipCount, nil, verr
		}
		verified, fails := vrep.Verified, vrep.Failures
		if n := vrep.Note(); n != "" {
			writeBackupLog(n)
		}
		for i, f := range fails {
			if i >= 200 {
				writeBackupLog(fmt.Sprintf("VERIFY FAILED: ... and %d more", len(fails)-i))
				break
			}
			writeBackupLog("VERIFY FAILED: " + f)
		}
		writeBackupLog(fmt.Sprintf("Verification complete: %d files match the snapshot, %d do not", verified, len(fails)))
		verifyFailures = fails
		if opts.OnVerifySummary != nil {
			opts.OnVerifySummary(verified, fails)
		}
		progress(0.95, fmt.Sprintf("Verified %d files", verified))
	}

	return errorSkipCount, verifyFailures, nil
}

// restoreWrittenMessage is the progress shown under the bar while a folder's
// files are written: two lines, the bytes written and the chunks downloaded,
// the figures first so a narrow window still shows them. The archive's name
// (a .didx file) means nothing to most people and is left out. The sizes are
// decimal only, to keep the line short: the card's Downloaded row above has
// both units.
func restoreWrittenMessage(written, total int64, chunksDone, chunksTotal int) string {
	return fmt.Sprintf("%s of %s written\n%s of %s chunks downloaded",
		decimalByteSize(written), decimalByteSize(total), groupThousands(chunksDone), groupThousands(chunksTotal))
}

// decimalByteSize is formatByteSize without the binary figure in brackets.
func decimalByteSize(n int64) string {
	if n < 0 {
		n = 0
	}
	s, _, _ := strings.Cut(formatByteSize(uint64(n)), " (")
	return s
}
