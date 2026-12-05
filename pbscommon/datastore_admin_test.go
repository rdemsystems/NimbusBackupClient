package pbscommon

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// adminCall is one request the fake server saw.
type adminCall struct {
	Method, Path string
	Params       url.Values
	Body         []byte
}

// fakeAdmin answers every request with the answer set for "METHOD path"
// (the part after /api2/json/), or {"data":null}, and records the requests.
type fakeAdmin struct {
	mu      sync.Mutex
	calls   []adminCall
	answers map[string]string
	status  map[string]int
}

func newFakeAdmin(t *testing.T) (*fakeAdmin, *PBSClient) {
	f := &fakeAdmin{answers: map[string]string{}, status: map[string]int{}}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		params := r.URL.Query()
		if r.Header.Get("Content-Type") == "application/x-www-form-urlencoded" {
			params, _ = url.ParseQuery(string(body))
		}
		path := strings.TrimPrefix(r.URL.Path, "/api2/json/")
		f.mu.Lock()
		f.calls = append(f.calls, adminCall{Method: r.Method, Path: path, Params: params, Body: body})
		ans, code := f.answers[r.Method+" "+path], f.status[r.Method+" "+path]
		f.mu.Unlock()
		if code != 0 {
			w.WriteHeader(code)
		}
		if ans == "" {
			ans = `{"data":null}`
		}
		_, _ = io.WriteString(w, ans)
	}))
	t.Cleanup(srv.Close)
	return f, &PBSClient{BaseURL: srv.URL, AuthID: "a@pbs!t", Secret: "s", Insecure: true, Datastore: "store1", Namespace: "team/a"}
}

func (f *fakeAdmin) last(t *testing.T) adminCall {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		t.Fatal("no request was made")
	}
	return f.calls[len(f.calls)-1]
}

var snap = SnapshotRef{Type: "host", ID: "web1", Time: 1764928800}

func TestSnapshotRefString(t *testing.T) {
	if s := snap.String(); s != "host/web1/2025-12-05T10:00:00Z" {
		t.Errorf("snapshot %q", s)
	}
	if s := (SnapshotRef{Type: "vm", ID: "100"}).String(); s != "vm/100" {
		t.Errorf("group %q", s)
	}
}

