package tui

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"pbscommon"
)

// The demo backend's datastore for the Manage screen: a few groups,
// snapshots, namespaces and tasks in memory, changed by what is done to
// them, so the screen can be tried and tested without a server.

const demoLogin = "demo@pbs!tui"

type demoSnap struct {
	time      int64
	size      int64
	protected bool
	notes     string
	encrypted bool
	log       []byte
}

type demoGroup struct {
	typ, id, owner string
	snaps          []*demoSnap // newest first
}

type demoTask struct {
	task  pbscommon.ServerTask
	lines []string
	polls int // a running task ends after a few status reads
}

type demoAdmin struct {
	mu         sync.Mutex
	namespaces []string // "" first
	groups     map[string][]*demoGroup
	tasks      []*demoTask
	rights     pbscommon.DatastoreRights
	seq        int
}

var demoAdmins sync.Map // *demoBackend -> *demoAdmin

func (d *demoBackend) admin() *demoAdmin {
	if v, ok := demoAdmins.Load(d); ok {
		return v.(*demoAdmin)
	}
	v, _ := demoAdmins.LoadOrStore(d, newDemoAdmin())
	return v.(*demoAdmin)
}

func newDemoAdmin() *demoAdmin {
	base := time.Date(2026, 12, 5, 2, 0, 0, 0, time.UTC).Unix()
	snaps := func(n int, enc bool) []*demoSnap {
		var out []*demoSnap
		for i := 0; i < n; i++ {
			out = append(out, &demoSnap{time: base - int64(i)*86400, size: int64(40+i) << 30, encrypted: enc, notes: "Documents | nightly"})
		}
		return out
	}
	office := snaps(9, true)
	office[2].protected = true
	office[0].log = []byte("backup started\nbackup finished\n")
	return &demoAdmin{
		namespaces: []string{"", "office", "office/old"},
		groups: map[string][]*demoGroup{
			"": {
				{typ: "host", id: "laptop", owner: demoLogin, snaps: snaps(5, false)},
				{typ: "vm", id: "101", owner: "backup@pbs", snaps: snaps(3, false)},
			},
			"office": {{typ: "host", id: "files", owner: demoLogin, snaps: office}},
		},
		tasks: []*demoTask{{
			task:  pbscommon.ServerTask{UPID: "UPID:pbs:0001:garbage_collection:demo", WorkerType: "garbage_collection", WorkerID: "demo", User: demoLogin, StartTime: base, EndTime: base + 300, Status: "OK"},
			lines: []string{"starting garbage collection on store demo", "Removed garbage: 1.2 GiB", "TASK OK"},
		}},
		rights: pbscommon.DatastoreRights{"Datastore.Audit": true, "Datastore.Modify": true, "Datastore.Backup": true, "Datastore.Prune": true, "Datastore.Read": true},
	}
}

func (d *demoBackend) ManageSession(serverID string) (*ManageSession, error) {
	ad := d.admin()
	return &ManageSession{
		Datastore: "demo", ServerNS: "", Login: demoLogin,
		In:    func(ns string) AdminAPI { return &demoAdminView{d: ad, ns: ns} },
		Crypt: func(string) (*pbscommon.CryptConfig, error) { return nil, nil },
	}, nil
}

// demoAdminView is the demo datastore seen from one namespace.
type demoAdminView struct {
	d  *demoAdmin
	ns string
}

func (v *demoAdminView) group(r pbscommon.SnapshotRef) (*demoGroup, int, error) {
	for i, g := range v.d.groups[v.ns] {
		if g.typ == r.Type && g.id == r.ID {
			return g, i, nil
		}
	}
	return nil, -1, errors.New("HTTP 400: unable to find backup group")
}

func (v *demoAdminView) snap(r pbscommon.SnapshotRef) (*demoGroup, *demoSnap, error) {
	g, _, err := v.group(r)
	if err != nil {
		return nil, nil, err
	}
	for _, s := range g.snaps {
		if s.time == r.Time {
			return g, s, nil
		}
	}
	return nil, nil, errors.New("HTTP 400: no such snapshot")
}

func (s *demoSnap) files() []pbscommon.SnapshotFile {
	mode := "none"
	if s.encrypted {
		mode = "encrypt"
	}
	out := []pbscommon.SnapshotFile{{Filename: "index.json.blob", Size: 612, CryptMode: "sign-only"}, {Filename: "documents.pxar.didx", Size: s.size, CryptMode: mode}, {Filename: "catalog.pcat1.didx", Size: 90210, CryptMode: mode}}
	if s.encrypted {
		out[0].CryptMode = "encrypt"
	}
	if s.log != nil {
		out = append(out, pbscommon.SnapshotFile{Filename: "client.log.blob", Size: int64(len(s.log)), CryptMode: mode})
	}
	return out
}

