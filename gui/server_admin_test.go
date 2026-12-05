package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"pbscommon"
)

func TestSortNamespacesPutsTheRootFirstAndChildrenAfterParents(t *testing.T) {
	got := sortNamespaces([]pbscommon.NamespaceInfo{{NS: "b"}, {NS: "a/x"}, {NS: "a"}})
	var names []string
	for _, n := range got {
		names = append(names, n.NS)
	}
	if strings.Join(names, ",") != ",a,a/x,b" {
		t.Errorf("order %q", names)
	}
	got = sortNamespaces([]pbscommon.NamespaceInfo{{NS: "z"}, {NS: ""}})
	if len(got) != 2 || got[0].NS != "" {
		t.Errorf("a listed root is kept once, first: %+v", got)
	}
}

func TestBlobSaveName(t *testing.T) {
	if n := blobSaveName("web/1:x", 1764928800, "client.log.blob"); n != "web_1_x-20251205-100000-client.log" {
		t.Errorf("%q", n)
	}
	if n := blobSaveName("pc", 1764928800, "index.json.blob"); n != "pc-20251205-100000-index.json" {
		t.Errorf("%q", n)
	}
}

func TestLoginOfAndClientNamespace(t *testing.T) {
	if loginOf(&Config{AuthID: "a@pbs!t", Username: "u@pam"}) != "a@pbs!t" || loginOf(&Config{Username: "u@pam"}) != "u@pam" {
		t.Error("loginOf")
	}
	c := adminClientFor(&Config{BaseURL: "https://x:8007", Datastore: "s", Namespace: "own", CertFingerprint: "aa"}, "/other/ns/")
	if c.Namespace != "other/ns" || c.Datastore != "s" || !c.Insecure {
		t.Errorf("%+v", c)
	}
	if adminClientFor(&Config{Namespace: "own"}, "").Namespace != "" {
		t.Error("the root namespace is \"\", not the server's own")
	}
}

// fakeAdminPBS answers the calls the Manage page makes for its rights and a task log.
func fakeAdminPBS(t *testing.T, answers map[string]string) *pbscommon.PBSClient {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api2/json/")
		if p := r.URL.Query().Get("path"); p != "" {
			key += "?" + p
		}
		if s := r.URL.Query().Get("start"); s != "" {
			key += "@" + s
		}
		ans, ok := answers[key]
		if !ok {
			ans = `{"data":null}`
		}
		_, _ = io.WriteString(w, ans)
	}))
	t.Cleanup(srv.Close)
	return &pbscommon.PBSClient{BaseURL: srv.URL, AuthID: "a@pbs!t", Secret: "s", Insecure: true, Datastore: "store1"}
}

func TestAdminRightsReadTheNamespaceAndItsParent(t *testing.T) {
	c := fakeAdminPBS(t, map[string]string{
		"GET access/permissions?/datastore/store1/team/a": `{"data":{"/datastore/store1/team/a":{"Datastore.Modify":true,"Datastore.Read":true}}}`,
		"GET access/permissions?/datastore/store1/team":   `{"data":{"/datastore/store1/team":{"Datastore.Audit":true}}}`,
	})
	r := adminRights(c, "a@pbs!t", "team/a")
	if !r.Known || !r.Modify || !r.Read || r.Backup || r.ParentOK || r.Login != "a@pbs!t" {
		t.Errorf("%+v", r)
	}
	bad := fakeAdminPBS(t, map[string]string{})
	bad.BaseURL = "https://127.0.0.1:1"
	if r := adminRights(bad, "x", ""); r.Known || r.Error == "" {
		t.Errorf("an unreachable server: %+v", r)
	}
}

func TestTaskLogPartFollowsFromWhereItStopped(t *testing.T) {
	c := fakeAdminPBS(t, map[string]string{
		"GET nodes/localhost/tasks/U1/status": `{"data":{"status":"stopped","exitstatus":"OK"}}`,
		"GET nodes/localhost/tasks/U1/log@0":  `{"data":[{"n":1,"t":"one"},{"n":2,"t":"two"}]}`,
		"GET nodes/localhost/tasks/U1/log@3":  `{"data":[]}`,
		"GET nodes/localhost/tasks/U2/status": `{"data":{"status":"stopped","exitstatus":"chunk missing"}}`,
		"GET nodes/localhost/tasks/U2/log@0":  `{"data":[]}`,
		"GET nodes/localhost/tasks/U3/status": `{"data":{"status":"running"}}`,
		"GET nodes/localhost/tasks/U3/log@0":  `{"data":[]}`,
	})
	p, err := taskLogPart(c, "U1", 0)
	if err != nil || strings.Join(p.Lines, "|") != "one|two" || p.Next != 3 || p.Running || p.Failed {
		t.Fatalf("%+v %v", p, err)
	}
	p, err = taskLogPart(c, "U1", 3)
	if err != nil || len(p.Lines) != 0 || p.Next != 3 {
		t.Fatalf("again: %+v %v", p, err)
	}
	if p, _ := taskLogPart(c, "U2", 0); !p.Failed || p.ExitStatus != "chunk missing" {
		t.Errorf("a failed task: %+v", p)
	}
	if p, _ := taskLogPart(c, "U3", 0); !p.Running {
		t.Errorf("a running task: %+v", p)
	}
}
