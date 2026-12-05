package pbscommon

// Managing a datastore through the PBS REST API, as proxmox-backup-client
// does it: list groups, snapshots and a snapshot's files; forget a snapshot or
// a group; a snapshot's notes and protection; attach a log; move a group;
// prune; garbage collection; change a group's owner; namespaces; the
// datastore's use; server tasks and their logs. salvanza-cli, the app and the
// text window all call these, so the three work the same way.
//
// The calls and their parameters follow the server's API as the official
// client uses it (proxmox-backup, pbs-client and proxmox-backup-client/src,
// and src/api2/admin/datastore.rs for the rights each call needs).

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// SnapshotRef names a backup group (Time 0) or one snapshot of it.
type SnapshotRef struct {
	Type, ID string
	Time     int64 // backup-time, Unix seconds; 0 for the whole group
}

// IsGroup says whether the reference names a whole group.
func (r SnapshotRef) IsGroup() bool { return r.Time == 0 }

// String writes the reference as the official client does: host/web1 or
// host/web1/2026-12-05T10:00:00Z.
func (r SnapshotRef) String() string {
	if r.IsGroup() {
		return r.Type + "/" + r.ID
	}
	return r.Type + "/" + r.ID + "/" + time.Unix(r.Time, 0).UTC().Format("2006-01-02T15:04:05Z")
}

// DatastorePath is the API path of a datastore call (admin/datastore/{store}/what).
func (pbs *PBSClient) DatastorePath(what string) string {
	return "admin/datastore/" + url.PathEscape(pbs.Datastore) + "/" + what
}

// NamespaceParams is the client's namespace as a parameter, none for the root.
func (pbs *PBSClient) NamespaceParams() url.Values {
	v := url.Values{}
	if pbs.Namespace != "" {
		v.Set("ns", pbs.Namespace)
	}
	return v
}

// RefParams names a group or a snapshot in the client's namespace.
func (pbs *PBSClient) RefParams(r SnapshotRef) url.Values {
	v := pbs.NamespaceParams()
	v.Set("backup-type", r.Type)
	v.Set("backup-id", r.ID)
	if !r.IsGroup() {
		v.Set("backup-time", strconv.FormatInt(r.Time, 10))
	}
	return v
}

// ---- listings -----------------------------------------------------------------

// DatastoreGroup is one backup group of a datastore listing.
type DatastoreGroup struct {
	BackupType  string   `json:"backup-type"`
	BackupID    string   `json:"backup-id"`
	LastBackup  int64    `json:"last-backup"`
	BackupCount int      `json:"backup-count"`
	Owner       string   `json:"owner,omitempty"`
	Comment     string   `json:"comment,omitempty"`
	Files       []string `json:"files,omitempty"`
}

// SnapshotFile is one file (archive or blob) of a snapshot. Size is 0 when the
// server does not know it.
type SnapshotFile struct {
	Filename  string `json:"filename"`
	Size      int64  `json:"size,omitempty"`
	CryptMode string `json:"crypt-mode,omitempty"`
}

// SnapshotVerification is the state of a snapshot's last verification.
type SnapshotVerification struct {
	State string `json:"state"`
	UPID  string `json:"upid,omitempty"`
}

// DatastoreSnapshot is one snapshot of a datastore listing, with its comment
// (the first line of its notes), protection, owner and files.
type DatastoreSnapshot struct {
	BackupType   string                `json:"backup-type"`
	BackupID     string                `json:"backup-id"`
	BackupTime   int64                 `json:"backup-time"`
	Comment      string                `json:"comment,omitempty"`
	Protected    bool                  `json:"protected,omitempty"`
	Size         int64                 `json:"size,omitempty"`
	Owner        string                `json:"owner,omitempty"`
	Verification *SnapshotVerification `json:"verification,omitempty"`
	Files        []SnapshotFile        `json:"files,omitempty"`
}

