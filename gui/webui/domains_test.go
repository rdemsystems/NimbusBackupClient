package webui

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func fakeRun(answers map[string]string) func(string, ...string) (string, error) {
	return func(name string, args ...string) (string, error) {
		if out, ok := answers[name+" "+strings.Join(args, " ")]; ok {
			return out, nil
		}
		return "", errors.New("exit status 1")
	}
}

func TestWinbindDomains(t *testing.T) {
	run := fakeRun(map[string]string{
		"wbinfo --own-domain": "PBSTEST\n",
		"wbinfo -m":           "BUILTIN\nPBSTEST-ADC-WB\nPBSTEST\nPARTNER\n",
		"wbinfo -D PBSTEST":   "Name              : PBSTEST\nAlt_Name          : pbstest.internal\nSID               : S-1-5-21-1\n",
		"wbinfo -D PARTNER":   "Name              : PARTNER\nAlt_Name          : corp.partner.example\n",
		"wbinfo -D BUILTIN":   "Name              : BUILTIN\nAlt_Name          : \n",
	})
	got := WinbindDomains(run)
	if len(got) != 2 || got["pbstest"] != "pbstest.internal" || got["partner"] != "corp.partner.example" {
		t.Errorf("WinbindDomains: %v", got)
	}
	if got := WinbindDomains(fakeRun(nil)); len(got) != 0 {
		t.Errorf("no winbind: %v", got)
	}
}

func TestMacDomains(t *testing.T) {
	show := "Active Directory Forest          = pbstest.internal\nActive Directory Domain          = pbstest.internal\nComputer Account                 = pbstest-mac$\n"
	got := MacDomains(fakeRun(map[string]string{"dsconfigad -show": show, "dscl localhost -list /Active Directory": "PBSTEST\n"}))
	if len(got) != 1 || got["pbstest"] != "pbstest.internal" {
		t.Errorf("MacDomains: %v", got)
	}
	// Two nodes: which short name is the bound domain's is not known.
	if got := MacDomains(fakeRun(map[string]string{"dsconfigad -show": show, "dscl localhost -list /Active Directory": "PBSTEST\nOTHER\n"})); len(got) != 0 {
		t.Errorf("two nodes: %v", got)
	}
	if got := MacDomains(fakeRun(nil)); len(got) != 0 {
		t.Errorf("not bound: %v", got)
	}
	// Bound to a child domain: the node may carry the forest's name.
	child := "Active Directory Forest          = corp.example\nActive Directory Domain          = emea.corp.example\n"
	if got := MacDomains(fakeRun(map[string]string{"dsconfigad -show": child, "dscl localhost -list /Active Directory": "CORP\n"})); len(got) != 0 {
		t.Errorf("child domain: %v", got)
	}
}

func TestResolveGroupGID(t *testing.T) {
	run := fakeRun(map[string]string{
		`getent group -- PBSTEST\Salvanza Admins`: "salvanza admins@pbstest.internal:*:1868801110:alice\n",
		"getent group -- broken":                  "broken:*:x:\n",
	})
	if gid, ok := ResolveGroupGID(run, `PBSTEST\Salvanza Admins`); !ok || gid != 1868801110 {
		t.Errorf("resolved: %d %v", gid, ok)
	}
	for _, name := range []string{"", "-x", "27", "broken", "nobody"} {
		if _, ok := ResolveGroupGID(run, name); ok {
			t.Errorf("%q resolved", name)
		}
	}
}

func TestDomainCache(t *testing.T) {
	// The first get waits for the first read; later ones use the copy.
	var n atomic.Int32
	c := &domainCache{read: func(context.Context) map[string]string {
		n.Add(1)
		return map[string]string{"pbstest": "pbstest.internal"}
	}}
	if m := c.get(); m["pbstest"] != "pbstest.internal" {
		t.Errorf("first: %v", m)
	}
	c.get()
	if n.Load() != 1 {
		t.Errorf("read %d times", n.Load())
	}

	// A stale copy is served at once while a slow read runs in the
	// background, and the lock is free meanwhile.
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	c.read = func(context.Context) map[string]string {
		started <- struct{}{}
		<-release
		return map[string]string{"new": "new.example"}
	}
	c.mu.Lock()
	c.due = time.Now().Add(-time.Second)
	c.mu.Unlock()
	t0 := time.Now()
	if m := c.get(); m["pbstest"] != "pbstest.internal" {
		t.Errorf("stale copy not served: %v", m)
	}
	<-started
	if m := c.get(); m["pbstest"] != "pbstest.internal" || time.Since(t0) > time.Second {
		t.Errorf("waited for the background read: %v", m)
	}
	close(release)
	waitFor(t, func() bool { return c.get()["new"] == "new.example" })

	// A read that runs past the limit keeps the last good copy.
	c.mu.Lock()
	c.limit = 50 * time.Millisecond
	c.mu.Unlock()
	c.read = func(ctx context.Context) map[string]string {
		<-ctx.Done()
		return map[string]string{}
	}
	c.mu.Lock()
	c.due = time.Now().Add(-time.Second)
	c.mu.Unlock()
	c.get()
	waitFor(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.done == nil
	})
	if m := c.get(); m["new"] != "new.example" {
		t.Errorf("timed out read replaced the copy: %v", m)
	}

	// Nothing read yet and the read hangs: the first get waits no longer
	// than the limit (and a second), then gets an empty map.
	hang := make(chan struct{})
	defer close(hang)
	c2 := &domainCache{limit: 50 * time.Millisecond, read: func(context.Context) map[string]string { <-hang; return nil }}
	t0 = time.Now()
	if m := c2.get(); m == nil || len(m) != 0 {
		t.Errorf("hung first read: %v", m)
	}
	if d := time.Since(t0); d > 3*time.Second {
		t.Errorf("first get waited %s", d)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not met in 2 s")
}