func (v *demoAdminView) ListDatastoreGroups() ([]pbscommon.DatastoreGroup, error) {
	v.d.mu.Lock()
	defer v.d.mu.Unlock()
	var out []pbscommon.DatastoreGroup
	for _, g := range v.d.groups[v.ns] {
		dg := pbscommon.DatastoreGroup{BackupType: g.typ, BackupID: g.id, Owner: g.owner, BackupCount: len(g.snaps)}
		if len(g.snaps) > 0 {
			dg.LastBackup = g.snaps[0].time
			dg.Comment = strings.SplitN(g.snaps[0].notes, "\n", 2)[0]
		}
		out = append(out, dg)
	}
	return out, nil
}

func (v *demoAdminView) ListDatastoreSnapshots(group *pbscommon.SnapshotRef) ([]pbscommon.DatastoreSnapshot, error) {
	v.d.mu.Lock()
	defer v.d.mu.Unlock()
	var out []pbscommon.DatastoreSnapshot
	for _, g := range v.d.groups[v.ns] {
		if group != nil && (g.typ != group.Type || g.id != group.ID) {
			continue
		}
		for _, s := range g.snaps {
			out = append(out, pbscommon.DatastoreSnapshot{BackupType: g.typ, BackupID: g.id, BackupTime: s.time, Size: s.size, Protected: s.protected, Owner: g.owner,
				Comment: strings.SplitN(s.notes, "\n", 2)[0], Files: s.files()})
		}
	}
	return out, nil
}

func (v *demoAdminView) SnapshotFiles(r pbscommon.SnapshotRef) ([]pbscommon.SnapshotFile, error) {
	v.d.mu.Lock()
	defer v.d.mu.Unlock()
	_, s, err := v.snap(r)
	if err != nil {
		return nil, err
	}
	return s.files(), nil
}

func (v *demoAdminView) SnapshotNotes(r pbscommon.SnapshotRef) (string, error) {
	v.d.mu.Lock()
	defer v.d.mu.Unlock()
	_, s, err := v.snap(r)
	if err != nil {
		return "", err
	}
	return s.notes, nil
}

func (v *demoAdminView) SetSnapshotNotes(r pbscommon.SnapshotRef, notes string) error {
	v.d.mu.Lock()
	defer v.d.mu.Unlock()
	_, s, err := v.snap(r)
	if err == nil {
		s.notes = notes
	}
	return err
}

func (v *demoAdminView) SetSnapshotProtected(r pbscommon.SnapshotRef, on bool) error {
	v.d.mu.Lock()
	defer v.d.mu.Unlock()
	_, s, err := v.snap(r)
	if err == nil {
		s.protected = on
	}
	return err
}

func (v *demoAdminView) ForgetSnapshot(r pbscommon.SnapshotRef) error {
	v.d.mu.Lock()
	defer v.d.mu.Unlock()
	g, s, err := v.snap(r)
	if err != nil {
		return err
	}
	if s.protected {
		return errors.New("HTTP 400: cannot remove protected snapshot")
	}
	for i := range g.snaps {
		if g.snaps[i] == s {
			g.snaps = append(g.snaps[:i], g.snaps[i+1:]...)
			break
		}
	}
	return nil
}

func (v *demoAdminView) ForgetGroup(r pbscommon.SnapshotRef) error {
	v.d.mu.Lock()
	defer v.d.mu.Unlock()
	g, i, err := v.group(r)
	if err != nil {
		return err
	}
	var kept []*demoSnap
	for _, s := range g.snaps {
		if s.protected {
			kept = append(kept, s)
		}
	}
	if len(kept) > 0 {
		g.snaps = kept
		return fmt.Errorf("HTTP 400: cannot remove group %s/%s: %d protected snapshot(s) kept", g.typ, g.id, len(kept))
	}
	list := v.d.groups[v.ns]
	v.d.groups[v.ns] = append(list[:i], list[i+1:]...)
	return nil
}

// task records a finished demo task with its log and returns its ID.
func (d *demoAdmin) task(kind, id string, lines ...string) string {
	d.seq++
	now := time.Now().Unix()
	upid := fmt.Sprintf("UPID:pbs:%04d:%s:%s", d.seq, kind, id)
	d.tasks = append([]*demoTask{{task: pbscommon.ServerTask{UPID: upid, WorkerType: kind, WorkerID: id, User: demoLogin, StartTime: now}, lines: append(lines, "TASK OK")}}, d.tasks...)
	return upid
}

