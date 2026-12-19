package webui

import (
	"bytes"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// resetKnownKey forgets the key in memory, as a restart of the service
// does, and puts the one before back after the test.
func resetKnownKey(t *testing.T) {
	t.Helper()
	knownKeyMu.Lock()
	old := knownKeyVal
	knownKeyVal = nil
	knownKeyMu.Unlock()
	t.Cleanup(func() {
		knownKeyMu.Lock()
		knownKeyVal = old
		knownKeyMu.Unlock()
	})
}

// The key is saved (readable by the owner only) and read back after a
// restart, so a cookie signed before the restart is still known.
func TestKnownKeyKeptAcrossRestart(t *testing.T) {
	resetKnownKey(t)
	path := filepath.Join(t.TempDir(), "web-known.key")
	var said []string
	LoadKnownKey(path, func(s string) { said = append(said, s) })
	if len(said) != 0 {
		t.Errorf("first start said %v", said)
	}
	r := newRig(t)
	home := &browser{ip: "10.8.9.1"}
	if w := r.login(home, "admin", "right", false); w.Code != http.StatusOK || home.known == "" {
		t.Fatalf("sign-in: %d %s", w.Code, w.Body)
	}
	before := append([]byte(nil), knownKey()...)
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, before) {
		t.Fatalf("key file %v, err %v", len(data), err)
	}
	if fi, err := os.Stat(path); err != nil {
		t.Fatal(err)
	} else if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("file mode %v", fi.Mode().Perm())
	}
	// Restart: the key in memory is gone, the file brings it back.
	knownKeyMu.Lock()
	knownKeyVal = nil
	knownKeyMu.Unlock()
	LoadKnownKey(path, func(s string) { said = append(said, s) })
	if !bytes.Equal(knownKey(), before) || len(said) != 0 {
		t.Fatalf("key after restart differs (said %v)", said)
	}
	if !r.s.knownBrowser(cookieRequest(home.known), "admin") {
		t.Error("the browser is not known after a restart")
	}
}

// A key file that is not a key is replaced by a new key, saved, with a line
// for the log; cookies signed with the old key are no longer known.
func TestKnownKeyDamagedFileReplaced(t *testing.T) {
	resetKnownKey(t)
	path := filepath.Join(t.TempDir(), "web-known.key")
	if err := os.WriteFile(path, []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	var said []string
	LoadKnownKey(path, func(s string) { said = append(said, s) })
	k := knownKey()
	if len(k) != knownKeySize || len(said) != 1 || !strings.Contains(said[0], "not a key") {
		t.Fatalf("key %d bytes, said %v", len(k), said)
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, k) {
		t.Errorf("new key not saved: %d bytes, %v", len(data), err)
	}
	// No file name: a key for this run only, nothing said.
	resetKnownKey(t)
	said = nil
	LoadKnownKey("", func(s string) { said = append(said, s) })
	if len(knownKey()) != knownKeySize || len(said) != 0 {
		t.Errorf("run only key: said %v", said)
	}
}

// The right password from a known browser clears the account name's count
// and lifts its lock on the web for everyone, but lifts no address block.
func TestKnownBrowserRightPasswordLiftsNameLock(t *testing.T) {
	r, _ := newBlockRig(t, false, "", nil, nil)
	home := &browser{ip: "10.8.0.1"}
	if w := r.login(home, "admin", "right", false); w.Code != http.StatusOK {
		t.Fatalf("sign-in: %d %s", w.Code, w.Body)
	}
	r.do(home, http.MethodPost, "/web/logout", `{}`, nil)
	r.failName(t, "admin", "10.8.1.")
	blocked := netip.MustParseAddr("10.8.2.1")
	r.s.o.Blocks.Add(blocked, time.Hour, "test")
	other := &browser{ip: "10.8.3.1"}
	if w := r.login(other, "admin", "right", false); w.Code != http.StatusTooManyRequests {
		t.Fatalf("name not locked: %d %s", w.Code, w.Body)
	}
	if w := r.login(home, "admin", "right", false); w.Code != http.StatusOK {
		t.Fatalf("known browser: %d %s", w.Code, w.Body)
	}
	r.do(home, http.MethodPost, "/web/logout", `{}`, nil)
	if d := r.s.acct.Wait(acctKey("admin")); d != 0 {
		t.Errorf("name still locked for %s", d)
	}
	if w := r.login(&browser{ip: "10.8.3.2"}, "admin", "right", false); w.Code != http.StatusOK {
		t.Errorf("another browser after the lift: %d %s", w.Code, w.Body)
	}
	if _, on := r.s.o.Blocks.Blocked(blocked); !on {
		t.Error("the right password lifted an address block")
	}
}
