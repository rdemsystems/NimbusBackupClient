//go:build linux

package webui

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// faillockRefresh is how often the PAM rules and faillock.conf are read
// again (a change there is seen within this time).
const faillockRefresh = 2 * time.Minute

// systemFaillock reads pam_faillock's state from this computer's files.
type systemFaillock struct {
	read    func(string) ([]byte, error)
	service func() string
	debug   func(string)

	mu   sync.Mutex
	at   time.Time
	cfg  FaillockConfig
	on   bool
	note string
}

// SystemFaillock is the system lock of this computer's PAM sign-in
// (/etc/pam.d/salvanza and what it includes). debug, when set, is told
// when what is found changes.
func SystemFaillock(debug func(string)) FaillockSource {
	return &systemFaillock{read: readLimited, service: pamService, debug: debug}
}

// readLimited reads at most 1 MiB of a file: PAM files, faillock.conf,
// /etc/passwd and tally files are all far smaller.
func readLimited(name string) ([]byte, error) {
	f, err := os.Open(name) // #nosec G304 -- PAM's own files, faillock.conf and tally files: fixed folders, the account name checked by tallyName
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, 1<<20))
}

// Stack reports whether pam_faillock is in the sign-in's rules, read again
// every faillockRefresh.
func (f *systemFaillock) Stack() (FaillockConfig, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.at.IsZero() || time.Since(f.at) >= faillockRefresh {
		f.refreshLocked()
	}
	return f.cfg, f.on
}

func (f *systemFaillock) refreshLocked() {
	f.at = time.Now()
	wasOn, wasCfg := f.on, f.cfg
	f.on, f.cfg = false, faillockDefaults()
	note := ""
	svc := f.service()
	if svc == "" {
		note = "Web interface: no PAM service file, so pam_faillock is not used for the web sign-in"
	} else {
		st, err := findFaillock(f.read, pamDirs, svc)
		cfg, cerr := faillockConfigFor(f.read, st)
		f.cfg = cfg
		// What was read before a problem still counts: a pam_faillock rule
		// found is used, with its settings.
		f.on = st.found && cfg.Deny > 0
		switch {
		case f.on:
			unlock := "until an administrator unlocks it"
			if cfg.UnlockTime > 0 {
				unlock = "for " + cfg.UnlockTime.String()
			}
			note = "Web interface: pam_faillock is in the sign-in's PAM rules (" + strings.Join(st.files, ", ") + "): " +
				strconv.Itoa(cfg.Deny) + " incorrect passwords within " + cfg.FailInterval.String() + " lock an account " + unlock +
				"; a browser that has not signed in here before is stopped before the attempt that would lock it"
		case st.found:
			note = "Web interface: pam_faillock is in the sign-in's PAM rules with deny = 0, so it never locks"
		default:
			note = "Web interface: pam_faillock is not in the sign-in's PAM rules (" + strings.Join(st.files, ", ") + ")"
		}
		if err != nil {
			note += "; the PAM rules could not all be read: " + err.Error()
			// A rule found before is not dropped because a file cannot be
			// read now.
			if !f.on && wasOn {
				f.on, f.cfg = true, wasCfg
				note += "; pam_faillock as found before is still used"
			}
		}
		if cerr != nil {
			note += "; faillock's settings could not be read, its defaults are used: " + cerr.Error()
		}
	}
	if note != f.note {
		f.note = note
		if f.debug != nil {
			f.debug(note)
		}
	}
}

// tallyName reports whether account can be a tally file's name: no
// slashes, NUL or other control characters, not . or ..
func tallyName(account string) bool {
	return validPAMName(account) && account != "." && account != ".."
}

// Account reads the account's tally file.
func (f *systemFaillock) Account(account string, _ time.Time) FaillockState {
	cfg, on := f.Stack()
	if !on {
		return FaillockState{}
	}
	account = strings.TrimSpace(account)
	if root := f.isRoot(account); root && !cfg.EvenDenyRoot {
		return FaillockState{Config: cfg}
	} else if root && cfg.RootUnlockSet {
		cfg.UnlockTime = cfg.RootUnlockTime
	}
	st := FaillockState{Active: true, Config: cfg}
	if !tallyName(account) {
		return st
	}
	b, err := f.read(cfg.Dir + "/" + account)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		st.Known = true
	case err == nil:
		st.Known, st.Recorded, st.Times = true, true, parseTally(b)
	}
	return st
}

// isRoot reports whether account is root, or another name for uid 0 in
// /etc/passwd: pam_faillock leaves those out unless even_deny_root is set.
func (f *systemFaillock) isRoot(account string) bool {
	if account == "root" {
		return true
	}
	b, err := f.read("/etc/passwd")
	if err != nil {
		return false
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		fields := strings.Split(sc.Text(), ":")
		if len(fields) >= 3 && fields[0] == account {
			return fields[2] == "0"
		}
	}
	return false
}