// Each call goes to the path and with the parameters the official client uses.
func TestAdminCallsUseTheOfficialPathsAndParameters(t *testing.T) {
	f, c := newFakeAdmin(t)
	group := SnapshotRef{Type: "host", ID: "web1"}
	want := func(method, path string, params map[string]string) {
		t.Helper()
		got := f.last(t)
		if got.Method != method || got.Path != path {
			t.Fatalf("%s %s, want %s %s", got.Method, got.Path, method, path)
		}
		for k, v := range params {
			if got.Params.Get(k) != v {
				t.Errorf("%s %s: %s=%q, want %q (all: %v)", method, path, k, got.Params.Get(k), v, got.Params)
			}
		}
		if len(got.Params) != len(params) {
			t.Errorf("%s %s: parameters %v, want only %v", method, path, got.Params, params)
		}
	}
	snapP := map[string]string{"ns": "team/a", "backup-type": "host", "backup-id": "web1", "backup-time": "1764928800"}
	groupP := map[string]string{"ns": "team/a", "backup-type": "host", "backup-id": "web1"}
	with := func(m map[string]string, kv ...string) map[string]string {
		out := map[string]string{}
		for k, v := range m {
			out[k] = v
		}
		for i := 0; i+1 < len(kv); i += 2 {
			out[kv[i]] = kv[i+1]
		}
		return out
	}

	if err := c.ForgetSnapshot(snap); err != nil {
		t.Fatal(err)
	}
	want("DELETE", "admin/datastore/store1/snapshots", snapP)
	if err := c.ForgetSnapshot(group); err == nil {
		t.Error("forgetting a group as a snapshot was taken")
	}

	if err := c.SetSnapshotNotes(snap, "first line\nmore"); err != nil {
		t.Fatal(err)
	}
	want("PUT", "admin/datastore/store1/notes", with(snapP, "notes", "first line\nmore"))

	if err := c.SetSnapshotProtected(snap, true); err != nil {
		t.Fatal(err)
	}
	want("PUT", "admin/datastore/store1/protected", with(snapP, "protected", "true"))

	if err := c.ForgetGroup(snap); err != nil { // a snapshot's time is dropped
		t.Fatal(err)
	}
	want("DELETE", "admin/datastore/store1/groups", groupP)

	if err := c.ChangeGroupOwner(group, "b@pbs"); err != nil {
		t.Fatal(err)
	}
	want("POST", "admin/datastore/store1/change-owner", with(groupP, "new-owner", "b@pbs"))

	f.answers["POST admin/datastore/store1/move-group"] = `{"data":"UPID:x:move"}`
	if id, err := c.MoveGroup(group, "/other/", false); err != nil || id != "UPID:x:move" {
		t.Fatalf("%q %v", id, err)
	}
	want("POST", "admin/datastore/store1/move-group", with(groupP, "target-ns", "other", "merge-group", "false"))

	if _, err := c.PruneGroupRaw(group, KeepRules{Last: 2, Weekly: 4}, true); err != nil {
		t.Fatal(err)
	}
	want("POST", "admin/datastore/store1/prune", with(groupP, "keep-last", "2", "keep-weekly", "4", "dry-run", "true"))
	if _, err := c.PruneGroupRaw(group, KeepRules{}, true); err != ErrNoKeepRule {
		t.Errorf("a prune with no keep rule: %v", err)
	}

	f.answers["POST admin/datastore/store1/gc"] = `{"data":"UPID:x:gc"}`
	if id, err := c.StartGarbageCollection(); err != nil || id != "UPID:x:gc" {
		t.Fatalf("%q %v", id, err)
	}
	want("POST", "admin/datastore/store1/gc", map[string]string{})

	if err := c.CreateNamespace("/a/b/c/"); err != nil {
		t.Fatal(err)
	}
	want("POST", "admin/datastore/store1/namespace", map[string]string{"name": "c", "parent": "a/b"})
	if err := c.CreateNamespace("top"); err != nil {
		t.Fatal(err)
	}
	want("POST", "admin/datastore/store1/namespace", map[string]string{"name": "top"})
	if err := c.CreateNamespace(""); err == nil {
		t.Error("the root namespace was created")
	}

	if err := c.DeleteNamespace("a/b", true); err != nil {
		t.Fatal(err)
	}
	want("DELETE", "admin/datastore/store1/namespace", map[string]string{"ns": "a/b", "delete-groups": "true"})
	if err := c.DeleteNamespace("a/b", false); err != nil {
		t.Fatal(err)
	}
	want("DELETE", "admin/datastore/store1/namespace", map[string]string{"ns": "a/b"})
	if err := c.DeleteNamespace("/", true); err == nil {
		t.Error("the root namespace was deleted")
	}

	f.answers["POST admin/datastore/store1/move-namespace"] = `{"data":"UPID:x:mvns"}`
	if _, err := c.MoveNamespace("a", "b/a", 2, true, false); err != nil {
		t.Fatal(err)
	}
	want("POST", "admin/datastore/store1/move-namespace", map[string]string{"ns": "a", "target-ns": "b/a", "max-depth": "2", "delete-source": "true", "merge-groups": "false"})

	if _, err := c.ListNamespacesRaw("a", -1); err != nil {
		t.Fatal(err)
	}
	want("GET", "admin/datastore/store1/namespace", map[string]string{"parent": "a"})
	if _, err := c.ListNamespacesRaw("", 0); err != nil {
		t.Fatal(err)
	}
	want("GET", "admin/datastore/store1/namespace", map[string]string{"max-depth": "0"})

	if _, err := c.ListTasksRaw(true, 20, "a@pbs!t"); err != nil {
		t.Fatal(err)
	}
	want("GET", "nodes/localhost/tasks", map[string]string{"running": "false", "start": "0", "limit": "20", "userfilter": "a@pbs!t", "store": "store1"})
	if _, err := c.ListTasksRaw(false, 0, "x"); err == nil {
		t.Error("a limit of 0 was taken")
	}

	if err := c.StopTask("UPID:n:1:2:3:gc:store1:a@pbs:"); err != nil {
		t.Fatal(err)
	}
	want("DELETE", "nodes/localhost/tasks/UPID:n:1:2:3:gc:store1:a@pbs:", map[string]string{})

	if _, err := c.DatastoreStatusRaw(); err != nil {
		t.Fatal(err)
	}
	want("GET", "admin/datastore/store1/status", map[string]string{})

	if _, err := c.SnapshotFilesRaw(snap); err != nil {
		t.Fatal(err)
	}
	want("GET", "admin/datastore/store1/files", snapP)

	if _, err := c.ListSnapshotsRaw(&snap); err != nil { // a group listing, whatever time is given
		t.Fatal(err)
	}
	want("GET", "admin/datastore/store1/snapshots", groupP)
	if _, err := c.ListSnapshotsRaw(nil); err != nil {
		t.Fatal(err)
	}
	want("GET", "admin/datastore/store1/snapshots", map[string]string{"ns": "team/a"})
}