func (v *demoAdminView) MoveGroup(r pbscommon.SnapshotRef, target string, merge bool) (string, error) {
	v.d.mu.Lock()
	defer v.d.mu.Unlock()
	g, i, err := v.group(r)
	if err != nil {
		return "", err
	}
	if !v.d.hasNS(target) {
		return "", fmt.Errorf("HTTP 400: target namespace '%s' does not exist", target)
	}
	list := v.d.groups[v.ns]
	v.d.groups[v.ns] = append(list[:i], list[i+1:]...)
	v.d.groups[target] = append(v.d.groups[target], g)
	return v.d.task("move-group", g.typ+"/"+g.id, fmt.Sprintf("moved group %s/%s to '%s'", g.typ, g.id, target)), nil
}

func (v *demoAdminView) ChangeGroupOwner(r pbscommon.SnapshotRef, owner string) error {
	v.d.mu.Lock()
	defer v.d.mu.Unlock()
	g, _, err := v.group(r)
	if err == nil {
		g.owner = owner
	}
	return err
}

// PruneGroup keeps, newest first, the newest snapshot of each of the last N
// hours, days, weeks, months and years and the last N, as PBS does.
func (v *demoAdminView) PruneGroup(r pbscommon.SnapshotRef, keep pbscommon.KeepRules, dryRun bool) ([]pbscommon.PruneItem, error) {
	if keep.Empty() {
		return nil, pbscommon.ErrNoKeepRule
	}
	v.d.mu.Lock()
	defer v.d.mu.Unlock()
	g, _, err := v.group(r)
	if err != nil {
		return nil, err
	}
	kept := map[int64]bool{}
	mark := func(n int, bucket func(time.Time) string) {
		seen := map[string]bool{}
		for _, s := range g.snaps {
			if len(seen) >= n {
				return
			}
			b := bucket(time.Unix(s.time, 0).UTC())
			if !seen[b] {
				seen[b] = true
				kept[s.time] = true
			}
		}
	}
	mark(keep.Last, func(t time.Time) string { return t.String() })
	mark(keep.Hourly, func(t time.Time) string { return t.Format("2006-01-02T15") })
	mark(keep.Daily, func(t time.Time) string { return t.Format("2006-01-02") })
	mark(keep.Weekly, func(t time.Time) string { y, w := t.ISOWeek(); return fmt.Sprint(y, w) })
	mark(keep.Monthly, func(t time.Time) string { return t.Format("2006-01") })
	mark(keep.Yearly, func(t time.Time) string { return t.Format("2006") })
	var out []pbscommon.PruneItem
	var left []*demoSnap
	for _, s := range g.snaps {
		k := kept[s.time] || s.protected
		out = append(out, pbscommon.PruneItem{BackupType: g.typ, BackupID: g.id, BackupTime: s.time, Keep: k, Protected: s.protected})
		if k {
			left = append(left, s)
		}
	}
	if !dryRun {
		g.snaps = left
	}
	return out, nil
}

func (v *demoAdminView) StartGarbageCollection() (string, error) {
	v.d.mu.Lock()
	defer v.d.mu.Unlock()
	upid := v.d.task("garbage_collection", "demo", "starting garbage collection on store demo", "Start GC phase1 (mark used chunks)", "Start GC phase2 (sweep unused chunks)", "Removed garbage: 0 B")
	v.d.tasks[0].polls = 2 // it runs for two status reads
	return upid, nil
}

func (v *demoAdminView) DatastoreStatus() (pbscommon.DatastoreUsage, error) {
	return pbscommon.DatastoreUsage{Total: 2 << 40, Used: 1300 << 30, Avail: (2 << 40) - (1300 << 30)}, nil
}

func (d *demoAdmin) hasNS(ns string) bool {
	for _, n := range d.namespaces {
		if n == ns {
			return true
		}
	}
	return false
}

func (v *demoAdminView) ListNamespaces(parent string, _ int) ([]pbscommon.NamespaceInfo, error) {
	v.d.mu.Lock()
	defer v.d.mu.Unlock()
	var out []pbscommon.NamespaceInfo
	for _, n := range v.d.namespaces {
		if parent == "" || n == parent || strings.HasPrefix(n, parent+"/") {
			out = append(out, pbscommon.NamespaceInfo{NS: n})
		}
	}
	return out, nil
}

func (v *demoAdminView) CreateNamespace(ns string) error {
	v.d.mu.Lock()
	defer v.d.mu.Unlock()
	ns = strings.Trim(ns, "/")
	parent := ""
	if i := strings.LastIndex(ns, "/"); i >= 0 {
		parent = ns[:i]
	}
	switch {
	case ns == "":
		return errors.New("root namespace is always present")
	case v.d.hasNS(ns):
		return errors.New("HTTP 400: namespace already exists")
	case !v.d.hasNS(parent):
		return errors.New("HTTP 400: parent namespace does not exist")
	}
	v.d.namespaces = append(v.d.namespaces, ns)
	sort.Strings(v.d.namespaces)
	return nil
}

