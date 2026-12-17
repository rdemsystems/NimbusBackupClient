package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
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
	if !strings.HasPrefix(lines[0], `[API] POST "/call/SetDebugLogging" from `) || !strings.Contains(lines[0], `("salvanza-tui")`) {
		t.Errorf("first line %q", lines[0])
	}
	if !strings.Contains(lines[1], `GET "/status"`) || !strings.Contains(lines[1], ": 401 in ") {
		t.Errorf("second line %q", lines[1])
	}
	for _, l := range lines {
		for _, secret := range []string{"tok-secret-123", "query-secret", "body-secret"} {
			if strings.Contains(l, secret) {
				t.Errorf("%q in %q", secret, l)
			}
		}
	}
	// A line break in the path or the program name stays in its line.
	req = httptest.NewRequest(http.MethodPost, "/x", nil)
	req.URL.Path = "/x\n[ERROR] [2026-12-17 10:00:00] forged"
	req.Header.Set("User-Agent", "a\nb")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if len(lines) != 3 || strings.Contains(lines[2], "\n") || !strings.Contains(lines[2], `"/x\n[ERROR]`) {
		t.Errorf("injected line %q", lines[2:])
	}
	on = false
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/status", nil))
	if len(lines) != 3 {
		t.Errorf("logged while off: %q", lines)
	}
}

// Answered GETs are counted, a line for them once a minute.
func TestRequestSummary(t *testing.T) {
	s := &requestSummary{}
	t0 := time.Date(2026, 12, 17, 10, 0, 0, 0, time.Local)
	for i := 0; i < 299; i++ {
		if line := s.add("/backup/status", t0.Add(time.Duration(i)*200*time.Millisecond)); line != "" {
			t.Fatalf("a line before the minute: %q", line)
		}
	}
	if line := s.add("/history", t0.Add(30*time.Second)); line != "" {
		t.Fatalf("a line before the minute: %q", line)
	}
	line := s.add("/backup/status", t0.Add(time.Minute))
	if line != `[API] answered GETs since 10:00:00: "/backup/status" 300 times, "/history" 1 times` {
		t.Errorf("line %q", line)
	}
	if line := s.add("/history", t0.Add(61*time.Second)); line != "" {
		t.Errorf("a line straight after: %q", line)
	}
	for i := 0; i < requestSummaryPaths+10; i++ {
		s.add(fmt.Sprintf("/p%d", i), t0.Add(62*time.Second))
	}
	if line := s.add("/history", t0.Add(3*time.Minute)); !strings.Contains(line, `"(other paths)" 11 times`) {
		t.Errorf("many paths: %q", line)
	}
}

// A GET the app polls is not a line of its own while debug logging is on.
func TestRequestLogSkipsPolling(t *testing.T) {
	var lines []string
	SetRequestLog(func() func(string) { return func(s string) { lines = append(lines, s) } })
	t.Cleanup(func() { SetRequestLog(nil) })
	s := NewServer("127.0.0.1:0", &fakeHandler{}, "tok", "test")
	h := s.Handler()
	for i := 0; i < 20; i++ {
		req := httptest.NewRequest(http.MethodGet, "/status", nil)
		req.Header.Set("X-Salvanza-Token", "tok")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
	}
	for _, l := range lines {
		if strings.Contains(l, `GET "/status"`) {
			t.Errorf("a polling GET logged alone: %q", l)
		}
	}
}
