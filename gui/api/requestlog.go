package api

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// The API's requests in the service's debug log: method, path, caller,
// answer code and time taken. Never a body, a query or a header value other
// than the caller's program name (User-Agent): those can hold settings and
// secrets.

var (
	requestLogMu sync.RWMutex
	requestLog   func() func(msg string)
)

// SetRequestLog sets where the requests are logged: f returns the function
// to log one with while debug logging is on, nil while it is off (the
// request is then not looked at at all).
func SetRequestLog(f func() func(msg string)) {
	requestLogMu.Lock()
	requestLog = f
	requestLogMu.Unlock()
}

func currentRequestLog() func(string) {
	requestLogMu.RLock()
	f := requestLog
	requestLogMu.RUnlock()
	if f == nil {
		return nil
	}
	return f()
}

// statusRecorder keeps the answer's status code.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the connection (the log
// answers set their own write deadline).
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// requestSummaryEvery is how often the answered GETs are summed up in one
// line: an app asks for the backup status five times a second.
const requestSummaryEvery = time.Minute

// requestSummaryPaths is how many paths a summary counts apart; the rest
// are counted together.
const requestSummaryPaths = 50

// requestSummary counts the answered GETs since its last line.
type requestSummary struct {
	mu     sync.Mutex
	since  time.Time
	counts map[string]int
}

var getSummary = &requestSummary{}

// add counts one answered GET of path; once requestSummaryEvery has passed
// since the last line, it returns the line for them all (else "").
func (s *requestSummary) add(path string, now time.Time) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.counts == nil {
		s.counts = map[string]int{}
		s.since = now
	}
	if _, ok := s.counts[path]; !ok && len(s.counts) >= requestSummaryPaths {
		path = "(other paths)"
	}
	s.counts[path]++
	if now.Sub(s.since) < requestSummaryEvery {
		return ""
	}
	paths := make([]string, 0, len(s.counts))
	for p := range s.counts {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var b strings.Builder
	fmt.Fprintf(&b, "[API] answered GETs since %s:", s.since.Format("15:04:05"))
	for i, p := range paths {
		sep := ","
		if i == 0 {
			sep = ""
		}
		fmt.Fprintf(&b, "%s %q %d times", sep, p, s.counts[p])
	}
	s.counts = nil
	return b.String()
}

// logRequests logs each request next answers, while SetRequestLog's
// function gives a logger. A GET answered with 2xx or 304 (the app's and
// the text window's polling) is only counted, the counts logged once a
// minute (with the next request after it); every other request has a line
// of its own. The path and the caller's program name are quoted: they are
// the caller's, and a line break in them must not start a line of its own.
func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		logf := currentRequestLog()
		if logf == nil {
			next.ServeHTTP(w, r)
			return
		}
		rec := &statusRecorder{ResponseWriter: w}
		start := time.Now()
		next.ServeHTTP(rec, r)
		if rec.status == 0 {
			rec.status = http.StatusOK
		}
		if r.Method == http.MethodGet && (rec.status/100 == 2 || rec.status == http.StatusNotModified) {
			if line := getSummary.add(r.URL.Path, time.Now()); line != "" {
				logf(line)
			}
			return
		}
		caller := r.UserAgent()
		if caller == "" {
			caller = "no program name"
		}
		if len(caller) > 80 {
			caller = caller[:80]
		}
		logf(fmt.Sprintf("[API] %s %q from %s (%q): %d in %s", r.Method, r.URL.Path, r.RemoteAddr, caller,
			rec.status, time.Since(start).Round(time.Millisecond)))
	})
}