// Ref is the snapshot's reference.
func (s DatastoreSnapshot) Ref() SnapshotRef {
	return SnapshotRef{Type: s.BackupType, ID: s.BackupID, Time: s.BackupTime}
}

// ListGroupsRaw is the server's answer to listing the groups of the datastore
// (in the client's namespace).
func (pbs *PBSClient) ListGroupsRaw() (json.RawMessage, error) {
	return pbs.APIRequest("GET", pbs.DatastorePath("groups"), pbs.NamespaceParams())
}

// ListDatastoreGroups lists the backup groups of the datastore (namespace).
func (pbs *PBSClient) ListDatastoreGroups() ([]DatastoreGroup, error) {
	raw, err := pbs.ListGroupsRaw()
	if err != nil {
		return nil, err
	}
	var out []DatastoreGroup
	return out, decodeAnswer(raw, &out)
}

// ListSnapshotsRaw is the server's answer to listing the snapshots of the
// datastore (namespace), or of one group when group is not nil.
func (pbs *PBSClient) ListSnapshotsRaw(group *SnapshotRef) (json.RawMessage, error) {
	p := pbs.NamespaceParams()
	if group != nil {
		g := *group
		g.Time = 0
		p = pbs.RefParams(g)
	}
	return pbs.APIRequest("GET", pbs.DatastorePath("snapshots"), p)
}

// ListDatastoreSnapshots lists the snapshots of the datastore, or of a group.
func (pbs *PBSClient) ListDatastoreSnapshots(group *SnapshotRef) ([]DatastoreSnapshot, error) {
	raw, err := pbs.ListSnapshotsRaw(group)
	if err != nil {
		return nil, err
	}
	var out []DatastoreSnapshot
	return out, decodeAnswer(raw, &out)
}

// SnapshotFilesRaw is the server's answer to listing a snapshot's files.
func (pbs *PBSClient) SnapshotFilesRaw(r SnapshotRef) (json.RawMessage, error) {
	return pbs.APIRequest("GET", pbs.DatastorePath("files"), pbs.RefParams(r))
}

// SnapshotFiles lists a snapshot's files (archives and blobs).
func (pbs *PBSClient) SnapshotFiles(r SnapshotRef) ([]SnapshotFile, error) {
	raw, err := pbs.SnapshotFilesRaw(r)
	if err != nil {
		return nil, err
	}
	var out []SnapshotFile
	return out, decodeAnswer(raw, &out)
}

// DownloadSnapshotBlob reads one blob of a snapshot (the manifest
// index.json.blob, client.log.blob, or another .blob) through the REST API,
// also one the manifest does not list, and returns its contents: decrypted
// with crypt when it is encrypted.
func (pbs *PBSClient) DownloadSnapshotBlob(r SnapshotRef, name string, crypt *CryptConfig) ([]byte, error) {
	if !strings.HasSuffix(name, ".blob") {
		return nil, fmt.Errorf("%s is not a blob: only .blob files can be saved as they are", name)
	}
	p := pbs.RefParams(r)
	p.Set("file-name", name)
	raw, err := pbs.APIDownload(pbs.DatastorePath("download"), p)
	if err != nil {
		return nil, err
	}
	return DecodeEncryptedBlob(raw, crypt, nil)
}

// ---- snapshots and groups -----------------------------------------------------

// ForgetSnapshot removes one snapshot. The server refuses a protected one.
func (pbs *PBSClient) ForgetSnapshot(r SnapshotRef) error {
	if r.IsGroup() {
		return errors.New("a snapshot is needed, not a group")
	}
	_, err := pbs.APIRequest("DELETE", pbs.DatastorePath("snapshots"), pbs.RefParams(r))
	return err
}

// SnapshotNotesRaw is the server's answer for a snapshot's notes.
func (pbs *PBSClient) SnapshotNotesRaw(r SnapshotRef) (json.RawMessage, error) {
	return pbs.APIRequest("GET", pbs.DatastorePath("notes"), pbs.RefParams(r))
}

