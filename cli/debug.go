package main

// salvanza-cli debug: turn the background service's debug logging on or off
// and show it. It changes the same setting as the app's Preferences and the
// text window (gui/api/debugsettings.go). Only an administrator (root, or an
// elevated prompt on Windows) can: the service's token and settings are
// theirs. With the service running the change goes through its API and
// applies at once; with it stopped it is written into its config.json, which
// the service reads when it starts.

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/salvanza/salvanza_client/gui/api"
	tui "salvanza-tui"
)

func debugMain() {
	runGroup("debug", "The background service's debug logging: more detail in its logs, for a problem report. It turns itself off after the time set.", []subCommand{
		{"status", "show whether it is on, and until when", debugStatusMain},
		{"on", "turn it on (-for 1d, 7d, 30d or forever; default 7d)", debugOnMain},
		{"off", "turn it off", debugOffMain},
	})
}

// debugTarget is the service to change: through its API when it runs, in
// its settings file when it does not.
type debugTarget struct {
	client     *api.Client
	configPath string
	running    bool
	// unreachable: the API gives no answer, but the service manager says
	// the service runs. Its settings file is then left alone: the service
	// would write over a change in it when it next saves its settings.
	unreachable bool
}

// serviceProgram is the service's program (Linux), Windows service name.
const serviceProgram = "salvanza-svc"

// Seams for the tests: the service manager's answer, and whether this
// process may change the service's settings.
var (
	serviceRuns = serviceManagerRunning
	isAdmin     = debugIsAdmin
)

// errServiceUnreachable is the refusal to edit the settings of a service
// that runs but does not answer.
var errServiceUnreachable = fmt.Errorf("the service is running but does not answer on %s: the setting was not changed (the service would write over a change in its settings file). Restart the service, then try again", api.DefaultServiceURL)

func debugFlags(name string) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet("salvanza-cli "+name, flag.ExitOnError)
	tokenFile := fs.String("token-file", "", "the service's api-token file (default: found in the service's settings folder)")
	return fs, tokenFile
}

// newDebugClient is the client of the service (a test points it elsewhere).
var newDebugClient = api.NewClient

func openDebugTarget(tokenFile string) (*debugTarget, error) {
	path := tokenFile
	if path == "" {
		path = tui.DefaultTokenPath()
	}
	t := &debugTarget{client: newDebugClient(path), configPath: filepath.Join(filepath.Dir(path), "config.json")}
	_, err := t.client.PublicStatus()
	switch {
	case err == nil:
		t.running = true
		if _, rerr := os.ReadFile(path); rerr != nil && os.Getenv(api.TokenEnvVar) == "" { // #nosec G304 -- the service's token file
			return nil, errors.New("the service's token cannot be read: run this as administrator (Windows) or root (sudo)")
		}
	case api.IsNoAnswer(err):
		t.running = false
		if runs, known := serviceRuns(); known && runs {
			t.unreachable = true
		}
	default:
		// Something answers, but not as this service does: treat it as
		// running, and the calls tell.
		t.running = true
	}
	return t, nil
}

// debugCallErr makes a refused token or an older service plain.
func debugCallErr(err error) error {
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "401"), strings.Contains(msg, "unauthorized"),
		strings.Contains(msg, "permission denied"), strings.Contains(msg, "access is denied"):
		return errors.New("the service's token or settings cannot be read, or the token was refused: run this as administrator (Windows) or root (sudo)")
	case strings.Contains(msg, "unknown call"), strings.Contains(msg, "501"):
		return errors.New("this service is older and has no debug logging setting: update it first")
	}
	return err
}

func debugFatal(err error) {
	fmt.Fprintln(os.Stderr, "salvanza-cli debug:", err)
	os.Exit(1)
}

func debugStatusMain(name string, args []string) {
	fs, tokenFile := debugFlags(name)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(fs.Output(), "Usage: salvanza-cli debug status [-token-file <file>]\n\nShows whether the service's debug logging is on, and until when.\nRun as administrator (Windows) or root.")
	}
	_ = fs.Parse(args)
	t, err := openDebugTarget(*tokenFile)
	if err != nil {
		debugFatal(err)
	}
	if !t.running {
		if err := printStoppedDebugStatus(os.Stdout, t, time.Now()); err != nil {
			debugFatal(debugCallErr(err))
		}
		return
	}
	st, err := t.client.GetDebugLogging()
	if err != nil {
		debugFatal(debugCallErr(err))
	}
	printDebugStatus(os.Stdout, *st, time.Now())
}

func debugOnMain(name string, args []string) {
	fs, tokenFile := debugFlags(name)
	forFlag := fs.String("for", "7d", "how long it stays on: 1d, 7d, 30d, a time such as 2h, or forever (until turned off)")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(fs.Output(), "Usage: salvanza-cli debug on [-for 1d|7d|30d|forever] [-token-file <file>]\n\nTurns the service's debug logging on. It turns itself off after the time\ngiven (7 days when none is). Run as administrator (Windows) or root.\n\nOptions:")
		fs.PrintDefaults()
	}
	_ = fs.Parse(args)
	if fs.NArg() > 0 {
		fs.Usage()
		os.Exit(2)
	}
	d, err := api.ParseDebugFor(*forFlag)
	if err != nil {
		debugFatal(err)
	}
	debugChange(*tokenFile, true, d)
}

