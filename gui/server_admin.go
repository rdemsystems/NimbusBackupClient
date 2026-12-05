package main

// Server management (the Manage page): what salvanza-cli's snapshot, group,
// prune, garbage-collect, change-owner, namespace, status and task commands
// do, for a configured PBS server, through the same calls in pbscommon
// (datastore_admin.go). Every method takes the server (pbsID, "" for the
// default one) and, where it matters, the namespace to work in (ns, "" for
// the datastore's root), so the page can browse namespaces other than the
// server's own.

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"pbscommon"
)

// adminClient is a client for the server's datastore in namespace ns, with
// the login resolvePBS gives (a fresh ticket for a username login, or the
// token; from the service when it holds the settings). The key is not
// loaded: only a call that reads or writes encrypted data needs it.
func (a *App) adminClient(pbsID, ns string) (*pbscommon.PBSClient, *Config, error) {
	cfg, err := a.resolvePBS(pbsID)
	if err != nil {
		return nil, nil, err
	}
	return adminClientFor(cfg, ns), cfg, nil
}

func adminClientFor(cfg *Config, ns string) *pbscommon.PBSClient {
	return &pbscommon.PBSClient{
		BaseURL: cfg.BaseURL, CertFingerPrint: cfg.CertFingerprint, AuthID: cfg.AuthID, Secret: cfg.Secret,
		Ticket: cfg.Ticket, CSRFToken: cfg.CSRFToken, Datastore: cfg.Datastore, Namespace: strings.Trim(ns, "/"),
		Insecure: cfg.CertFingerprint != "",
	}
}

// loginOf is who the login is, as PBS names a group's owner.
func loginOf(cfg *Config) string {
	if cfg.AuthID != "" {
		return cfg.AuthID
	}
	return cfg.Username
}

// AdminOverviewInfo is what the Manage page shows first for a server.
type AdminOverviewInfo struct {
	Datastore string `json:"datastore"`
	// Namespace is the server's own namespace (where its backups go).
	Namespace string `json:"namespace"`
	// Login is the user or API token the server is used with.
	Login string `json:"login"`
	// Namespaces are all the datastore's namespaces, the root ("") first.
	// NamespacesError says why they could not be listed (an older PBS).
	Namespaces      []pbscommon.NamespaceInfo `json:"namespaces"`
	NamespacesError string                    `json:"namespacesError,omitempty"`
}

// AdminOverview reads the server's namespaces.
func (a *App) AdminOverview(pbsID string) (*AdminOverviewInfo, error) {
	c, cfg, err := a.adminClient(pbsID, "")
	if err != nil {
		return nil, err
	}
	out := &AdminOverviewInfo{Datastore: cfg.Datastore, Namespace: cfg.Namespace, Login: loginOf(cfg)}
	list, err := c.ListNamespaces("", -1)
	if err != nil {
		out.NamespacesError = err.Error()
		out.Namespaces = []pbscommon.NamespaceInfo{{NS: ""}}
		if cfg.Namespace != "" {
			out.Namespaces = append(out.Namespaces, pbscommon.NamespaceInfo{NS: cfg.Namespace})
		}
		return out, nil
	}
	out.Namespaces = sortNamespaces(list)
	return out, nil
}

