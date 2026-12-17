package main

// Debug logging (Preferences > Message Log, the text window, salvanza-cli
// debug, SALVANZA_DEBUG): while it is on, lines marked [DEBUG] with what a
// tester needs to report a problem go into a log of their own (debug_log.go):
// a system header, each file's decision, the PBS protocol trace (redacted),
// each restored file's details, the scheduler's reasons and the API's
// requests. Off (the default), nothing is formatted: callers ask debugOn()
// first, or call writeDebugDetail, which does.
//
// The setting is the service's (config.json key "debug", api.DebugSettings)
// and turns itself off at its time (debugAutoOff, from the scheduler).

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"clientcommon"

	"github.com/salvanza/salvanza_client/gui/api"
)

var (
	debugFlag  atomic.Bool  // the setting is on
	debugUntil atomic.Int64 // when it turns itself off (Unix seconds), MaxInt64 for never
	debugEnv   atomic.Bool  // SALVANZA_DEBUG is set
)

func init() { debugEnv.Store(api.DebugFromEnv(os.Getenv(api.DebugEnv))) }

// debugOn reports whether debug lines are written now. Cheap: ask it before
// formatting anything.
func debugOn() bool {
	if debugEnv.Load() {
		return true
	}
	if !debugFlag.Load() {
		return false
	}
	return time.Now().Unix() < debugUntil.Load()
}

// debugSettingsMu keeps the changes of the debug setting apart: from
// SetDebugLogging (an API request), debugAutoOff (the scheduler) and
// SaveConfig (the settings form), each held from reading the setting to
// saving and applying it, so none writes over another's.
var debugSettingsMu sync.Mutex

// debugSetting is c's setting (off for none). Read under configSaveMu, which
// setDebugSetting changes it under: a save going on meanwhile reads it whole.
func (c *Config) debugSetting() api.DebugSettings {
	if c == nil {
		return api.DebugSettings{}
	}
	configSaveMu.Lock()
	defer configSaveMu.Unlock()
	if c.Debug == nil {
		return api.DebugSettings{}
	}
	return *c.Debug
}

// setDebugSetting changes c's setting (nil for off) and saves c; a save that
// fails puts the old setting back. The caller holds debugSettingsMu.
func (c *Config) setDebugSetting(d *api.DebugSettings) error {
	configSaveMu.Lock()
	old := c.Debug
	c.Debug = d
	configSaveMu.Unlock()
	if err := c.Save(); err != nil {
		configSaveMu.Lock()
		c.Debug = old
		configSaveMu.Unlock()
		return err
	}
	return nil
}

// applyDebugLogging takes the setting of c (called wherever the settings are
// loaded or replaced, with the speed limits).
func applyDebugLogging(c *Config) {
	d := c.debugSetting()
	// No time is never; a time that cannot be read is the start of 1970
	// (UntilTime), so it counts as passed: off, the safe side.
	until := int64(math.MaxInt64)
	if t, ok := d.UntilTime(); ok {
		until = t.Unix()
	}
	debugUntil.Store(until)
	debugFlag.Store(d.On)
	debugConfig.Store(c)
	if !debugOn() {
		// Its files stay (debug_log.go removes them a week after their last
		// line); the open one is let go.
		closeDebugLog()
	}
}

// debugStatus is the state of c's setting and the environment.
func debugStatus(c *Config) *api.DebugStatus {
	return &api.DebugStatus{Env: debugEnv.Load(), Active: debugOn(), Setting: c.debugSetting()}
}

// GetDebugLogging returns debug logging's state (the service's when the app
// works on the service's settings).
func (a *App) GetDebugLogging() (*api.DebugStatus, error) {
	if a.delegated() {
		var st api.DebugStatus
		if err := a.apiClient.Call("GetDebugLogging", &st); err != nil {
			return nil, err
		}
		return &st, nil
	}
	return debugStatus(a.config), nil
}

// maxDebugSeconds is the longest time debug logging can be turned on for
// (ten years); 0 is until it is turned off.
const maxDebugSeconds = 3650 * 24 * 3600

// SetDebugLogging turns debug logging on, for seconds (0: until it is
// turned off), or off.
func (a *App) SetDebugLogging(on bool, seconds int64) (*api.DebugStatus, error) {
	if seconds < 0 || seconds > maxDebugSeconds {
		return nil, fmt.Errorf("debug logging is turned on for up to %d days, or until it is turned off", maxDebugSeconds/86400)
	}
	if a.delegated() {
		var st api.DebugStatus
		if err := a.apiClient.Call("SetDebugLogging", &st, on, seconds); err != nil {
			return nil, err
		}
		if err := a.hydrateFromService(); err != nil {
			writeDebugLog(fmt.Sprintf("[Service] reading the settings back after SetDebugLogging: %v", err))
		}
		return &st, nil
	}
	debugSettingsMu.Lock()
	defer debugSettingsMu.Unlock()
	was := debugOn()
	var d *api.DebugSettings
	if on {
		s := api.NewDebugSettings(true, time.Duration(seconds)*time.Second, time.Now())
		d = &s
	}
	if err := a.config.setDebugSetting(d); err != nil {
		return nil, fmt.Errorf("failed to save the debug logging setting: %w", err)
	}
	applyDebugLogging(a.config)
	writeDebugLog("Debug logging " + debugStateText(a.config))
	if debugOn() && !was {
		logDebugHeader(debugServiceLine, nil)
	}
	return debugStatus(a.config), nil
}

