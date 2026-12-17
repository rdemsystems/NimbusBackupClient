package main

import (
	"fmt"
	"time"

	"pbscommon"
)

// CheckRestoreACLs says whether a snapshot's ACLs name accounts this
// computer does not have (pbscommon.CheckACLAccounts, the same check as
// salvanza-cli's warning and the text window's question). The Restore page
// calls it when a snapshot is picked: from another system it starts with
// Restore ACLs unticked and asks. Any failure gives "same system", so ACLs
// stay on, as before.
func (a *App) CheckRestoreACLs(pbsID, backupID string, snapshotUnix int64) (*pbscommon.ACLAccountCheck, error) {
	writeDebugLog(fmt.Sprintf("CheckRestoreACLs(pbs=%s, backupID=%s, unix=%d)", pbsID, backupID, snapshotUnix))
	cfg, err := a.resolveRestorePBS(pbsID)
	if err != nil {
		return &pbscommon.ACLAccountCheck{}, nil
	}
	opts := RestoreOptions{
		BaseURL: cfg.BaseURL, AuthID: cfg.AuthID, Secret: cfg.Secret, Ticket: cfg.Ticket, CSRFToken: cfg.CSRFToken,
		Datastore: cfg.Datastore, Namespace: cfg.Namespace, CertFingerprint: cfg.CertFingerprint,
		BackupID: backupID, SnapshotTime: time.Unix(snapshotUnix, 0), Crypt: cfg.Crypt,
	}
	fillSnapshotKind(&opts)
	client := &pbscommon.PBSClient{
		BaseURL: opts.BaseURL, CertFingerPrint: opts.CertFingerprint,
		AuthID: opts.AuthID, Secret: opts.Secret, Ticket: opts.Ticket, CSRFToken: opts.CSRFToken,
		Datastore: opts.Datastore, Namespace: opts.Namespace, Insecure: opts.CertFingerprint != "",
		Crypt:    opts.Crypt,
		Manifest: pbscommon.BackupManifest{BackupID: opts.BackupID, BackupTime: opts.SnapshotTime.Unix()},
		Trace:    debugTrace(opts.Ctx), // debug logging: into the backup log
	}
	client.Connect(true, opts.backupType())
	defer client.Close()
	// The check reads the accounts and the computer, not the files: no entry
	// is kept.
	meta, _ := downloadCombinedBackupFileMeta(client, pbscommon.FileMetaSelection{})
	c := pbscommon.CheckACLAccounts(meta)
	if c.Different {
		writeBackupLog(fmt.Sprintf("Restore: %s (%d accounts not found here)", c.Reason, c.UnknownCount))
	}
	return &c, nil
}