// sortNamespaces puts the root first and the rest in name order, so a
// namespace follows its parent.
func sortNamespaces(list []pbscommon.NamespaceInfo) []pbscommon.NamespaceInfo {
	out := make([]pbscommon.NamespaceInfo, 0, len(list)+1)
	root := false
	for _, n := range list {
		if n.NS == "" {
			root = true
		}
	}
	if !root {
		out = append(out, pbscommon.NamespaceInfo{NS: ""})
	}
	out = append(out, list...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].NS < out[j-1].NS; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// AdminRightsInfo is what the login may do in a namespace, as the Manage page
// enables its buttons. Each Can* that depends on a group's owner is decided
// per group by the page (Owner rules in pbscommon); the plain flags are the
// privileges PBS reports. Known is false when PBS could not say (the page
// then leaves everything on and the server decides).
type AdminRightsInfo struct {
	Known    bool   `json:"known"`
	Login    string `json:"login"`
	Modify   bool   `json:"modify"`
	Prune    bool   `json:"prune"`
	Backup   bool   `json:"backup"`
	Read     bool   `json:"read"`
	Audit    bool   `json:"audit"`
	Error    string `json:"error,omitempty"`
	ParentOK bool   `json:"parentModify"` // Datastore.Modify on the parent: the namespace may be removed
}

// AdminRights reads the login's privileges in namespace ns and on its parent.
func (a *App) AdminRights(pbsID, ns string) (*AdminRightsInfo, error) {
	c, cfg, err := a.adminClient(pbsID, ns)
	if err != nil {
		return nil, err
	}
	return adminRights(c, loginOf(cfg), ns), nil
}

func adminRights(c *pbscommon.PBSClient, login, ns string) *AdminRightsInfo {
	out := &AdminRightsInfo{Login: login}
	r, err := c.DatastoreRights(ns)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	out.Known = true
	out.Modify, out.Prune, out.Backup = r["Datastore.Modify"], r["Datastore.Prune"], r["Datastore.Backup"]
	out.Read, out.Audit = r["Datastore.Read"], r["Datastore.Audit"]
	parent := ""
	if i := strings.LastIndex(strings.Trim(ns, "/"), "/"); i >= 0 {
		parent = strings.Trim(ns, "/")[:i]
	}
	if pr, err := c.DatastoreRights(parent); err == nil {
		out.ParentOK = pr.CanModify()
	}
	return out
}

// AdminListGroups lists the backup groups of namespace ns.
func (a *App) AdminListGroups(pbsID, ns string) ([]pbscommon.DatastoreGroup, error) {
	c, _, err := a.adminClient(pbsID, ns)
	if err != nil {
		return nil, err
	}
	list, err := c.ListDatastoreGroups()
	if list == nil {
		list = []pbscommon.DatastoreGroup{}
	}
	return list, err
}

// AdminListSnapshots lists the snapshots of one group, newest first.
func (a *App) AdminListSnapshots(pbsID, ns, backupType, backupID string) ([]pbscommon.DatastoreSnapshot, error) {
	c, _, err := a.adminClient(pbsID, ns)
	if err != nil {
		return nil, err
	}
	list, err := c.ListDatastoreSnapshots(&pbscommon.SnapshotRef{Type: backupType, ID: backupID})
	if err != nil {
		return nil, err
	}
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j].BackupTime > list[j-1].BackupTime; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
	if list == nil {
		list = []pbscommon.DatastoreSnapshot{}
	}
	return list, nil
}

func snapRef(backupType, backupID string, t int64) pbscommon.SnapshotRef {
	return pbscommon.SnapshotRef{Type: backupType, ID: backupID, Time: t}
}

// AdminSnapshotFiles lists a snapshot's files (archives and blobs, with
// sizes and crypt mode).
func (a *App) AdminSnapshotFiles(pbsID, ns, backupType, backupID string, t int64) ([]pbscommon.SnapshotFile, error) {
	c, _, err := a.adminClient(pbsID, ns)
	if err != nil {
		return nil, err
	}
	return c.SnapshotFiles(snapRef(backupType, backupID, t))
}

// AdminGetNotes returns a snapshot's notes.
func (a *App) AdminGetNotes(pbsID, ns, backupType, backupID string, t int64) (string, error) {
	c, _, err := a.adminClient(pbsID, ns)
	if err != nil {
		return "", err
	}
	return c.SnapshotNotes(snapRef(backupType, backupID, t))
}

// AdminSetNotes replaces a snapshot's notes (the first line is its comment).
func (a *App) AdminSetNotes(pbsID, ns, backupType, backupID string, t int64, notes string) error {
	c, _, err := a.adminClient(pbsID, ns)
	if err != nil {
		return err
	}
	writeDebugLog(fmt.Sprintf("Manage: notes of %s set", snapRef(backupType, backupID, t)))
	return c.SetSnapshotNotes(snapRef(backupType, backupID, t), notes)
}

// AdminSetProtected protects a snapshot, or lets it be removed again.
func (a *App) AdminSetProtected(pbsID, ns, backupType, backupID string, t int64, on bool) error {
	c, _, err := a.adminClient(pbsID, ns)
	if err != nil {
		return err
	}
	writeDebugLog(fmt.Sprintf("Manage: protection of %s set to %v", snapRef(backupType, backupID, t), on))
	return c.SetSnapshotProtected(snapRef(backupType, backupID, t), on)
}