func TestUploadLogSendsAPlainBlob(t *testing.T) {
	f, c := newFakeAdmin(t)
	if err := c.UploadSnapshotLog(snap, []byte("log text"), nil); err != nil {
		t.Fatal(err)
	}
	got := f.last(t)
	if got.Method != "POST" || got.Path != "admin/datastore/store1/upload-backup-log" || got.Params.Get("backup-time") != "1764928800" {
		t.Fatalf("%+v", got)
	}
	data, err := DecodeEncryptedBlob(got.Body, nil, nil)
	if err != nil || string(data) != "log text" {
		t.Fatalf("%q %v", data, err)
	}
}

func TestDownloadSnapshotBlobDecodesIt(t *testing.T) {
	f, c := newFakeAdmin(t)
	blob, _ := EncodeBlob([]byte(`{"backup-type":"host"}`), nil)
	f.answers["GET admin/datastore/store1/download"] = string(blob)
	data, err := c.DownloadSnapshotBlob(snap, "index.json.blob", nil)
	if err != nil || string(data) != `{"backup-type":"host"}` {
		t.Fatalf("%q %v", data, err)
	}
	if got := f.last(t); got.Params.Get("file-name") != "index.json.blob" {
		t.Errorf("file-name %q", got.Params.Get("file-name"))
	}
	if _, err := c.DownloadSnapshotBlob(snap, "root.pxar.didx", nil); err == nil {
		t.Error("an index was taken as a blob")
	}
}