// SnapshotNotes returns a snapshot's notes ("" for none). Their first line is
// the snapshot's comment.
func (pbs *PBSClient) SnapshotNotes(r SnapshotRef) (string, error) {
	raw, err := pbs.SnapshotNotesRaw(r)
	if err != nil {
		return "", err
	}
	var s string
	_ = json.Unmarshal(raw, &s)
	return s, nil
}

// SetSnapshotNotes replaces a snapshot's notes.
func (pbs *PBSClient) SetSnapshotNotes(r SnapshotRef, notes string) error {
	p := pbs.RefParams(r)
	p.Set("notes", notes)
	_, err := pbs.APIRequest("PUT", pbs.DatastorePath("notes"), p)
	return err
}

// SnapshotProtectedRaw is the server's answer for a snapshot's protection.
func (pbs *PBSClient) SnapshotProtectedRaw(r SnapshotRef) (json.RawMessage, error) {
	return pbs.APIRequest("GET", pbs.DatastorePath("protected"), pbs.RefParams(r))
}

// SnapshotProtected says whether a snapshot is protected from pruning and removal.
func (pbs *PBSClient) SnapshotProtected(r SnapshotRef) (bool, error) {
	raw, err := pbs.SnapshotProtectedRaw(r)
	if err != nil {
		return false, err
	}
	var b bool
	_ = json.Unmarshal(raw, &b)
	return b, nil
}

// SetSnapshotProtected protects a snapshot (on) or lets it be removed again.
func (pbs *PBSClient) SetSnapshotProtected(r SnapshotRef, on bool) error {
	p := pbs.RefParams(r)
	p.Set("protected", strconv.FormatBool(on))
	_, err := pbs.APIRequest("PUT", pbs.DatastorePath("protected"), p)
	return err
}

// UploadSnapshotLog attaches data to a snapshot as client.log.blob,
// encrypted with crypt when given (the official client encrypts it only in
// crypt mode encrypt), stored as it is otherwise.
func (pbs *PBSClient) UploadSnapshotLog(r SnapshotRef, data []byte, crypt *CryptConfig) error {
	blob, err := EncodeBlob(data, crypt)
	if err != nil {
		return err
	}
	_, err = pbs.APIRequestBody("POST", pbs.DatastorePath("upload-backup-log"), pbs.RefParams(r), "application/octet-stream", blob)
	return err
}

// ForgetGroup removes a backup group with all its snapshots (the server keeps
// the protected ones and then says so).
func (pbs *PBSClient) ForgetGroup(g SnapshotRef) error {
	g.Time = 0
	_, err := pbs.APIRequest("DELETE", pbs.DatastorePath("groups"), pbs.RefParams(g))
	return err
}

// MoveGroup moves a group to another namespace of the datastore (target ""
// is the root), merging into a group of the same name there when merge is
// set. It returns the ID of the server task that does it.
func (pbs *PBSClient) MoveGroup(g SnapshotRef, target string, merge bool) (string, error) {
	g.Time = 0
	p := pbs.RefParams(g)
	p.Set("target-ns", strings.Trim(target, "/"))
	p.Set("merge-group", strconv.FormatBool(merge))
	return taskID(pbs.APIRequest("POST", pbs.DatastorePath("move-group"), p))
}

// ChangeGroupOwner gives a group another owner (a user or API token).
func (pbs *PBSClient) ChangeGroupOwner(g SnapshotRef, owner string) error {
	g.Time = 0
	p := pbs.RefParams(g)
	p.Set("new-owner", owner)
	_, err := pbs.APIRequest("POST", pbs.DatastorePath("change-owner"), p)
	return err
}

// ---- prune --------------------------------------------------------------------

// KeepRules are prune's keep options; 0 leaves an option out.
type KeepRules struct {
	Last, Hourly, Daily, Weekly, Monthly, Yearly int
}

