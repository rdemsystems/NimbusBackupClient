package webui

import (
	"net/http"
	"net/netip"
	"testing"
)

// A sign-in with an empty account name or password is answered with what is
// missing and never checked: it counts to no account name, address or known
// browser, so it never warns, locks, pauses or blocks.
func TestEmptyFieldNotCounted(t *testing.T) {
	r, _ := newBlockRig(t, false, "", nil, nil)
	home := &browser{ip: "10.9.0.1"}
	if w := r.login(home, "admin", "right", false); w.Code != http.StatusOK {
		t.Fatalf("sign-in: %d %s", w.Code, w.Body)
	}
	r.do(home, http.MethodPost, "/web/logout", `{}`, nil)
	stranger := &browser{ip: "10.9.0.2"}
	for i := 0; i < 2*lockoutThreshold; i++ {
		for _, b := range []*browser{home, stranger} {
			w := r.login(b, "admin", "", false)
			if m := decode(t, w); w.Code != http.StatusBadRequest || m["error"] != enterPassword || m["field"] != "password" {
				t.Fatalf("empty password %d: %d %v", i, w.Code, m)
			}
			w = r.login(b, "  ", "x", false)
			if m := decode(t, w); w.Code != http.StatusBadRequest || m["error"] != enterAccount || m["field"] != "account" {
				t.Fatalf("empty account %d: %d %v", i, w.Code, m)
			}
		}
	}
	if n := r.s.acct.Count(acctKey("admin")); n != 0 {
		t.Errorf("name count %d", n)
	}
	if _, on := r.s.o.Blocks.Blocked(netip.MustParseAddr("10.9.0.2")); on {
		t.Error("empty fields blocked the address")
	}
	if r.logged(EventSignInFailed) != 0 {
		t.Errorf("empty fields logged as failed sign-ins: %v", r.lines)
	}
	// The counts start from nothing: the first incorrect password has no
	// note, the second warns, and the right one still signs in.
	for i, want := range []any{nil, wantNext} {
		w := r.login(stranger, "admin", "x", false)
		if m := decode(t, w); w.Code != http.StatusUnauthorized || m["warning"] != want {
			t.Fatalf("incorrect %d: %d %v", i, w.Code, m)
		}
	}
	if w := r.login(home, "admin", "right", false); w.Code != http.StatusOK {
		t.Errorf("known browser after empty fields: %d %s", w.Code, w.Body)
	}
}