// debugStateText says how debug logging stands, for the logs.
func debugStateText(c *Config) string {
	st := debugStatus(c)
	var s string
	switch {
	case st.Setting.On && st.Setting.Until == "":
		s = "on until it is turned off"
	case st.Setting.On:
		t, _ := st.Setting.UntilTime()
		s = "on until " + t.Local().Format("2006-01-02 15:04")
	case st.Env:
		return "on while " + api.DebugEnv + " is set"
	default:
		s = "off"
	}
	if st.Env {
		s += ", and while " + api.DebugEnv + " is set"
	}
	return s
}

// debugAutoOff turns the setting off once its time is up, saved, and says so
// in the logs. The scheduler of the program that keeps the settings calls it
// at each tick.
func (a *App) debugAutoOff(now time.Time) {
	// And the debug log's files, a week after their last line.
	pruneDebugLogsHourly(now)
	debugSettingsMu.Lock()
	defer debugSettingsMu.Unlock()
	c := a.config
	d := c.debugSetting()
	if c == nil || !d.On || d.ActiveAt(now) {
		return
	}
	until := d.Until
	if err := c.setDebugSetting(nil); err != nil {
		writeDebugLog(fmt.Sprintf("Debug logging: its time (%s) is up, but the setting could not be saved off: %v", until, err))
		// Off in memory all the same: its time has passed.
		configSaveMu.Lock()
		c.Debug = nil
		configSaveMu.Unlock()
	}
	applyDebugLogging(c)
	msg := "Debug logging turned off automatically: it was on until " + until + ". Its log, " + debugLogName() + ", is kept for 7 days after its last line"
	writeDebugLog(msg)
	writeBackupLog(msg)
}