// Empty says whether no rule is set: prune would then remove every snapshot.
func (k KeepRules) Empty() bool { return k == KeepRules{} }

func (k KeepRules) set(p url.Values) {
	for _, r := range []struct {
		name string
		n    int
	}{{"keep-last", k.Last}, {"keep-hourly", k.Hourly}, {"keep-daily", k.Daily}, {"keep-weekly", k.Weekly}, {"keep-monthly", k.Monthly}, {"keep-yearly", k.Yearly}} {
		if r.n > 0 {
			p.Set(r.name, strconv.Itoa(r.n))
		}
	}
}

// PruneItem is one snapshot of a prune's answer: kept or removed.
type PruneItem struct {
	BackupType string `json:"backup-type"`
	BackupID   string `json:"backup-id"`
	BackupTime int64  `json:"backup-time"`
	Keep       bool   `json:"keep"`
	Protected  bool   `json:"protected,omitempty"`
}

// ErrNoKeepRule refuses a prune with no keep rule, which would remove every
// snapshot of the group.
var ErrNoKeepRule = errors.New("no keep rule given: with none, prune would remove every snapshot of the group. Give -keep-last, -keep-daily and the like")

// PruneGroupRaw prunes a group with the keep rules (with dryRun it only says
// what it would do) and returns the server's answer.
func (pbs *PBSClient) PruneGroupRaw(g SnapshotRef, keep KeepRules, dryRun bool) (json.RawMessage, error) {
	if keep.Empty() {
		return nil, ErrNoKeepRule
	}
	g.Time = 0
	p := pbs.RefParams(g)
	keep.set(p)
	if dryRun {
		p.Set("dry-run", "true")
	}
	return pbs.APIRequest("POST", pbs.DatastorePath("prune"), p)
}

// PruneGroup is PruneGroupRaw, read: every snapshot of the group, kept or not.
// Protected snapshots are always kept.
func (pbs *PBSClient) PruneGroup(g SnapshotRef, keep KeepRules, dryRun bool) ([]PruneItem, error) {
	raw, err := pbs.PruneGroupRaw(g, keep, dryRun)
	if err != nil {
		return nil, err
	}
	var out []PruneItem
	return out, decodeAnswer(raw, &out)
}

// ---- the datastore --------------------------------------------------------------

// StartGarbageCollection starts garbage collection of the datastore and
// returns the ID of its server task.
func (pbs *PBSClient) StartGarbageCollection() (string, error) {
	return taskID(pbs.APIRequest("POST", pbs.DatastorePath("gc"), nil))
}

// DatastoreUsage is the datastore's size, use and free space in bytes.
type DatastoreUsage struct {
	Total int64 `json:"total"`
	Used  int64 `json:"used"`
	Avail int64 `json:"avail"`
}

// DatastoreStatusRaw is the server's answer for the datastore's status.
func (pbs *PBSClient) DatastoreStatusRaw() (json.RawMessage, error) {
	return pbs.APIRequest("GET", pbs.DatastorePath("status"), nil)
}

// DatastoreStatus returns the datastore's size, use and free space.
func (pbs *PBSClient) DatastoreStatus() (DatastoreUsage, error) {
	var u DatastoreUsage
	raw, err := pbs.DatastoreStatusRaw()
	if err != nil {
		return u, err
	}
	return u, decodeAnswer(raw, &u)
}

// ---- namespaces -------------------------------------------------------------------

// NamespaceInfo is one namespace ("" is the root).
type NamespaceInfo struct {
	NS      string `json:"ns"`
	Comment string `json:"comment,omitempty"`
}

// ListNamespacesRaw lists the namespaces below parent ("" the root), down to
// maxDepth levels (below 0: all), as the server answers.
func (pbs *PBSClient) ListNamespacesRaw(parent string, maxDepth int) (json.RawMessage, error) {
	p := url.Values{}
	if parent = strings.Trim(parent, "/"); parent != "" {
		p.Set("parent", parent)
	}
	if maxDepth >= 0 {
		p.Set("max-depth", strconv.Itoa(maxDepth))
	}
	return pbs.APIRequest("GET", pbs.DatastorePath("namespace"), p)
}