// AdminForgetSnapshot removes one snapshot (the server refuses a protected one).
func (a *App) AdminForgetSnapshot(pbsID, ns, backupType, backupID string, t int64) error {
	c, _, err := a.adminClient(pbsID, ns)
	if err != nil {
		return err
	}
	if t == 0 {
		return errors.New("no snapshot given")
	}
	writeDebugLog(fmt.Sprintf("Manage: forget %s (namespace %q)", snapRef(backupType, backupID, t), ns))
	return c.ForgetSnapshot(snapRef(backupType, backupID, t))
}

// AdminForgetGroup removes a group with all its snapshots; the server keeps
// protected ones (and then the group).
func (a *App) AdminForgetGroup(pbsID, ns, backupType, backupID string) error {
	c, _, err := a.adminClient(pbsID, ns)
	if err != nil {
		return err
	}
	writeDebugLog(fmt.Sprintf("Manage: forget group %s/%s (namespace %q)", backupType, backupID, ns))
	return c.ForgetGroup(snapRef(backupType, backupID, 0))
}

// AdminMoveGroup moves a group to namespace target, merging into a group of
// the same name there when merge is set. It returns the server task's ID.
func (a *App) AdminMoveGroup(pbsID, ns, backupType, backupID, target string, merge bool) (string, error) {
	c, _, err := a.adminClient(pbsID, ns)
	if err != nil {
		return "", err
	}
	writeDebugLog(fmt.Sprintf("Manage: move group %s/%s from %q to %q", backupType, backupID, ns, target))
	return c.MoveGroup(snapRef(backupType, backupID, 0), target, merge)
}

// AdminChangeOwner gives a group another owner (a user or API token).
func (a *App) AdminChangeOwner(pbsID, ns, backupType, backupID, owner string) error {
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return errors.New("give the new owner, a user (name@realm) or API token (name@realm!token)")
	}
	c, _, err := a.adminClient(pbsID, ns)
	if err != nil {
		return err
	}
	writeDebugLog(fmt.Sprintf("Manage: owner of %s/%s set to %s", backupType, backupID, owner))
	return c.ChangeGroupOwner(snapRef(backupType, backupID, 0), owner)
}

// AdminPrune prunes a group with the keep rules; with dryRun it only reports
// which snapshots would go. Every snapshot of the group is in the answer,
// kept or not, newest first.
func (a *App) AdminPrune(pbsID, ns, backupType, backupID string, keep pbscommon.KeepRules, dryRun bool) ([]pbscommon.PruneItem, error) {
	c, _, err := a.adminClient(pbsID, ns)
	if err != nil {
		return nil, err
	}
	if !dryRun {
		writeDebugLog(fmt.Sprintf("Manage: prune %s/%s (namespace %q) keep %+v", backupType, backupID, ns, keep))
	}
	list, err := c.PruneGroup(snapRef(backupType, backupID, 0), keep, dryRun)
	if err != nil {
		return nil, err
	}
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j].BackupTime > list[j-1].BackupTime; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
	if list == nil {
		list = []pbscommon.PruneItem{}
	}
	return list, nil
}

// AdminStartGC starts garbage collection of the datastore and returns the
// server task's ID.
func (a *App) AdminStartGC(pbsID string) (string, error) {
	c, _, err := a.adminClient(pbsID, "")
	if err != nil {
		return "", err
	}
	writeDebugLog("Manage: garbage collection started")
	return c.StartGarbageCollection()
}

// AdminStatus returns the datastore's size, use and free space.
func (a *App) AdminStatus(pbsID string) (pbscommon.DatastoreUsage, error) {
	c, _, err := a.adminClient(pbsID, "")
	if err != nil {
		return pbscommon.DatastoreUsage{}, err
	}
	return c.DatastoreStatus()
}

// AdminCreateNamespace creates namespace ns (its parent must exist).
func (a *App) AdminCreateNamespace(pbsID, ns string) error {
	c, _, err := a.adminClient(pbsID, "")
	if err != nil {
		return err
	}
	writeDebugLog(fmt.Sprintf("Manage: create namespace %q", ns))
	return c.CreateNamespace(ns)
}

