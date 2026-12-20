package webui

import (
	"fmt"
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
	// secrets are the passwords the service knows (SetSecrets), taken out
	// of every detail and field before a line is written.
	secrets func() []string
}

// NewAccessLog writes through write (a rotating log file in the service).
func NewAccessLog(write func(line string)) *AccessLog {
	return &AccessLog{write: write, now: time.Now}
}

// SetSecrets gives the log the service's own secrets (its servers' tokens
// and passwords, the mail password, the encryption key passphrases), read
// at each line, so a command that holds one is logged without it (Scrub).
func (l *AccessLog) SetSecrets(f func() []string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.secrets = f
	l.mu.Unlock()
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
	// A password typed again for one call (a Backup Set's commands), and
	// the change it allowed.
	EventConfirm       = "password-confirmed"
	EventConfirmFailed = "confirm-failed"
	EventCommands      = "commands-changed"
	// An address not on the allow list (Options.Allow), and the warning
	// that a container's network hides the browsers' addresses.
	EventRefused    = "address-refused"
	EventNATWarning = "nat-warning"
	// An address blocked after repeated incorrect passwords (BlockList),
	// and the end of a block (its time is up, or an administrator lifted
	// it).
	EventBlocked   = "address-blocked"
	EventUnblocked = "address-unblocked"
	// Files written from the page: a restore started or stopped, an
	// undelete, a roll back, its undo, the deletion of what a roll back
	// kept, and a folder made in the folder browser. Each with who, from
	// where, which Backup Set or backup, which snapshot, and where to.
	EventRestore         = "restore"
	EventRestoreStop     = "restore-stop"
	EventUndelete        = "undelete"
	EventRollback        = "rollback"
	EventRollbackUndo    = "rollback-undo"
	EventRollbackDeleted = "rollback-copies-deleted"
	EventFolderCreated   = "folder-created"
	EventShareLogin      = "share-login-saved"
	// A Proxmox Backup Server added, changed, removed, made the default or
	// given a pinned certificate, and an encryption key made, locked down or
	// shown as a paper key from the page: with the server's name, address
	// and user, or the key's file, never a password, token or key.
	EventServerChanged = "pbs-server-changed"
	EventKeyChanged    = "encryption-key"
)

// Log writes one event. detail is free text (no secrets); fields are more
// name and value pairs, each written as name="value" (a Backup Set's
// commands, for example). The detail and the values go through Scrub with
// the service's secrets.
func (l *AccessLog) Log(event, account, ip, userAgent, detail string, fields ...string) {
	l.logScrubbed(nil, event, account, ip, userAgent, detail, fields...)
}

// logScrubbed is Log with more secrets to take out (extra: the password
// typed again for this call).
func (l *AccessLog) logScrubbed(extra []string, event, account, ip, userAgent, detail string, fields ...string) {
	if l == nil || l.write == nil {
		return
	}
	l.mu.Lock()
	secretsOf := l.secrets
	l.mu.Unlock()
	secrets := extra
	if secretsOf != nil {
		secrets = append(append([]string(nil), extra...), secretsOf()...)
	}
	detail = Scrub(detail, secrets)
	fields = append([]string(nil), fields...)
	for i := 1; i < len(fields); i += 2 {
		fields[i] = Scrub(fields[i], secrets)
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
	for i := 0; i+1 < len(fields); i += 2 {
		// Long enough for a Backup Set's command, logged in full.
		b.WriteString(" " + fieldName(fields[i]) + "=" + logValue(fields[i+1], 4000))
	}
	b.WriteString("\n")
	l.mu.Lock()
	defer l.mu.Unlock()
	l.write(b.String())
}

// fieldName keeps a field's name to letters, digits and _ (it is not quoted).
func fieldName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "field"
	}
	return b.String()
}

// logValue quotes s for one log line, cut at max characters: a quote and a
// backslash are escaped with a backslash, so a command's Windows path reads
// as typed, and control characters (a forged new line) and the Unicode line
// separators are written as \xNN or \uNNNN.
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
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r == 0x85 || r == 0x2028 || r == 0x2029:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
		n++
	}
	return `"` + b.String() + `"`
}
