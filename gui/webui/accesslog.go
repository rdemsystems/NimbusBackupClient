package webui

import (
	"strings"
	"sync"
	"time"
)

// AccessLog writes the web interface's access log: one line per event
// (sign-in, sign-out, failed sign-in, lockout, idle timeout, force-close,
// service start and stop), with the time, account, client address and
// browser. Never a password or a token.
type AccessLog struct {
	mu    sync.Mutex
	write func(line string)
	now   func() time.Time
}

// NewAccessLog writes through write (a rotating log file in the service).
func NewAccessLog(write func(line string)) *AccessLog {
	return &AccessLog{write: write, now: time.Now}
}

// Access log events.
const (
	EventSignIn       = "sign-in"
	EventSignOut      = "sign-out"
	EventSignInFailed = "sign-in-failed"
	EventLockout      = "lockout"
	EventIdleTimeout  = "idle-timeout"
	EventForceClose   = "force-close"
	EventServiceStart = "service-start"
	EventServiceStop  = "service-stop"
	EventWebStart     = "web-start"
	EventWebStop      = "web-stop"
)

// Log writes one event. detail is free text (no secrets).
func (l *AccessLog) Log(event, account, ip, userAgent, detail string) {
	if l == nil || l.write == nil {
		return
	}
	var b strings.Builder
	b.WriteString(l.now().Format("2006-01-02 15:04:05 -0700"))
	b.WriteString(" event=" + event)
	b.WriteString(" account=" + logValue(account, 128))
	b.WriteString(" ip=" + logValue(ip, 64))
	b.WriteString(" agent=" + logValue(userAgent, 200))
	if detail != "" {
		b.WriteString(" detail=" + logValue(detail, 300))
	}
	b.WriteString("\n")
	l.mu.Lock()
	defer l.mu.Unlock()
	l.write(b.String())
}

// logValue quotes s for one log line: control characters (a forged new line)
// and quotes are replaced, and it is cut at max characters.
func logValue(s string, max int) string {
	if s == "" {
		return "-"
	}
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n >= max {
			b.WriteString("...")
			break
		}
		if r < 0x20 || r == 0x7f || r == '"' || r == '\\' {
			r = '?'
		}
		b.WriteRune(r)
		n++
	}
	return `"` + b.String() + `"`
}
