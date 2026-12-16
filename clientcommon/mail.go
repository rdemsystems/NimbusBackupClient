package clientcommon

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net/mail"
	"net/smtp"
	"strings"
	"text/template"
	"time"
)

type unencryptedAuth struct {
	smtp.Auth
}

func (a unencryptedAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	s := *server
	s.TLS = true
	return a.Auth.Start(&s)
}

// SetupMailClient connects to the mail server and logs in. An empty username
// means a relay that takes mail without a login (often on port 25, inside a
// network): then no login is attempted, and there is no password to protect
// on an unencrypted connection (tizbac/proxmoxbackupclient_go#74).
func SetupMailClient(host, port, username, password string, allowInsecure bool) (*smtp.Client, error) {
	var auth smtp.Auth
	if username != "" {
		auth = smtp.PlainAuth("", username, password, host)
		if port == "25" {
			if !allowInsecure {
				return nil, errors.New("sending plain password over unencrypted connection")
			}
			auth = unencryptedAuth{auth}
		}
	}

	var tlsconfig *tls.Config
	if port != "25" {
		// TLS config
		tlsconfig = &tls.Config{
			InsecureSkipVerify: allowInsecure,
			ServerName:         host,
		}
	}

	servername := host + ":" + port

	var c *smtp.Client
	var err error
	if port == "465" {
		// Here is the key, you need to call tls.Dial instead of smtp.Dial
		// for smtp servers running on 465 that require an ssl connection
		// from the very beginning (no starttls)
		conn, err := tls.Dial("tcp", servername, tlsconfig)
		if err != nil {
			return nil, err
		}

		c, err = smtp.NewClient(conn, host)
		if err != nil {
			return nil, err
		}
	} else {
		c, err = smtp.Dial(servername)
		if err != nil {
			return nil, err
		}
		if port == "587" {
			if err := c.StartTLS(tlsconfig); err != nil {
				return nil, fmt.Errorf("starttls failed: %w", err)
			}
		}
	}

	if auth != nil {
		if err = c.Auth(auth); err != nil {
			return nil, err
		}
	}

	return c, nil
}

func SendMail(from, to, subject, body string, c *smtp.Client) error {
	// Setup headers
	headers := make(map[string]string)
	headers["From"] = from
	recipients := strings.Split(to, ",")
	recipientsStr := make([]string, 0)
	for i := range recipients {
		if a, err := mail.ParseAddress(strings.TrimSpace(recipients[i])); err == nil {
			recipientsStr = append(recipientsStr, a.String())
		} else {
			recipientsStr = append(recipientsStr, fmt.Sprintf("<%s>", strings.TrimSpace(recipients[i])))
		}
	}
	headers["To"] = strings.Join(recipientsStr, ",")
	headers["Subject"] = subject

	// Setup message
	message := ""
	for k, v := range headers {
		message += fmt.Sprintf("%s: %s\r\n", k, v)
	}
	message += "\r\n" + body

	// To && From. The envelope takes bare addresses: "Backups <b@example.com>"
	// as MAIL FROM is a syntax error to strict servers such as Gmail's (555
	// 5.5.2, tizbac/proxmoxbackupclient_go#63). The headers keep the names.
	if err := c.Mail(envelopeAddress(from)); err != nil {
		return err
	}

	// SMTP requires one RCPT TO per recipient; a single comma-joined RCPT is
	// rejected by compliant servers, breaking multi-recipient notifications.
	for _, r := range recipients {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		if err := c.Rcpt(envelopeAddress(r)); err != nil {
			return err
		}
	}

	// Data
	w, err := c.Data()
	if err != nil {
		return err
	}

	_, err = w.Write([]byte(message))
	if err != nil {
		return err
	}

	err = w.Close()
	if err != nil {
		return err
	}

	return nil
}

// envelopeAddress is the bare address in "Name <addr>" or "<addr>", for MAIL
// FROM and RCPT TO; anything it cannot read is used as given.
func envelopeAddress(s string) string {
	s = strings.TrimSpace(s)
	if a, err := mail.ParseAddress(s); err == nil {
		return a.Address
	}
	return s
}