// AdminDeleteNamespace removes namespace ns: an empty one, or with
// deleteGroups everything in it and below it (protected snapshots stay).
func (a *App) AdminDeleteNamespace(pbsID, ns string, deleteGroups bool) error {
	c, _, err := a.adminClient(pbsID, "")
	if err != nil {
		return err
	}
	writeDebugLog(fmt.Sprintf("Manage: delete namespace %q (with groups: %v)", ns, deleteGroups))
	return c.DeleteNamespace(ns, deleteGroups)
}

// AdminMoveNamespace moves namespace ns with its contents to target. It
// returns the server task's ID.
func (a *App) AdminMoveNamespace(pbsID, ns, target string, deleteSource, merge bool) (string, error) {
	c, _, err := a.adminClient(pbsID, "")
	if err != nil {
		return "", err
	}
	writeDebugLog(fmt.Sprintf("Manage: move namespace %q to %q", ns, target))
	return c.MoveNamespace(ns, target, -1, deleteSource, merge)
}

// AdminListTasks lists the login's server tasks on the datastore: the
// running ones, or with all the ended ones too (the newest 200).
func (a *App) AdminListTasks(pbsID string, all bool) ([]pbscommon.ServerTask, error) {
	c, cfg, err := a.adminClient(pbsID, "")
	if err != nil {
		return nil, err
	}
	list, err := c.ListTasks(all, 200, loginOf(cfg))
	if list == nil {
		list = []pbscommon.ServerTask{}
	}
	return list, err
}

// AdminTaskLogPart is a part of a task's log and the task's state.
type AdminTaskLogPart struct {
	Lines      []string `json:"lines"`
	Next       int      `json:"next"` // the start to ask for next
	Running    bool     `json:"running"`
	ExitStatus string   `json:"exitStatus,omitempty"`
	Failed     bool     `json:"failed"`
}

// AdminTaskLog reads a task's log from line start on (0 for the beginning),
// for the page to follow it: it asks again with Next while Running.
func (a *App) AdminTaskLog(pbsID, upid string, start int) (*AdminTaskLogPart, error) {
	c, _, err := a.adminClient(pbsID, "")
	if err != nil {
		return nil, err
	}
	return taskLogPart(c, upid, start)
}

func taskLogPart(c *pbscommon.PBSClient, upid string, start int) (*AdminTaskLogPart, error) {
	st, err := c.TaskStatus(upid)
	if err != nil {
		return nil, err
	}
	out := &AdminTaskLogPart{Lines: []string{}, Next: start, Running: st.Status != "stopped", ExitStatus: st.ExitStatus, Failed: st.Failed()}
	for i := 0; i < 20; i++ { // at most 10000 lines per call
		lines, err := c.TaskLog(upid, out.Next, 500)
		if err != nil {
			return nil, err
		}
		for _, l := range lines {
			out.Lines = append(out.Lines, l.T)
			out.Next = l.N + 1
		}
		if len(lines) < 500 {
			break
		}
	}
	return out, nil
}

// AdminStopTask asks the server to stop a task.
func (a *App) AdminStopTask(pbsID, upid string) error {
	c, _, err := a.adminClient(pbsID, "")
	if err != nil {
		return err
	}
	writeDebugLog(fmt.Sprintf("Manage: stop task %s", upid))
	return c.StopTask(upid)
}

// snapshotBlob reads a blob of a snapshot, with the server's key when it is
// encrypted.
func (a *App) snapshotBlob(pbsID, ns, backupType, backupID string, t int64, name string) ([]byte, error) {
	c, _, err := a.adminClient(pbsID, ns)
	if err != nil {
		return nil, err
	}
	r := snapRef(backupType, backupID, t)
	data, err := c.DownloadSnapshotBlob(r, name, nil)
	if err == nil || !strings.Contains(err.Error(), "missing encryption key") {
		return data, err
	}
	cfg, kerr := a.resolveRestorePBS(pbsID)
	if kerr != nil {
		return nil, kerr
	}
	if cfg.Crypt == nil {
		return nil, fmt.Errorf("%s is encrypted, and no encryption key is set for this server", name)
	}
	return adminClientFor(cfg, ns).DownloadSnapshotBlob(r, name, cfg.Crypt)
}

