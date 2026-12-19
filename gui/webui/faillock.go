package webui

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

// pam_faillock (Linux) locks an account for every way in (ssh, the
// console, sudo) after deny incorrect passwords within fail_interval, for
// unlock_time. The web sign-in goes through the same PAM rules, so the
// service reads faillock's settings and its count for the account before
// each check, and never lets a browser that has not signed in here before
// make the attempt that locks it (Server.faillockGate). These are the parts
// that read faillock's files; faillock_linux.go finds them on the system.

// FaillockConfig is pam_faillock's settings as the PAM rules use them.
type FaillockConfig struct {
	// Deny is how many incorrect passwords lock the account (0: never).
	Deny int
	// FailInterval is the time the incorrect passwords must fall within.
	FailInterval time.Duration
	// UnlockTime is how long the lock lasts (0: until an administrator
	// lifts it with faillock --reset).
	UnlockTime time.Duration
	// EvenDenyRoot: root is locked too (by default it never is).
	EvenDenyRoot bool
	// RootUnlockTime is how long root's lock lasts, when RootUnlockSet
	// (root_unlock_time; otherwise UnlockTime).
	RootUnlockTime time.Duration
	RootUnlockSet  bool
	// Dir is the folder of the tally files, one per account.
	Dir string
}

// faillockDefaults are pam_faillock's own defaults.
func faillockDefaults() FaillockConfig {
	return FaillockConfig{Deny: 3, FailInterval: 900 * time.Second, UnlockTime: 600 * time.Second, Dir: "/var/run/faillock"}
}

// faillockConfPath is where pam_faillock reads its settings unless a conf=
// argument names another file.
const faillockConfPath = "/etc/security/faillock.conf"

// setFaillockOption applies one setting (from faillock.conf or a module
// argument); unknown ones are left alone, as faillock's own (silent, audit)
// do not change the count.
func (c *FaillockConfig) setFaillockOption(key, val string, hasVal bool) {
	num := func() (int, bool) {
		n, err := strconv.Atoi(strings.TrimSpace(val))
		return n, err == nil && n >= 0 && hasVal
	}
	switch key {
	case "deny":
		if n, ok := num(); ok {
			c.Deny = n
		}
	case "fail_interval":
		if n, ok := num(); ok && n > 0 {
			c.FailInterval = time.Duration(n) * time.Second
		}
	case "unlock_time":
		if strings.TrimSpace(val) == "never" {
			c.UnlockTime = 0
		} else if n, ok := num(); ok {
			c.UnlockTime = time.Duration(n) * time.Second
		}
	case "root_unlock_time":
		if strings.TrimSpace(val) == "never" {
			c.RootUnlockTime, c.RootUnlockSet = 0, true
		} else if n, ok := num(); ok {
			c.RootUnlockTime, c.RootUnlockSet = time.Duration(n)*time.Second, true
		}
	case "even_deny_root":
		c.EvenDenyRoot = true
	case "dir":
		if d := strings.TrimSpace(val); hasVal && strings.HasPrefix(d, "/") {
			c.Dir = path.Clean(d)
		}
	}
}

// parseFaillockConf reads faillock.conf: "name = value" lines and flags
// alone on a line, # comments.
func (c *FaillockConfig) parseFaillockConf(data []byte) {
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := sc.Text()
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		k, v, has := strings.Cut(line, "=")
		c.setFaillockOption(strings.TrimSpace(k), v, has)
	}
}

// applyFaillockArgs applies a pam_faillock line's arguments (deny=4,
// even_deny_root, ...), which override faillock.conf.
func (c *FaillockConfig) applyFaillockArgs(args []string) {
	for _, a := range args {
		k, v, has := strings.Cut(a, "=")
		c.setFaillockOption(k, v, has)
	}
}

// faillockConfArg is the conf= argument of a pam_faillock line, "" when
// there is none.
func faillockConfArg(args []string) string {
	for _, a := range args {
		if v, ok := strings.CutPrefix(a, "conf="); ok && strings.HasPrefix(v, "/") {
			return path.Clean(v)
		}
	}
	return ""
}

// pamLine is one rule of a PAM service file.
type pamLine struct {
	kind    string // auth, account, password, session; @include for Debian's
	control string
	module  string
	args    []string
}