// ListNamespaces is ListNamespacesRaw, read. The parent itself comes first.
func (pbs *PBSClient) ListNamespaces(parent string, maxDepth int) ([]NamespaceInfo, error) {
	raw, err := pbs.ListNamespacesRaw(parent, maxDepth)
	if err != nil {
		return nil, err
	}
	var out []NamespaceInfo
	return out, decodeAnswer(raw, &out)
}

// CreateNamespace creates a namespace (a/b/c); its parent must exist.
func (pbs *PBSClient) CreateNamespace(ns string) error {
	ns = strings.Trim(ns, "/")
	if ns == "" {
		return errors.New("root namespace is always present")
	}
	p := url.Values{}
	parent, leaf := "", ns
	if i := strings.LastIndex(ns, "/"); i >= 0 {
		parent, leaf = ns[:i], ns[i+1:]
	}
	p.Set("name", leaf)
	if parent != "" {
		p.Set("parent", parent)
	}
	_, err := pbs.APIRequest("POST", pbs.DatastorePath("namespace"), p)
	return err
}

// DeleteNamespace removes an empty namespace, or with deleteGroups every
// group in it and below it too (the server keeps protected snapshots, and
// then the namespace).
func (pbs *PBSClient) DeleteNamespace(ns string, deleteGroups bool) error {
	ns = strings.Trim(ns, "/")
	if ns == "" {
		return errors.New("root namespace cannot be deleted")
	}
	p := url.Values{"ns": {ns}}
	if deleteGroups {
		p.Set("delete-groups", "true")
	}
	_, err := pbs.APIRequest("DELETE", pbs.DatastorePath("namespace"), p)
	return err
}

// MoveNamespace moves a namespace with its contents to target, maxDepth
// levels down (below 0: all). It returns the ID of the server task.
func (pbs *PBSClient) MoveNamespace(ns, target string, maxDepth int, deleteSource, merge bool) (string, error) {
	ns = strings.Trim(ns, "/")
	if ns == "" {
		return "", errors.New("root namespace cannot be moved")
	}
	p := url.Values{"ns": {ns}, "target-ns": {strings.Trim(target, "/")}}
	p.Set("delete-source", strconv.FormatBool(deleteSource))
	p.Set("merge-groups", strconv.FormatBool(merge))
	if maxDepth >= 0 {
		p.Set("max-depth", strconv.Itoa(maxDepth))
	}
	return taskID(pbs.APIRequest("POST", pbs.DatastorePath("move-namespace"), p))
}

// ---- tasks ------------------------------------------------------------------------

// ServerTask is one task of the server's task list. EndTime is 0 while it runs.
type ServerTask struct {
	UPID       string `json:"upid"`
	Node       string `json:"node,omitempty"`
	WorkerType string `json:"worker_type,omitempty"`
	WorkerID   string `json:"worker_id,omitempty"`
	User       string `json:"user,omitempty"`
	StartTime  int64  `json:"starttime"`
	EndTime    int64  `json:"endtime,omitempty"`
	Status     string `json:"status,omitempty"`
}

// Running says whether the task has not ended.
func (t ServerTask) Running() bool { return t.EndTime == 0 && t.Status == "" }

// ListTasksRaw lists the server tasks of user on the datastore: the running
// ones, or with all those that ended too; limit 1 to 1000.
func (pbs *PBSClient) ListTasksRaw(all bool, limit int, user string) (json.RawMessage, error) {
	if limit < 1 || limit > 1000 {
		return nil, errors.New("-limit is 1 to 1000")
	}
	p := url.Values{"running": {strconv.FormatBool(!all)}, "start": {"0"}, "limit": {strconv.Itoa(limit)}, "userfilter": {user}, "store": {pbs.Datastore}}
	return pbs.APIRequest("GET", "nodes/localhost/tasks", p)
}