func TestTypedListingsReadTheAnswers(t *testing.T) {
	f, c := newFakeAdmin(t)
	f.answers["GET admin/datastore/store1/snapshots"] = `{"data":[{"backup-type":"host","backup-id":"web1","backup-time":1764928800,"comment":"nightly","protected":true,"size":1234,"owner":"a@pbs!t","verification":{"state":"ok","upid":"U"},"files":[{"filename":"index.json.blob","size":500,"crypt-mode":"none"},{"filename":"root.pxar.didx","crypt-mode":"encrypt"}]}]}`
	snaps, err := c.ListDatastoreSnapshots(nil)
	if err != nil || len(snaps) != 1 {
		t.Fatalf("%v %v", snaps, err)
	}
	s := snaps[0]
	if s.Ref() != snap || !s.Protected || s.Comment != "nightly" || s.Owner != "a@pbs!t" || s.Verification.State != "ok" || len(s.Files) != 2 || s.Files[1].CryptMode != "encrypt" {
		t.Errorf("%+v", s)
	}
	f.answers["GET admin/datastore/store1/groups"] = `{"data":[{"backup-type":"vm","backup-id":"100","last-backup":1764928800,"backup-count":3,"owner":"a@pbs","files":["index.json.blob"]}]}`
	groups, err := c.ListDatastoreGroups()
	if err != nil || len(groups) != 1 || groups[0].BackupCount != 3 || groups[0].Owner != "a@pbs" {
		t.Fatalf("%+v %v", groups, err)
	}
	f.answers["POST admin/datastore/store1/prune"] = `{"data":[{"backup-type":"host","backup-id":"web1","backup-time":1,"keep":true,"protected":true},{"backup-type":"host","backup-id":"web1","backup-time":2,"keep":false}]}`
	items, err := c.PruneGroup(SnapshotRef{Type: "host", ID: "web1"}, KeepRules{Last: 1}, true)
	if err != nil || len(items) != 2 || !items[0].Keep || !items[0].Protected || items[1].Keep {
		t.Fatalf("%+v %v", items, err)
	}
	f.answers["GET admin/datastore/store1/status"] = `{"data":{"total":1000,"used":250,"avail":750}}`
	u, err := c.DatastoreStatus()
	if err != nil || u.Total != 1000 || u.Used != 250 || u.Avail != 750 {
		t.Fatalf("%+v %v", u, err)
	}
	f.answers["GET admin/datastore/store1/namespace"] = `{"data":[{"ns":""},{"ns":"a","comment":"team"}]}`
	nss, err := c.ListNamespaces("", -1)
	if err != nil || len(nss) != 2 || nss[1].NS != "a" || nss[1].Comment != "team" {
		t.Fatalf("%+v %v", nss, err)
	}
	f.answers["GET nodes/localhost/tasks"] = `{"data":[{"upid":"U1","starttime":10,"worker_type":"garbage_collection"},{"upid":"U2","starttime":5,"endtime":9,"status":"OK"}]}`
	tasks, err := c.ListTasks(true, 50, "a@pbs!t")
	if err != nil || len(tasks) != 2 || !tasks[0].Running() || tasks[1].Running() || tasks[0].WorkerType != "garbage_collection" {
		t.Fatalf("%+v %v", tasks, err)
	}
	f.answers["GET admin/datastore/store1/notes"] = `{"data":"line one\nline two"}`
	if n, err := c.SnapshotNotes(snap); err != nil || n != "line one\nline two" {
		t.Fatalf("%q %v", n, err)
	}
	f.answers["GET admin/datastore/store1/protected"] = `{"data":true}`
	if p, err := c.SnapshotProtected(snap); err != nil || !p {
		t.Fatalf("%v %v", p, err)
	}
}

func TestServerRefusalCarriesItsMessage(t *testing.T) {
	f, c := newFakeAdmin(t)
	f.status["DELETE admin/datastore/store1/snapshots"] = 400
	f.answers["DELETE admin/datastore/store1/snapshots"] = `{"message":"cannot remove protected snapshot"}`
	err := c.ForgetSnapshot(snap)
	if err == nil || !strings.Contains(err.Error(), "cannot remove protected snapshot") {
		t.Fatalf("%v", err)
	}
}