// pamFields splits a PAM rule into its words, a [...] group (a control
// such as [success=1 default=ignore], or an argument) as one word.
func pamFields(line string) []string {
	var out []string
	var cur strings.Builder
	depth := 0
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, r := range line {
		switch {
		case r == '[':
			depth++
			cur.WriteRune(r)
		case r == ']' && depth > 0:
			depth--
			cur.WriteRune(r)
		case (r == ' ' || r == '\t') && depth == 0:
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}

// parsePAMFile reads a PAM service file's rules: comments dropped, a line
// ending in a backslash joined to the next, a leading "-" (skip the rule
// when the module is missing) taken off the type.
func parsePAMFile(data []byte) []pamLine {
	var out []pamLine
	var joined strings.Builder
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 4096), 64<<10)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if strings.HasSuffix(line, "\\") {
			joined.WriteString(strings.TrimSuffix(line, "\\") + " ")
			continue
		}
		joined.WriteString(line)
		line = joined.String()
		joined.Reset()
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		f := pamFields(strings.TrimSpace(line))
		if len(f) == 0 {
			continue
		}
		if f[0] == "@include" {
			if len(f) >= 2 {
				out = append(out, pamLine{kind: "@include", module: f[1]})
			}
			continue
		}
		if len(f) < 3 {
			continue
		}
		out = append(out, pamLine{kind: strings.ToLower(strings.TrimPrefix(f[0], "-")), control: f[1], module: f[2], args: f[3:]})
	}
	return out
}

// pamDirs are where PAM looks for a service file, in turn.
var pamDirs = []string{"/etc/pam.d", "/usr/lib/pam.d", "/usr/etc/pam.d"}

// Bounds of the walk through included files, so a loop or a very deep
// stack cannot keep a sign-in waiting.
const (
	pamMaxDepth = 8
	pamMaxFiles = 32
)

// faillockStack is what the walk through a PAM service found.
type faillockStack struct {
	// found: pam_faillock is on one of its auth rules.
	found bool
	// args are the arguments of each pam_faillock auth rule, in order.
	args [][]string
	// files are the service files read, for the log.
	files []string
}

// findFaillock walks the auth rules of PAM service service (a file name in
// dirs) and of the files they include (include, substack, Debian's
// @include), looking for pam_faillock. read reads a file.
func findFaillock(read func(string) ([]byte, error), dirs []string, service string) (faillockStack, error) {
	var st faillockStack
	seen := map[string]bool{}
	var walk func(name string, depth int) error
	walk = func(name string, depth int) error {
		if depth > pamMaxDepth {
			return fmt.Errorf("PAM includes are nested more than %d deep", pamMaxDepth)
		}
		if name == "" || strings.ContainsAny(name, "\x00") || (strings.Contains(name, "/") && !strings.HasPrefix(name, "/")) || strings.Contains(name, "..") {
			return fmt.Errorf("PAM include %q is not a service name", name)
		}
		var data []byte
		file := ""
		if strings.HasPrefix(name, "/") {
			b, err := read(name)
			if err != nil {
				return err
			}
			data, file = b, name
		} else {
			for _, d := range dirs {
				b, err := read(d + "/" + name)
				if err == nil {
					data, file = b, d+"/"+name
					break
				}
				if !errors.Is(err, fs.ErrNotExist) {
					return err
				}
			}
			if file == "" {
				return fmt.Errorf("PAM service %s: %w", name, fs.ErrNotExist)
			}
		}
		if seen[file] {
			return nil // read once: a second include adds nothing new
		}
		if len(seen) >= pamMaxFiles {
			return fmt.Errorf("more than %d PAM files are included", pamMaxFiles)
		}
		seen[file] = true
		st.files = append(st.files, file)
		for _, l := range parsePAMFile(data) {
			switch {
			case l.kind == "@include":
				if err := walk(l.module, depth+1); err != nil {
					return err
				}
			case l.kind != "auth":
			case l.control == "include" || l.control == "substack":
				if err := walk(l.module, depth+1); err != nil {
					return err
				}
			case path.Base(l.module) == "pam_faillock.so":
				st.found = true
				st.args = append(st.args, l.args)
			}
		}
		return nil
	}
	err := walk(service, 0)
	return st, err
}

// faillockConfigFor is the settings the rules found use: faillock.conf (or
// the file a conf= argument names), then each rule's own arguments.
func faillockConfigFor(read func(string) ([]byte, error), st faillockStack) (FaillockConfig, error) {
	c := faillockDefaults()
	conf := faillockConfPath
	for _, a := range st.args {
		if p := faillockConfArg(a); p != "" {
			conf = p
		}
	}
	b, err := read(conf)
	switch {
	case err == nil:
		c.parseFaillockConf(b)
	case !errors.Is(err, fs.ErrNotExist):
		return c, err
	}
	for _, a := range st.args {
		c.applyFaillockArgs(a)
	}
	return c, nil
}