// ListTasks is ListTasksRaw, read.
func (pbs *PBSClient) ListTasks(all bool, limit int, user string) ([]ServerTask, error) {
	raw, err := pbs.ListTasksRaw(all, limit, user)
	if err != nil {
		return nil, err
	}
	var out []ServerTask
	return out, decodeAnswer(raw, &out)
}

// TaskState is a task's state: Status "running" or "stopped", and when
// stopped its ExitStatus ("OK", "WARNINGS: n" or an error).
type TaskState struct {
	Status     string `json:"status"`
	ExitStatus string `json:"exitstatus,omitempty"`
}

// Failed says whether a stopped task ended with an error.
func (s TaskState) Failed() bool {
	return s.Status == "stopped" && s.ExitStatus != "" && s.ExitStatus != "OK" && !strings.HasPrefix(s.ExitStatus, "WARNINGS")
}

func taskPath(upid string) string { return "nodes/localhost/tasks/" + url.PathEscape(upid) }

// TaskStatus reads a task's state.
func (pbs *PBSClient) TaskStatus(upid string) (TaskState, error) {
	var s TaskState
	raw, err := pbs.APIRequest("GET", taskPath(upid)+"/status", nil)
	if err != nil {
		return s, err
	}
	_ = json.Unmarshal(raw, &s)
	return s, nil
}

// TaskLogLine is one line of a task's log; PBS numbers them from 1.
type TaskLogLine struct {
	N int    `json:"n"`
	T string `json:"t"`
}

// TaskLog reads up to limit lines of a task's log from line start on (the
// server includes the line numbered start).
func (pbs *PBSClient) TaskLog(upid string, start, limit int) ([]TaskLogLine, error) {
	raw, err := pbs.APIRequest("GET", taskPath(upid)+"/log", url.Values{"start": {strconv.Itoa(start)}, "limit": {strconv.Itoa(limit)}})
	if err != nil {
		return nil, err
	}
	var lines []TaskLogLine
	if err := json.Unmarshal(raw, &lines); err != nil {
		return nil, err
	}
	return lines, nil
}

// StopTask asks the server to stop a task.
func (pbs *PBSClient) StopTask(upid string) error {
	_, err := pbs.APIRequest("DELETE", taskPath(upid), nil)
	return err
}