func debugOffMain(name string, args []string) {
	fs, tokenFile := debugFlags(name)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(fs.Output(), "Usage: salvanza-cli debug off [-token-file <file>]\n\nTurns the service's debug logging off. Run as administrator (Windows) or root.")
	}
	_ = fs.Parse(args)
	if fs.NArg() > 0 {
		fs.Usage()
		os.Exit(2)
	}
	debugChange(*tokenFile, false, 0)
}

// debugChange turns it on (for d, or until turned off when d is 0) or off:
// the running service applies it at once, a stopped one finds it in its
// settings file when it starts.
func debugChange(tokenFile string, on bool, d time.Duration) {
	if err := debugChangeTo(os.Stdout, tokenFile, on, d); err != nil {
		debugFatal(err)
	}
}

// debugChangeTo is debugChange, writing the new state to w.
func debugChangeTo(w io.Writer, tokenFile string, on bool, d time.Duration) error {
	t, err := openDebugTarget(tokenFile)
	if err != nil {
		return err
	}
	if t.running {
		st, err := t.client.SetDebugLogging(on, int64(d/time.Second))
		if err != nil {
			return debugCallErr(err)
		}
		printDebugStatus(w, *st, time.Now())
		return nil
	}
	if t.unreachable {
		return errServiceUnreachable
	}
	if !isAdmin() {
		return errors.New("run this as administrator (Windows) or root (sudo): the service's settings are theirs")
	}
	saved, err := api.EditDebugSettingsFile(t.configPath, func(s *api.DebugSettings) {
		*s = api.NewDebugSettings(on, d, time.Now())
	})
	if err != nil {
		return debugCallErr(err)
	}
	printDebugStatus(w, api.DebugStatus{Active: saved.ActiveAt(time.Now()), Setting: saved}, time.Now())
	_, _ = fmt.Fprintln(w, "The service is not running: the setting is saved in "+t.configPath+" and used when it starts.")
	printEnvDebugNote(w)
	return nil
}

// printStoppedDebugStatus writes the setting of a service that does not
// answer, from its settings file.
func printStoppedDebugStatus(w io.Writer, t *debugTarget, now time.Time) error {
	d, err := api.ReadDebugSettingsFile(t.configPath)
	if err != nil {
		return err
	}
	printDebugStatus(w, api.DebugStatus{Active: d.ActiveAt(now), Setting: d}, now)
	if t.unreachable {
		_, _ = fmt.Fprintf(w, "The service is running but does not answer on %s: this is the setting in its settings file, which it may not be using.\n", api.DefaultServiceURL)
	} else {
		_, _ = fmt.Fprintln(w, "The service is not running: nothing is logged now.")
	}
	printEnvDebugNote(w)
	return nil
}

// printEnvDebugNote says when SALVANZA_DEBUG is set here: a service started
// with this environment (in the same container, say) logs debug lines
// whatever the setting says.
func printEnvDebugNote(w io.Writer) {
	if api.DebugFromEnv(os.Getenv(api.DebugEnv)) {
		_, _ = fmt.Fprintf(w, "%s is set here: a service started with this environment (a container's, say) logs debug lines whatever the setting.\n", api.DebugEnv)
	}
}

// printDebugStatus writes the state as the app's Preferences show it.
func printDebugStatus(w io.Writer, st api.DebugStatus, now time.Time) {
	if st.Env {
		_, _ = fmt.Fprintf(w, "Debug logging: on, as the service's environment sets %s (the setting: %s)\n", api.DebugEnv, debugStateLine(st, now))
		return
	}
	_, _ = fmt.Fprintln(w, "Debug logging: "+debugStateLine(st, now))
}

// debugStateLine is the setting in words: off, on until a time, or on until
// turned off.
func debugStateLine(st api.DebugStatus, now time.Time) string {
	s := st.Setting
	switch {
	case !s.On:
		return "off"
	case !s.ActiveAt(now):
		return "off (its time has passed)"
	}
	if t, ok := s.UntilTime(); ok {
		return fmt.Sprintf("on until %s (in %s)", t.Local().Format("2006-01-02 15:04 MST"), roundDebugLeft(t.Sub(now)))
	}
	return "on until turned off"
}

// roundDebugLeft is a time left, to the minute.
func roundDebugLeft(d time.Duration) string {
	d = d.Round(time.Minute)
	if d < time.Minute {
		return "less than a minute"
	}
	days := int(d / (24 * time.Hour))
	hours := int(d % (24 * time.Hour) / time.Hour)
	mins := int(d % time.Hour / time.Minute)
	var parts []string
	if days > 0 {
		parts = append(parts, fmt.Sprintf("%dd", days))
	}
	if hours > 0 {
		parts = append(parts, fmt.Sprintf("%dh", hours))
	}
	if mins > 0 {
		parts = append(parts, fmt.Sprintf("%dm", mins))
	}
	return strings.Join(parts, " ")
}
