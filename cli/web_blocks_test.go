package main

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/salvanza/salvanza_client/gui/api"
)

func TestAddrListChange(t *testing.T) {
	run := func(args []string, in []string) ([]string, error) {
		ch, err := addrListChange(args)
		if err != nil {
			return nil, err
		}
		out, err := ch(in)
		return api.NormalAddrList(out), err
	}
	got, err := run([]string{"add", "203.0.113.7/24,192.168.0.9"}, []string{"10.0.0.1"})
	if err != nil || !reflect.DeepEqual(got, []string{"10.0.0.1", "203.0.113.0/24", "192.168.0.9"}) {
		t.Errorf("add: %q %v", got, err)
	}
	if got, err = run([]string{"remove", "10.0.0.1/32"}, []string{"10.0.0.1", "192.168.0.9"}); err != nil || !reflect.DeepEqual(got, []string{"192.168.0.9"}) {
		t.Errorf("remove: %q %v", got, err)
	}
	if _, err = run([]string{"remove", "10.9.9.9"}, []string{"10.0.0.1"}); err == nil {
		t.Error("removing what is not listed worked")
	}
	if got, err = run([]string{"clear"}, []string{"10.0.0.1"}); err != nil || len(got) != 0 {
		t.Errorf("clear: %q %v", got, err)
	}
	for _, bad := range [][]string{{"add"}, {"add", "nonsense"}, {"clear", "x"}, {"frob"}} {
		if _, err := addrListChange(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestPrintBlocks(t *testing.T) {
	until := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	st := &api.WebStatus{Running: true, BlockMinutes: 20, Faillock: &api.WebFaillock{Deny: 3, FailIntervalSeconds: 900, UnlockSeconds: 600},
		Blocks: []api.WebBlock{{Addr: "2001:db8:1:2::/64", Since: until.Add(-20 * time.Minute), Until: until, Reason: "stopped before pam_faillock's lock of the account"}}}
	var b bytes.Buffer
	printBlocks(&b, st)
	out := b.String()
	for _, want := range []string{"pam_faillock:  3 incorrect passwords within 15m0s lock an account for 10m0s", "Block time:    20 minutes (the default)", "2001:db8:1:2::/64 until", "webui unblock"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	st.Blocks, st.Faillock = nil, nil
	b.Reset()
	printBlocks(&b, st)
	if !strings.Contains(b.String(), "Blocked now:   none") || strings.Contains(b.String(), "pam_faillock") {
		t.Errorf("no blocks:\n%s", b.String())
	}
}
