package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// While debug logging is on each request is logged with its method, path,
// caller and answer, never its token, query or body; while it is off
// nothing is.
func TestRequestLog(t *testing.T) {
	var lines []string
	on := true
	SetRequestLog(func() func(string) {
		if !on {
			return nil
		}
		return func(s string) { lines = append(lines, s) }
	})
	t.Cleanup(func() { SetRequestLog(nil) })
	s := NewServer("127.0.0.1:0", &fakeHandler{}, "tok-secret-123", "test")
	h := s.Handler()

	req := httptest.NewRequest(http.MethodPost, "/call/SetDebugLogging?x=query-secret", strings.NewReader(`["body-secret"]`))
	req.Header.Set("X-Salvanza-Token", "tok-secret-123")
	req.Header.Set("User-Agent", "salvanza-tui")
	h.ServeHTTP(httptest.NewRecorder(), req)
	req = httptest.NewRequest(http.MethodGet, "/status", nil)
	h.ServeHTTP(httptest.NewRecorder(), req)

	if len(lines) != 2 {
		t.Fatalf("lines %q", lines)
	}
	if !strings.HasPrefix(lines[0], "[API] POST /call/SetDebugLogging from ") || !strings.Contains(lines[0], "(salvanza-tui)") {
		t.Errorf("first line %q", lines[0])
	}
	if !strings.Contains(lines[1], "GET /status") || !strings.Contains(lines[1], ": 401 in ") {
		t.Errorf("second line %q", lines[1])
	}
	for _, l := range lines {
		for _, secret := range []string{"tok-secret-123", "query-secret", "body-secret"} {
			if strings.Contains(l, secret) {
				t.Errorf("%q in %q", secret, l)
			}
		}
	}
	on = false
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/status", nil))
	if len(lines) != 2 {
		t.Errorf("logged while off: %q", lines)
	}
}