var taskTimePrefix = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?(Z|[+-]\d\d:\d\d): `)

// TaskLogText is a task log line as the official client shows it: without its
// time stamp.
func TaskLogText(t string) string { return taskTimePrefix.ReplaceAllString(t, "") }

// TaskPollInterval is how often FollowTask asks whether a task has ended.
var TaskPollInterval = time.Second

// FollowTask writes a task's log lines as they come (without the "TASK OK"
// line) and returns when the task has ended, with an error when it did not
// end OK.
func (pbs *PBSClient) FollowTask(upid string, w io.Writer) error {
	start := 0
	for {
		status, err := pbs.TaskStatus(upid)
		if err != nil {
			return err
		}
		for {
			lines, err := pbs.TaskLog(upid, start, 500)
			if err != nil {
				return err
			}
			for _, l := range lines {
				if t := TaskLogText(l.T); t != "TASK OK" {
					fmt.Fprintln(w, t)
				}
				// The server's start includes the line numbered start (PBS
				// counts from 1 and skips only lines below start), so the
				// next read begins after the last line written.
				start = l.N + 1
			}
			if len(lines) < 500 {
				break
			}
		}
		if status.Status == "stopped" {
			if status.Failed() {
				return fmt.Errorf("task failed (status %s)", status.ExitStatus)
			}
			return nil
		}
		time.Sleep(TaskPollInterval)
	}
}

// ---- rights ---------------------------------------------------------------------

// DatastoreRights are the privileges the login has on the datastore (or a
// namespace of it), as PBS names them: Datastore.Audit, .Modify, .Read,
// .Backup, .Prune, .Verify, .Allocate.
type DatastoreRights map[string]bool

// DatastoreRights reads the login's privileges on the datastore's namespace
// ns ("" the datastore itself). PBS hands them out for the path asked and the
// paths above it; those of the deepest path count.
func (pbs *PBSClient) DatastoreRights(ns string) (DatastoreRights, error) {
	path := "/datastore/" + pbs.Datastore
	if ns = strings.Trim(ns, "/"); ns != "" {
		path += "/" + ns
	}
	raw, err := pbs.APIRequest("GET", "access/permissions", url.Values{"path": {path}})
	if err != nil {
		return nil, err
	}
	var all map[string]map[string]json.RawMessage
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, fmt.Errorf("unexpected answer from PBS: %w", err)
	}
	out := DatastoreRights{}
	best := ""
	for p := range all {
		if (p == path || strings.HasPrefix(path, p+"/") || p == "/") && len(p) >= len(best) {
			best = p
		}
	}
	for k := range all[best] {
		out[k] = true
	}
	return out, nil
}

func (r DatastoreRights) has(p string) bool { return r["Datastore."+p] }

// OwnsGroup says whether authID may act as a group's owner: it is the owner,
// or a user whose API token owns it (as the server's check_backup_owner).
func OwnsGroup(owner, authID string) bool {
	if owner == "" || authID == "" {
		return false
	}
	return owner == authID || (!strings.Contains(authID, "!") && strings.HasPrefix(owner, authID+"!"))
}

// Each Can* says whether the server lets the login do that, by the rules of
// the call (full rights, or the lesser right and owning the group).

// CanForget is for forgetting a snapshot or a group, and pruning.
func (r DatastoreRights) CanForget(owner, authID string) bool {
	return r.has("Modify") || (r.has("Prune") && OwnsGroup(owner, authID))
}

// CanEditSnapshot is for a snapshot's notes and protection.
func (r DatastoreRights) CanEditSnapshot(owner, authID string) bool {
	return r.has("Modify") || (r.has("Backup") && OwnsGroup(owner, authID))
}

// CanUploadLog is for attaching a log to a snapshot.
func (r DatastoreRights) CanUploadLog(owner, authID string) bool {
	return r.has("Backup") && OwnsGroup(owner, authID)
}

// CanRead is for reading a snapshot's files.
func (r DatastoreRights) CanRead(owner, authID string) bool {
	return r.has("Read") || (r.has("Backup") && OwnsGroup(owner, authID))
}

// CanChangeOwner is for giving a group another owner.
func (r DatastoreRights) CanChangeOwner(owner, authID string) bool {
	return r.has("Modify") || (r.has("Backup") && OwnsGroup(owner, authID))
}

// CanModify is for garbage collection, moving groups and namespaces, and
// creating and removing namespaces (on the parent's path).
func (r DatastoreRights) CanModify() bool { return r.has("Modify") }

// CanSeeStatus is for the datastore's use.
func (r DatastoreRights) CanSeeStatus() bool { return r.has("Audit") || r.has("Backup") }

// ---- helpers ------------------------------------------------------------------------

// taskID reads the task ID a call that starts a server task answers with.
func taskID(raw json.RawMessage, err error) (string, error) {
	if err != nil {
		return "", err
	}
	var upid string
	if err := json.Unmarshal(raw, &upid); err != nil || upid == "" {
		return "", fmt.Errorf("PBS did not answer with a task ID: %s", string(raw))
	}
	return upid, nil
}

// decodeAnswer reads an API answer into v; JSON null leaves v as it is.
func decodeAnswer(raw json.RawMessage, v any) error {
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return nil
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("unexpected answer from PBS: %w", err)
	}
	return nil
}