// maxBlobView is how much of a blob AdminViewBlob shows.
const maxBlobView = 4 << 20

// AdminViewBlob returns a blob of a snapshot as text (the manifest
// index.json.blob, client.log.blob), at most 4 MiB of it.
func (a *App) AdminViewBlob(pbsID, ns, backupType, backupID string, t int64, name string) (string, error) {
	data, err := a.snapshotBlob(pbsID, ns, backupType, backupID, t, name)
	if err != nil {
		return "", err
	}
	if len(data) > maxBlobView {
		data = append(data[:maxBlobView:maxBlobView], []byte("\n[cut: save the file to see all of it]")...)
	}
	return string(data), nil
}

// AdminSaveBlob asks where to save a blob of a snapshot and writes it there.
// It returns the path, or "" when the dialog was cancelled.
func (a *App) AdminSaveBlob(pbsID, ns, backupType, backupID string, t int64, name string) (string, error) {
	if a.isServiceProcess {
		return "", errors.New("saving a file is not available in service mode")
	}
	data, err := a.snapshotBlob(pbsID, ns, backupType, backupID, t, name)
	if err != nil {
		return "", err
	}
	path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "Save " + name,
		DefaultFilename: blobSaveName(backupID, t, name),
	})
	if err != nil {
		return "", fmt.Errorf("save dialog failed: %w", err)
	}
	if path == "" {
		return "", nil
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", fmt.Errorf("writing %s: %w", path, err)
	}
	writeDebugLog(fmt.Sprintf("Manage: saved %s of %s to %s", name, snapRef(backupType, backupID, t), path))
	return path, nil
}

// blobSaveName is the file name a saved blob is offered under: the backup ID,
// the snapshot's time and the blob's name without .blob (index.json, client.log).
func blobSaveName(backupID string, t int64, name string) string {
	stamp := time.Unix(t, 0).UTC().Format("20060102-150405")
	safe := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?*`, r) || r < 32 {
			return '_'
		}
		return r
	}, backupID)
	return safe + "-" + stamp + "-" + strings.TrimSuffix(name, ".blob")
}

// AdminUploadLog asks for a log file and attaches it to a snapshot as
// client.log.blob (as salvanza-cli snapshot upload-log), encrypted with the
// server's key when encrypt is set (an encrypted snapshot). It returns the
// file attached, or "" when the dialog was cancelled.
func (a *App) AdminUploadLog(pbsID, ns, backupType, backupID string, t int64, encrypt bool) (string, error) {
	if a.isServiceProcess {
		return "", errors.New("choosing a file is not available in service mode")
	}
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   "Choose the log file to attach",
		Filters: []runtime.FileFilter{{DisplayName: "Log files (*.log, *.txt)", Pattern: "*.log;*.txt"}, {DisplayName: "All files", Pattern: "*"}},
	})
	if err != nil {
		return "", fmt.Errorf("file dialog failed: %w", err)
	}
	if path == "" {
		return "", nil
	}
	return path, a.uploadLogFile(pbsID, ns, snapRef(backupType, backupID, t), path, encrypt)
}

// maxLogUpload is the largest log file that is attached (PBS takes blobs up
// to 16 MiB).
const maxLogUpload = 15 << 20

func (a *App) uploadLogFile(pbsID, ns string, r pbscommon.SnapshotRef, path string, encrypt bool) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if st.Size() > maxLogUpload {
		return fmt.Errorf("%s is %d MiB; a log of at most 15 MiB can be attached", path, st.Size()>>20)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var cfg *Config
	if encrypt {
		cfg, err = a.resolveRestorePBS(pbsID)
		if err == nil && cfg.Crypt == nil {
			err = errors.New("the snapshot is encrypted, and no encryption key is set for this server")
		}
	} else {
		cfg, err = a.resolvePBS(pbsID)
	}
	if err != nil {
		return err
	}
	writeDebugLog(fmt.Sprintf("Manage: attach %s to %s", path, r))
	return adminClientFor(cfg, ns).UploadSnapshotLog(r, data, cfg.Crypt)
}