// Tally files: pam_faillock's struct tally, 64 bytes a record in the
// computer's own byte order (faillock.h): char source[52]; uint16_t
// reserved; uint16_t status; uint64_t time (seconds since 1970).
const (
	tallyRecord      = 64
	tallyStatusValid = 0x1
	// tallyMaxBytes is the most of a tally file read: far more records than
	// any deny keeps.
	tallyMaxBytes = 64 << 10
)

// parseTally reads a tally file's valid records' times. A short last
// record is ignored, as pam_faillock ignores it.
func parseTally(data []byte) []time.Time {
	var out []time.Time
	for off := 0; off+tallyRecord <= len(data) && off < tallyMaxBytes; off += tallyRecord {
		rec := data[off : off+tallyRecord]
		status := binary.NativeEndian.Uint16(rec[54:56])
		if status&tallyStatusValid == 0 {
			continue
		}
		secs := binary.NativeEndian.Uint64(rec[56:64])
		if secs == 0 || secs > 1<<40 {
			continue
		}
		out = append(out, time.Unix(int64(secs), 0)) // #nosec G115 -- bounded above
	}
	return out
}

// FaillockState is the system lock's state for one account, as a sign-in
// is about to be checked.
type FaillockState struct {
	// Active: pam_faillock counts this account's incorrect passwords (it is
	// in the rules, with deny set, and the account is not root while root
	// is left out).
	Active bool
	Config FaillockConfig
	// Known: the account's count could be read (false: only the web
	// interface's own count is used).
	Known bool
	// Recorded: pam_faillock has a record for the account (its tally file
	// is there, even if empty after faillock --reset). Without one, the
	// web interface's own count stands in: pam_faillock writes one at the
	// first incorrect password of an account the system knows, and never
	// for a name it does not know.
	Recorded bool
	// Times are the account's incorrect passwords pam_faillock keeps.
	Times []time.Time
}

// faillockOutlook is what one more incorrect password would do.
type faillockOutlook struct {
	// locked: the account is locked now; lockLeft is for how much longer
	// (0 with locked: until an administrator lifts it).
	locked   bool
	lockLeft time.Duration
	// counted is how many incorrect passwords count now, within the window;
	// the next one makes counted+1.
	counted int
	// times are the counted ones, newest first.
	times []time.Time
}

// outlook works out, as pam_faillock does (check_tally and write_tally),
// whether the account is locked at now, and how many incorrect passwords
// count towards the next lock.
func (c FaillockConfig) outlook(times []time.Time, now time.Time) faillockOutlook {
	var o faillockOutlook
	if c.Deny <= 0 || len(times) == 0 {
		return o
	}
	latest := times[0]
	for _, t := range times {
		if t.After(latest) {
			latest = t
		}
	}
	rel := 0
	for _, t := range times {
		if latest.Sub(t) < c.FailInterval {
			rel++
		}
	}
	if rel >= c.Deny {
		if c.UnlockTime > 0 && latest.Add(c.UnlockTime).Before(now) {
			// The lock has run out: the next incorrect password starts the
			// count again (faillock forgets the older ones).
			return o
		}
		o.locked = true
		if c.UnlockTime > 0 {
			o.lockLeft = latest.Add(c.UnlockTime).Sub(now)
		}
	}
	for _, t := range times {
		if now.Sub(t) < c.FailInterval {
			o.counted++
			o.times = append(o.times, t)
		}
	}
	sort.Slice(o.times, func(i, j int) bool { return o.times[i].After(o.times[j]) })
	return o
}

// countWait is how long until fewer than keep of times (newest first) fall
// within interval of now.
func countWait(times []time.Time, keep int, interval time.Duration, now time.Time) time.Duration {
	if keep <= 0 || len(times) < keep {
		return 0
	}
	// The keep-th newest must leave the window.
	d := times[keep-1].Add(interval).Sub(now)
	if d < 0 {
		return 0
	}
	return d
}

// FaillockSource gives the system lock's state (Options.Faillock).
type FaillockSource interface {
	// Account is the state for an account about to be checked.
	Account(account string, now time.Time) FaillockState
	// Stack reports whether pam_faillock is in the rules the sign-in uses,
	// and its settings.
	Stack() (FaillockConfig, bool)
}

// minutesText is d in whole minutes, at least 1, in words for the page.
func minutesText(d time.Duration) string {
	m := int((d + time.Minute - 1) / time.Minute)
	if m <= 1 {
		return "1 minute"
	}
	return strconv.Itoa(m) + " minutes"
}

// countWords are the counts the warning spells out.
var countWords = []string{"No", "One", "Two", "Three", "Four", "Five", "Six", "Seven", "Eight", "Nine", "Ten"}

