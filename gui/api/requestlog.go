package api

import (
	"fmt"
	"net/http"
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

// logRequests logs each request next answers, while SetRequestLog's
// function gives a logger.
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
		caller := r.UserAgent()
		if caller == "" {
			caller = "no program name"
		}
		if len(caller) > 80 {
			caller = caller[:80]
		}
		logf(fmt.Sprintf("[API] %s %s from %s (%s): %d in %s", r.Method, r.URL.Path, r.RemoteAddr, caller,
			rec.status, time.Since(start).Round(time.Millisecond)))
	})
}