func TestFollowTaskWritesTheLogUntilTheTaskEnds(t *testing.T) {
	old := TaskPollInterval
	TaskPollInterval = 10 * time.Millisecond
	defer func() { TaskPollInterval = old }()
	var polls atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/status"):
			if polls.Add(1) < 2 {
				_, _ = io.WriteString(w, `{"data":{"status":"running"}}`)
			} else {
				_, _ = io.WriteString(w, `{"data":{"status":"stopped","exitstatus":"`+r.URL.Query().Get("x")+`unable to read chunk"}}`)
			}
		case strings.HasSuffix(r.URL.Path, "/log"):
			switch r.URL.Query().Get("start") {
			case "0":
				_, _ = io.WriteString(w, `{"data":[{"n":1,"t":"2026-12-05T10:00:00+00:00: starting"}]}`)
			case "2":
				if polls.Load() >= 2 {
					_, _ = io.WriteString(w, `{"data":[{"n":2,"t":"done"}]}`)
					return
				}
				_, _ = io.WriteString(w, `{"data":[]}`)
			default:
				_, _ = io.WriteString(w, `{"data":[]}`)
			}
		}
	}))
	defer srv.Close()
	c := &PBSClient{BaseURL: srv.URL, AuthID: "a@pbs!t", Secret: "s", Insecure: true}
	var out bytes.Buffer
	err := c.FollowTask("UPID:pbs:1", &out)
	if err == nil || !strings.Contains(err.Error(), "unable to read chunk") {
		t.Fatalf("a failed task: %v", err)
	}
	if out.String() != "starting\ndone\n" {
		t.Fatalf("log %q", out.String())
	}
}

func TestTaskStateFailed(t *testing.T) {
	for s, want := range map[TaskState]bool{
		{Status: "running"}:                            false,
		{Status: "stopped", ExitStatus: "OK"}:          false,
		{Status: "stopped", ExitStatus: "WARNINGS: 2"}: false,
		{Status: "stopped", ExitStatus: "some error"}:  true,
	} {
		if s.Failed() != want {
			t.Errorf("%+v: %v", s, s.Failed())
		}
	}
}

func TestRightsFollowTheServersRules(t *testing.T) {
	f, c := newFakeAdmin(t)
	f.answers["GET access/permissions"] = `{"data":{"/datastore/store1":{"Datastore.Audit":true,"Datastore.Backup":false,"Datastore.Prune":true},"/":{"Sys.Audit":true}}}`
	r, err := c.DatastoreRights("team/a")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.last(t).Params.Get("path"); got != "/datastore/store1/team/a" {
		t.Errorf("path %q", got)
	}
	if !r["Datastore.Audit"] || !r["Datastore.Prune"] || !r["Datastore.Backup"] || r["Sys.Audit"] {
		t.Errorf("the rights of the deepest path: %v", r)
	}
	if r.CanModify() || !r.CanSeeStatus() {
		t.Errorf("modify %v status %v", r.CanModify(), r.CanSeeStatus())
	}
	if !r.CanForget("a@pbs!t", "a@pbs!t") || r.CanForget("b@pbs", "a@pbs!t") {
		t.Error("prune right without modify: only the owner may forget")
	}
	full := DatastoreRights{"Datastore.Modify": true}
	if !full.CanForget("b@pbs", "a@pbs!t") || !full.CanEditSnapshot("x", "y") || !full.CanModify() || full.CanUploadLog("x", "y") {
		t.Error("modify rights")
	}
	backup := DatastoreRights{"Datastore.Backup": true}
	if !backup.CanEditSnapshot("a@pbs!t", "a@pbs") || backup.CanEditSnapshot("a@pbs", "a@pbs!t") || !backup.CanUploadLog("a@pbs", "a@pbs") {
		t.Error("a user acts for its tokens' groups, a token not for its user's")
	}
}

func TestOwnsGroup(t *testing.T) {
	for _, c := range []struct {
		owner, auth string
		want        bool
	}{
		{"a@pbs", "a@pbs", true},
		{"a@pbs!t", "a@pbs", true},
		{"a@pbs", "a@pbs!t", false},
		{"a@pbs!u", "a@pbs!t", false},
		{"ab@pbs!t", "a@pbs", false},
		{"", "a@pbs", false},
	} {
		if OwnsGroup(c.owner, c.auth) != c.want {
			t.Errorf("%q by %q: want %v", c.owner, c.auth, c.want)
		}
	}
}