// countedText is a warning's count of incorrect passwords: the count in
// words, and the rest of the phrase.
func countedText(counted int) (string, string) {
	n := strconv.Itoa(counted)
	if counted >= 0 && counted < len(countWords) {
		n = countWords[counted]
	}
	if counted == 1 {
		return n, "incorrect password has been entered"
	}
	return n, "incorrect passwords have been entered"
}

// Notes given under "incorrect" (failureNote), and the answer while an
// account name is locked on the web.
// attemptsMade is "Two incorrect sign-in attempts have been made for this
// account." for 2.
func attemptsMade(n int) string {
	w, _ := countedText(n)
	if n == 1 {
		return w + " incorrect sign-in attempt has been made for this account."
	}
	return w + " incorrect sign-in attempts have been made for this account."
}

// webLockNext is the note with the incorrect password (the nth) that
// leaves one more before the account name's lock on the web.
func webLockNext(n int) string {
	return attemptsMade(n) + " If the next attempt is also incorrect, sign-in to this web page will be locked for this account for " + minutesText(accountLock) + "."
}

// faillockNext is the note with the incorrect password (the nth) that
// leaves one more before pam_faillock locks the account for the whole
// computer.
func faillockNext(n int, c FaillockConfig) string {
	lock := "until an administrator unlocks it (faillock --reset)"
	if c.UnlockTime > 0 {
		lock = "for " + minutesText(c.UnlockTime)
	}
	return attemptsMade(n) + " If the next attempt is also incorrect, this computer will lock the account " + lock + ", including SSH and signing in at this computer's own screen."
}

// attemptsText is "Three incorrect sign-in attempts." for 3.
func attemptsText(n int) string {
	w, _ := countedText(n)
	if n == 1 {
		return w + " incorrect sign-in attempt."
	}
	return w + " incorrect sign-in attempts."
}

// webLockedNow is the note with the incorrect password that locks the
// account name on the web.
func webLockedNow(n int) string {
	return attemptsText(n) + " Sign-in to this web page is now locked for this account for " + minutesText(accountLock) + "."
}

// faillockLockedNow is the note with the incorrect password that made
// pam_faillock lock the account.
func faillockLockedNow(n int, c FaillockConfig) string {
	lock := "until an administrator unlocks it (faillock --reset)"
	if c.UnlockTime > 0 {
		lock = "for " + minutesText(c.UnlockTime)
	}
	return attemptsText(n) + " This computer has now locked this account " + lock + ", SSH and signing in at this computer's own screen included."
}

// nameLockedMessage is the answer to a sign-in while the account name is
// locked on the web, left to go.
func nameLockedMessage(left time.Duration) string {
	return "Sign-in to this web page is locked for this account. Try again in " + minutesText(left) + "."
}

// knownWaitNext is the note to a known browser with its incorrect password
// (the nth) that leaves one more before it must wait (knownPause).
func knownWaitNext(n int) string {
	return attemptsMade(n) + " If the next attempt is also incorrect, you will have to wait " + minutesText(knownPause(n+1)) + " before trying again."
}

// knownWaitNow is the note to a known browser with the incorrect password
// (the nth) that makes it wait.
func knownWaitNow(n int, wait time.Duration) string {
	return attemptsText(n) + " Wait " + minutesText(wait) + " before trying again."
}

// knownWaitMessage is the answer to a known browser's sign-in while it
// waits, left to go.
func knownWaitMessage(left time.Duration) string {
	return "Too many incorrect sign-in attempts from this browser. Try again in " + minutesText(left) + "."
}

// faillockWarning is what a known browser is told before the attempt
// that, if incorrect, locks the account for the whole computer.
func faillockWarning(counted int, c FaillockConfig) string {
	n, what := countedText(counted)
	lock := "will lock the account until an administrator unlocks it (faillock --reset)"
	if c.UnlockTime > 0 {
		lock = "will lock the account for " + minutesText(c.UnlockTime)
	}
	return fmt.Sprintf("%s %s for this account. If the next password is also incorrect, this computer %s. "+
		"The lock also applies to SSH and to signing in at this computer's own screen. Continue only if you are sure of the password.", n, what, lock)
}

// faillockLockedMessage is what a known browser is told while the account
// is locked.
func faillockLockedMessage(left time.Duration) string {
	if left <= 0 {
		return "This computer has locked this account after repeated incorrect passwords, until an administrator unlocks it (faillock --reset)."
	}
	return "This computer has locked this account after repeated incorrect passwords. Please try again in " + minutesText(left) + "."
}
