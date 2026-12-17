package webui

import (
	"bufio"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"
)

// serveReal serves the rig on a real 127.0.0.1 port with the self-signed
// certificate, as the service does.
func serveReal(t *testing.T, r *rig, allow func(netip.Addr) bool) string {
	t.Helper()
	cfg, _, err := SelfSignedTLS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r.s.o.TLS = cfg
	r.s.o.Allow = allow
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.s.ServeListener(ln); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.s.Close)
	return ln.Addr().String()
}

// plainGet sends one plain HTTP request and returns the status line and the
// Location header.
func plainGet(t *testing.T, addr, req string) (string, string) {
	t.Helper()
	c, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(c, req); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	return resp.Status, resp.Header.Get("Location")
}

func TestPlainHTTPRedirects(t *testing.T) {
	r := newRig(t)
	addr := serveReal(t, r, func(ip netip.Addr) bool { return ip.IsLoopback() })
	_, port, _ := net.SplitHostPort(addr)

	cases := []struct{ name, host, path, want string }{
		{"name and port", "polaris:" + port, "/web/login?x=1", "https://polaris:" + port + "/web/login?x=1"},
		{"address", "192.168.0.15:" + port, "/", "https://192.168.0.15:" + port + "/"},
		{"no port keeps this one", "polaris", "/a", "https://polaris:" + port + "/a"},
		{"ipv6", "[fd00::1]:" + port, "/", "https://[fd00::1]:" + port + "/"},
		{"odd host falls back to this address", "evil.example/x", "/", "https://" + addr + "/"},
		{"userinfo host falls back", "a@evil.example", "/", "https://" + addr + "/"},
		{"absolute form goes to this address", "polaris:" + port, "http://elsewhere.example/p?q", "https://" + addr + "/p?q"},
	}
	for _, c := range cases {
		status, loc := plainGet(t, addr, "GET "+c.path+" HTTP/1.1\r\nHost: "+c.host+"\r\n\r\n")
		if !strings.HasPrefix(status, "308") || loc != c.want {
			t.Errorf("%s: got %q %q, want 308 %q", c.name, status, loc, c.want)
		}
	}

	// Not HTTP at all: a plain refusal, no redirect.
	if status, loc := plainGet(t, addr, "hello\r\n\r\n"); !strings.HasPrefix(status, "400") || loc != "" {
		t.Errorf("garbage: %q %q", status, loc)
	}

	// HTTPS on the same port is unchanged.
	cl := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	resp, err := cl.Get("https://" + addr + "/web/login")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("https sign-in page: %d", resp.StatusCode)
	}
}

func TestPlainHTTPRefusedOffAllowList(t *testing.T) {
	r := newRig(t)
	addr := serveReal(t, r, func(netip.Addr) bool { return false })
	status, loc := plainGet(t, addr, "GET / HTTP/1.1\r\nHost: polaris\r\n\r\n")
	if !strings.HasPrefix(status, "403") || loc != "" {
		t.Fatalf("off the allow list: %q %q, want 403 and no redirect", status, loc)
	}
	if r.logged(EventRefused) != 1 {
		t.Fatalf("refusal not logged once: %v", r.lines)
	}
}

// A connection that never sends anything is closed after sniffTimeout and
// does not hold up the next one.
func TestSilentConnectionDoesNotBlock(t *testing.T) {
	old := sniffTimeout
	sniffTimeout = 300 * time.Millisecond
	t.Cleanup(func() { sniffTimeout = old })
	r := newRig(t)
	addr := serveReal(t, r, nil)
	idle, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = idle.Close() }()
	if status, _ := plainGet(t, addr, "GET / HTTP/1.1\r\nHost: polaris\r\n\r\n"); !strings.HasPrefix(status, "308") {
		t.Fatalf("second connection: %q", status)
	}
	_ = idle.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := idle.Read(make([]byte, 1)); err == nil {
		t.Fatal("idle connection still open")
	}
}