// MailFailedNote is added to a snapshot's PBS comment when its notification
// e-mail could not be sent, so the problem shows in the PBS web UI too and
// not only in the run's own output.
const MailFailedNote = "Error sending notification email, check client mail configuration."

type MailCtx struct {
	NewChunks    uint64
	ReusedChunks uint64
	Datastore    string
	Error        error
	// ReadErrors holds files/directories that could not be read and were
	// skipped. A run with read errors committed a snapshot but its contents
	// are incomplete, so it is reported as "Partial", never "Success".
	ReadErrors []string
	Hostname   string
	StartTime  time.Time
	EndTime    time.Time
}

func (m *MailCtx) Duration() time.Duration {
	return m.EndTime.Sub(m.StartTime)
}

func (m *MailCtx) FromattedDuration() string {
	return m.Duration().String()
}

func (m *MailCtx) ErrorStr() string {
	if m.Error != nil {
		return m.Error.Error()
	}
	return ""
}

func (m *MailCtx) ReadErrorCount() int {
	return len(m.ReadErrors)
}

// Partial reports a run that committed a snapshot but skipped unreadable files.
func (m *MailCtx) Partial() bool {
	return m.Error == nil && len(m.ReadErrors) > 0
}

func (m *MailCtx) Success() bool {
	return m.Error == nil && len(m.ReadErrors) == 0
}

func (m *MailCtx) Status() string {
	if m.Error != nil {
		return "Failed"
	}
	if len(m.ReadErrors) > 0 {
		return "Partial"
	}
	return "Success"
}

// The values of -mail-on, and of "on" in a config file's smtp block or in
// one of its mails: which runs a report is sent for (issue #183). Empty is
// MailOnAlways, what every version before it did, so a config file or a
// command line without it works as before.
const (
	MailOnAlways  = "always"
	MailOnFailure = "failure"
	MailOnSuccess = "success"
)

// MailNotWantedNote is printed when the mail settings ask for no report of
// this run's result (-mail-on), so a missing mail is not taken for a fault.
const MailNotWantedNote = "No notification e-mail: the mail settings (-mail-on) do not ask for one when a run ends like this."

// MailOnFlagHelp is -mail-on's help in both backup commands.
const MailOnFlagHelp = "mail notification system: which runs a report is sent for: always (the default), failure (runs that failed or could not read everything) or success (runs that did not fail, those that could not read everything included). Needs the other mail settings; given here, it applies to every recipient, over any \"on\" in the config file"

// MailOnProblem says what is wrong with an "on" value, or "". where names
// it in the message: "smtp" (where -mail-on goes too) or "smtp: mails[1]".
func MailOnProblem(where, on string) string {
	switch on {
	case "", MailOnAlways, MailOnFailure, MailOnSuccess:
		return ""
	}
	return fmt.Sprintf(`%s: "on" is %q: use always, failure or success`, where, on)
}

// MailOnFor is the "on" that applies to one from and to pair: its own when
// set, otherwise the smtp block's. A -mail-on flag clears every pair's own
// value when the settings are read, so the command line wins.
func MailOnFor(pair, block string) string {
	if pair != "" {
		return pair
	}
	return block
}

// MailWanted says whether a run's report goes out under on. A partial run
// (the snapshot saved, some files or sectors unreadable) goes out under
// failure and under success alike, so it is never left out. Unlike the app,
// which sends a set's run with warnings to one of its two addresses only,
// a partial run goes to every pair that wants it. success is a run that did
// not fail: a run of several folders where one failed has an Error, so it is
// a failure even though the others saved their snapshots.
func MailWanted(on string, m *MailCtx) bool {
	switch on {
	case MailOnFailure:
		return !m.Success()
	case MailOnSuccess:
		return m.Error == nil
	}
	return true
}

func (m *MailCtx) BuildStr(txt string) (string, error) {
	tmpl, err := template.New("mail").Parse(txt)
	if err != nil {
		return "", err
	}
	strBuff := &strings.Builder{}
	err = tmpl.Execute(strBuff, m)
	return strBuff.String(), err
}