func (v *demoAdminView) DeleteNamespace(ns string, deleteGroups bool) error {
	v.d.mu.Lock()
	defer v.d.mu.Unlock()
	if ns == "" {
		return errors.New("root namespace cannot be deleted")
	}
	var keep []string
	for _, n := range v.d.namespaces {
		below := n == ns || strings.HasPrefix(n, ns+"/")
		if below && len(v.d.groups[n]) > 0 && !deleteGroups {
			return errors.New("HTTP 400: namespace is not empty")
		}
		if !below {
			keep = append(keep, n)
			continue
		}
		delete(v.d.groups, n)
	}
	v.d.namespaces = keep
	return nil
}

func (v *demoAdminView) MoveNamespace(ns, target string, _ int, _, _ bool) (string, error) {
	v.d.mu.Lock()
	defer v.d.mu.Unlock()
	for i, n := range v.d.namespaces {
		if n == ns || strings.HasPrefix(n, ns+"/") {
			to := target + strings.TrimPrefix(n, ns)
			v.d.groups[to] = v.d.groups[n]
			delete(v.d.groups, n)
			v.d.namespaces[i] = to
		}
	}
	sort.Strings(v.d.namespaces)
	return v.d.task("move-namespace", ns, fmt.Sprintf("moved namespace '%s' to '%s'", ns, target)), nil
}

func (v *demoAdminView) ListTasks(all bool, limit int, _ string) ([]pbscommon.ServerTask, error) {
	v.d.mu.Lock()
	defer v.d.mu.Unlock()
	var out []pbscommon.ServerTask
	for _, t := range v.d.tasks {
		if all || t.task.Running() {
			out = append(out, t.task)
		}
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (d *demoAdmin) findTask(upid string) (*demoTask, error) {
	for _, t := range d.tasks {
		if t.task.UPID == upid {
			return t, nil
		}
	}
	return nil, errors.New("HTTP 400: no such task")
}

func (v *demoAdminView) TaskStatus(upid string) (pbscommon.TaskState, error) {
	v.d.mu.Lock()
	defer v.d.mu.Unlock()
	t, err := v.d.findTask(upid)
	if err != nil {
		return pbscommon.TaskState{}, err
	}
	if t.task.Running() {
		if t.polls > 0 {
			t.polls--
			return pbscommon.TaskState{Status: "running"}, nil
		}
		t.task.EndTime, t.task.Status = time.Now().Unix(), "OK"
	}
	return pbscommon.TaskState{Status: "stopped", ExitStatus: t.task.Status}, nil
}

func (v *demoAdminView) TaskLog(upid string, start, limit int) ([]pbscommon.TaskLogLine, error) {
	v.d.mu.Lock()
	defer v.d.mu.Unlock()
	t, err := v.d.findTask(upid)
	if err != nil {
		return nil, err
	}
	var out []pbscommon.TaskLogLine
	for i, l := range t.lines {
		if n := i + 1; n >= start && len(out) < limit {
			out = append(out, pbscommon.TaskLogLine{N: n, T: l})
		}
	}
	return out, nil
}

func (v *demoAdminView) StopTask(upid string) error {
	v.d.mu.Lock()
	defer v.d.mu.Unlock()
	t, err := v.d.findTask(upid)
	if err == nil && t.task.Running() {
		t.polls = 0
		t.task.EndTime, t.task.Status = time.Now().Unix(), "task aborted"
		t.lines = append(t.lines, "received abort request ...", "TASK ERROR: task aborted")
	}
	return err
}

func (v *demoAdminView) DatastoreRights(string) (pbscommon.DatastoreRights, error) {
	v.d.mu.Lock()
	defer v.d.mu.Unlock()
	return v.d.rights, nil
}

func (v *demoAdminView) DownloadSnapshotBlob(r pbscommon.SnapshotRef, name string, _ *pbscommon.CryptConfig) ([]byte, error) {
	v.d.mu.Lock()
	defer v.d.mu.Unlock()
	g, s, err := v.snap(r)
	if err != nil {
		return nil, err
	}
	switch name {
	case "client.log.blob":
		if s.log == nil {
			return nil, errors.New("HTTP 404: no such file")
		}
		return s.log, nil
	case "index.json.blob":
		return []byte(fmt.Sprintf("{\n  \"backup-type\": %q,\n  \"backup-id\": %q,\n  \"backup-time\": %d\n}\n", g.typ, g.id, s.time)), nil
	}
	return nil, errors.New("HTTP 404: no such file")
}

func (v *demoAdminView) UploadSnapshotLog(r pbscommon.SnapshotRef, data []byte, _ *pbscommon.CryptConfig) error {
	v.d.mu.Lock()
	defer v.d.mu.Unlock()
	_, s, err := v.snap(r)
	if err == nil {
		s.log = append([]byte(nil), data...)
	}
	return err
}