// debugScrub takes out of a debug line anything that looks like a secret the
// code before it should already have left out (defence in depth): a PBS
// token's secret (also percent-encoded), a ticket or its cookie, a CSRF
// token, an Authorization header's credentials, the user and password of a
// URL, and the value of any name that ends in password, passphrase, passwd,
// pwd, secret, token, ticket, key, apikey or cookie. A quoted value is taken
// to its closing quote (spaces and escaped quotes in it too).
var debugScrubbers = []struct {
	re   *regexp.Regexp
	with string
}{
	// scheme://user:password@host: the user too, it may be an e-mail address.
	{regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^/\s"'<>]+@`), "${1}<redacted>@"},
	// The token's user stays: it names the token, not its secret.
	{regexp.MustCompile(`(PBSAPIToken(?:[= ]|%3[Dd]|%20)[^:\s"']+?(?::|%3[Aa]))[^\s"',;&]+`), "${1}<redacted>"},
	{regexp.MustCompile(`(PBSAuthCookie(?:=|%3[Dd]))[^;\s"'&]+`), "${1}<redacted>"},
	{regexp.MustCompile(`(?i)(authorization"?\s*[:=]\s*"?(?:basic|bearer)\s+)[^\s"',;]+`), "${1}<redacted>"},
	{regexp.MustCompile(`(?i)(\bbearer\s+)[A-Za-z0-9._~+/=-]{16,}`), "${1}<redacted>"},
}

// debugSecretValue is a name that holds a secret, its separator, and its
// value: quoted (to the closing quote that is not escaped) or bare.
var debugSecretValue = regexp.MustCompile(`(?i)([a-z0-9_.-]*(?:password|passphrase|passwd|pwd|secret|token|ticket|apikey|key|cookie)"?\s*(?:[:=]|%3d)\s*)("(?:[^"\\]|\\.)*"?|'(?:[^'\\]|\\.)*'?|[^\s"',;&]+)`)

// debugScrubWords are the words a line with a secret has (lower case): a
// line with none of them, most of them, is left as it is without a regular
// expression looking at it.
var debugScrubWords = []string{"pass", "pwd", "secret", "token", "ticket", "key", "cookie", "authorization", "bearer", "://", "csrf"}

func debugScrub(s string) string {
	lower := strings.ToLower(s)
	found := false
	for _, w := range debugScrubWords {
		if strings.Contains(lower, w) {
			found = true
			break
		}
	}
	if !found {
		return s
	}
	for _, sc := range debugScrubbers {
		s = sc.re.ReplaceAllString(s, sc.with)
	}
	return debugSecretValue.ReplaceAllStringFunc(s, func(m string) string {
		sub := debugSecretValue.FindStringSubmatch(m)
		name, value := sub[1], sub[2]
		switch {
		case strings.Contains(value, "<redacted>"):
			return m // a rule above took the secret out, and left what names it
		case strings.HasPrefix(value, `"`):
			return name + `"<redacted>"`
		case strings.HasPrefix(value, `'`):
			return name + `'<redacted>'`
		}
		return name + "<redacted>"
	})
}

// writeDebugLines writes msg (each of its lines) to the debug log as [DEBUG]
// lines, scrubbed, each with label (the run or restore it belongs to) when
// there is one; it returns how many bytes that was. Only to the file: the
// debug lines would swamp the journal or a container's log, which keep the
// service's other lines.
func writeDebugLines(label, msg string) int {
	logger := debugLog()
	if logger == nil {
		return 0
	}
	ts := time.Now().Format("2006-01-02 15:04:05")
	tag := ""
	if label != "" {
		tag = "[" + label + "] "
	}
	var b strings.Builder
	for _, line := range strings.Split(strings.TrimRight(msg, "\r\n"), "\n") {
		fmt.Fprintf(&b, "[DEBUG] [%s] %s%s\n", ts, tag, debugScrub(strings.TrimRight(line, "\r")))
	}
	_ = logger.Write(b.String())
	return b.Len()
}

// writeDebugDetail writes a debug line, while debug logging is on, marked
// with the run or restore ctx belongs to: the few lines of a run (its
// header, options, snapshots, timings), which every run keeps whole.
func writeDebugDetail(ctx context.Context, format string, args ...any) {
	if !debugOn() {
		return
	}
	msg := format
	if len(args) > 0 {
		msg = fmt.Sprintf(format, args...)
	}
	writeDebugLines(debugLabel(ctx), msg)
}

// writeDebugEntry writes one of the many lines of a run or restore (a file
// read, reused or left out, a restored entry, the protocol trace), while
// debug logging is on, up to debugRunDetailLimit for each run (debug_log.go).
func writeDebugEntry(ctx context.Context, msg string) {
	if !debugOn() {
		return
	}
	b := debugBudgetOf(ctx)
	if b.stopped.Load() {
		return
	}
	if b.used.Add(int64(writeDebugLines(debugLabel(ctx), msg))) >= debugRunDetailLimit && b.stopped.CompareAndSwap(false, true) {
		writeDebugLines(debugLabel(ctx), fmt.Sprintf("Per-entry detail stopped at %d MB for this run: the rest of it has no debug lines for each file", debugRunDetailLimit>>20))
	}
}

// debugServiceLine writes a debug line of the scheduler or the API.
func debugServiceLine(msg string) {
	if debugOn() {
		writeDebugLines("", msg)
	}
}

// debugServicef is debugServiceLine with formatting, done only while on.
func debugServicef(format string, args ...any) {
	if debugOn() {
		writeDebugLines("", fmt.Sprintf(format, args...))
	}
}

// debugWriter is an io.Writer of debug lines (the PBS protocol trace): it
// writes each whole line with emit, keeping a part line for the next Write.
type debugWriter struct {
	mu   sync.Mutex
	part []byte
	emit func(string)
}

func (w *debugWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.part = append(w.part, p...)
	for {
		i := strings.IndexByte(string(w.part), '\n')
		if i < 0 {
			break
		}
		if line := strings.TrimRight(string(w.part[:i]), "\r"); line != "" {
			w.emit(line)
		}
		w.part = w.part[i+1:]
	}
	return len(p), nil
}

// debugTrace is the protocol trace writer for a PBS client of the run ctx
// belongs to (or of a restore), nil while debug logging is off: a client
// without one traces nowhere in the app.
func debugTrace(ctx context.Context) io.Writer {
	if !debugOn() {
		return nil
	}
	return &debugWriter{emit: func(line string) { writeDebugEntry(ctx, "PBS: "+line) }}
}

// debugHeaderLines is the system header: the program, the system, and the
// file systems of sources (none outside a run).
func debugHeaderLines(sources []string) []string {
	role := "app"
	if serviceBuild {
		role = "service"
	}
	lines := []string{"==== debug logging is " + debugStateText(currentDebugConfig()) + " ===="}
	lines = append(lines, clientcommon.SystemReport(product().Title+" "+role, versionLabel(), sources)...)
	return lines
}

// debugConfig is the settings debugStateText reads for the header: the ones
// applyDebugLogging was last given.
var debugConfig atomic.Pointer[Config]

func currentDebugConfig() *Config { return debugConfig.Load() }

// logDebugHeader writes the system header with write, one line at a time.
func logDebugHeader(write func(string), sources []string) {
	for _, l := range debugHeaderLines(sources) {
		write(l)
	}
}
