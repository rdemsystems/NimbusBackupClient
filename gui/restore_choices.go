package main

// The Restore page's finer options: the same choices as salvanza-cli restore
// (pbscommon.RestoreChoices), the check of the key against the snapshot, and
// ticking files by pattern. One code path with the command line and the text
// window: pbscommon/restore_finish.go and restore_patterns.go.

import (
	"fmt"
	"strings"
	"time"

	"pbscommon"
)

// RestoreRequest is one restore from the Restore page with its options.
type RestoreRequest struct {
	PBSID          string   `json:"pbs_id"`
	BackupID       string   `json:"backup_id"`
	SnapshotID     string   `json:"snapshot_id"`
	DestPath       string   `json:"dest_path"`
	Mode           string   `json:"mode"`
	IncludePaths   []string `json:"include_paths"`
	AllowCrossHost bool     `json:"allow_cross_host"`
	Verify         bool     `json:"verify"`
	// Choices: what is put back and what may replace what is there.
	Choices pbscommon.RestoreChoices `json:"choices"`
	// Owners: the restore screen's owner fields (restore_owner.go), sent
	// with the request so they belong to this restore alone. Nil: those set
	// with SetRestoreOwnerMap, for the app's older way; never on the web.
	Owners *RestoreOwners `json:"owners,omitempty"`
}

// RestoreOwners is the owner fields of the restore screen: owner ("user",
// "user:group" or ":group") and uid and gid maps ("FROM:TO", several
// separated by commas). All empty restores the recorded owners.
type RestoreOwners struct {
	Owner   string `json:"owner"`
	MapUIDs string `json:"map_uids"`
	MapGIDs string `json:"map_gids"`
}

// restoreChoicesInto puts choices on opts and sets the older switches to
// match, so every part of the restore that reads them (the side-car fetch,
// a disk image's files, the stage names) does what the choices say.
// Nil leaves opts as it is.
func restoreChoicesInto(opts *RestoreOptions, choices *pbscommon.RestoreChoices) {
	if choices == nil {
		return
	}
	c := *choices
	opts.Choices = &c
	// RestoreACLs also fetches the side-car: wanted for any detail in it.
	opts.RestoreACLs = !c.IgnoreACLs || !c.IgnoreXattrs || !c.IgnorePermissions
	opts.SkipStreams = c.IgnoreXattrs
	opts.KeepNewTimes = c.NoTimes
	opts.Overwrite = c.Overwrite.Any()
}

// restoreOwners reports whether owners are put back: a root restore on
// Unix, unless the choices leave them out.
func (o RestoreOptions) restoreOwners() bool {
	if o.Choices != nil {
		return o.Choices.Owners()
	}
	return restoreOwnershipEnabled()
}

// entryMetaOptions is which of the archive's own records extraction applies.
// Without choices it follows the permissions switch as it always has.
func (o RestoreOptions) entryMetaOptions() pbscommon.EntryMetaOptions {
	if o.Choices != nil {
		return o.Choices.EntryMeta()
	}
	return pbscommon.EntryMetaOptions{Xattrs: o.RestoreACLs, Attributes: o.RestoreACLs}
}

// fileMetaApplyOptions is which of the side-car's details are put back.
// created says whether this system puts creation times back.
func (o RestoreOptions) fileMetaApplyOptions(created bool) pbscommon.FileMetaApplyOptions {
	if o.Choices != nil {
		m := o.Choices.MetaApply()
		m.Created = created && !o.Choices.NoTimes
		return m
	}
	return pbscommon.FileMetaApplyOptions{
		ACLs: o.RestoreACLs, Xattrs: o.RestoreACLs, Attrs: o.RestoreACLs,
		Streams: !o.SkipStreams, Created: created, KeepNewTimes: o.KeepNewTimes,
	}
}

// checkRestoreKey refuses, for an encrypted or signed snapshot, a key that
// is not the one it was made with, and a signed manifest whose signature
// does not match (as salvanza-cli restore and the official client). A
// snapshot read without a key is not checked.
func checkRestoreKey(opts RestoreOptions) error {
	if opts.Crypt == nil {
		return nil
	}
	c := &pbscommon.PBSClient{
		BaseURL: opts.BaseURL, CertFingerPrint: opts.CertFingerprint,
		AuthID: opts.AuthID, Secret: opts.Secret, Ticket: opts.Ticket, CSRFToken: opts.CSRFToken,
		Datastore: opts.Datastore, Namespace: opts.Namespace, Insecure: opts.CertFingerprint != "",
		Crypt:    opts.Crypt,
		Manifest: pbscommon.BackupManifest{BackupID: opts.BackupID, BackupTime: opts.SnapshotTime.Unix()},
		Trace:    debugTrace(opts.Ctx), // debug logging: into the backup log
	}
	c.Connect(true, opts.backupType())
	defer c.Close()
	if err := pbscommon.CheckSnapshotKey(c); err != nil {
		writeBackupLog(fmt.Sprintf("Restore refused: %v", err))
		return err
	}
	return nil
}

// SelectSnapshotByPatterns returns the paths of the open snapshot's tree that
// restore patterns pick (gitignore style, as salvanza-cli restore -pattern
// and the official client's --pattern: *.conf anywhere, etc/hosts from a
// folder's root, var/log/**, cache/ for folders only, !x to leave out
// again). Each top folder of the tree (one backed-up folder) is matched from
// its own root. The Restore page ticks what comes back.
func (a *App) SelectSnapshotByPatterns(pbsID, backupID string, snapshotUnix int64, patterns []string) ([]string, error) {
	var pats []string
	for _, p := range patterns {
		if p = strings.TrimSpace(p); p != "" {
			pats = append(pats, p)
		}
	}
	if len(pats) == 0 {
		return nil, fmt.Errorf("type at least one pattern")
	}
	opts, err := a.snapshotOpts(pbsID, backupID, snapshotUnix)
	if err != nil {
		return nil, err
	}
	idx, err := snapshotIndexFor(opts, false)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	out := pbscommon.SelectInArchives(idx.eachEntry, pats)
	writeDebugLog(fmt.Sprintf("SelectSnapshotByPatterns(%s@%d, %d patterns): %d paths in %v", backupID, snapshotUnix, len(pats), len(out), time.Since(start).Round(time.Millisecond)))
	if out == nil {
		out = []string{}
	}
	return out, nil
}

// eachEntry hands every entry of the index to add, each folder followed by
// what is in it (pbscommon.SelectInArchives). The index already holds them
// all: a list of them for the selection took gigabytes more (issue #180).
func (idx *snapshotTreeIndex) eachEntry(add func(path string, isDir bool)) {
	var walk func(dir string)
	walk = func(dir string) {
		kids := idx.children[dir]
		for i := range kids {
			add(kids[i].Path, kids[i].IsDir)
			if kids[i].IsDir {
				walk(kids[i].Path)
			}
		}
	}
	walk("")
}
