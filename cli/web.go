package main

// salvanza-cli webui: turn the background service's web interface on or off,
// show its state, and set the web password. It changes the same setting as
// the text window, the Windows installer and a container's environment
// (gui/api/websettings.go). Only an administrator (root, or an elevated
// prompt on Windows) can: the service's token and settings are theirs.

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/salvanza/salvanza_client/gui/api"
	"pbscommon"
	tui "salvanza-tui"
)

func webMain() {
	runGroup("webui", "The background service's web interface: its screens in a browser, over HTTPS, for the computer's administrators.", []subCommand{
		{"status", "show whether it is on, where, and how people sign in", webStatusMain},
		{"on", "turn it on (-network for other computers, -port, -cert and -key, -auth, -hosts)", webOnMain},
		{"off", "turn it off", webOffMain},
		{"password", "set the web password (sign-in for containers, -auth password)", webPasswordMain},
	})
}

// webTarget is the service to change: through its API when it runs, in its
// settings file when it does not.
type webTarget struct {
	client     *api.Client
	configPath string
	running    bool
}

func webFlags(name string) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet("salvanza-cli "+name, flag.ExitOnError)
	tokenFile := fs.String("token-file", "", "the service's api-token file (default: found in the service's settings folder)")
	return fs, tokenFile
}

func openWebTarget(tokenFile string) (*webTarget, error) {
	path := tokenFile
	if path == "" {
		path = tui.DefaultTokenPath()
	}
	t := &webTarget{client: api.NewClient(path), configPath: filepath.Join(filepath.Dir(path), "config.json")}
	_, err := t.client.PublicStatus()
	switch {
	case err == nil:
		t.running = true
		// The token is the administrators' alone: say so plainly.
		if _, rerr := os.ReadFile(path); rerr != nil && os.Getenv("SALVANZA_API_TOKEN") == "" {
			return nil, errors.New("the service's token cannot be read: run this as administrator (Windows) or root (sudo)")
		}
	case api.IsNoAnswer(err):
		t.running = false
	default:
		// Something answers but not as the service: an older service
		// without the public status. Treat it as running; the calls tell.
		t.running = true
	}
	return t, nil
}

// webCallErr makes a refused token or an older service plain.
func webCallErr(err error) error {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "401"), strings.Contains(strings.ToLower(msg), "unauthorized"),
		strings.Contains(strings.ToLower(msg), "permission denied"), strings.Contains(strings.ToLower(msg), "access is denied"):
		return errors.New("the service's token cannot be read or was refused: run this as administrator (Windows) or root (sudo)")
	case strings.Contains(msg, "unknown call"), strings.Contains(msg, "501"):
		return errors.New("this service is older and has no web interface: update it first")
	}
	return err
}

func webStatusMain(name string, args []string) {
	fs, tokenFile := webFlags(name)
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: salvanza-cli webui status [-token-file <file>]\n\nShows whether the service's web interface is on, where it listens, how people sign in, and its certificate.")
	}
	_ = fs.Parse(args)
	t, err := openWebTarget(*tokenFile)
	if err != nil {
		fatal(err)
	}
	if !t.running {
		w, err := api.ReadWebSettingsFile(t.configPath)
		if err != nil {
			fatal(webCallErr(err))
		}
		printWebSettings(os.Stdout, w.Public(), nil)
		fmt.Println("The service is not running: nothing is served now.")
		return
	}
	st, err := t.client.GetWebInterface()
	if err != nil {
		fatal(webCallErr(err))
	}
	printWebStatus(os.Stdout, st)
}

func webOnMain(name string, args []string) {
	fs, tokenFile := webFlags(name)
	port := fs.Int("port", 0, fmt.Sprintf("HTTPS port (default %d, or the one set before)", api.DefaultWebPort))
	network := fs.Bool("network", false, "listen on every address, so other computers can reach it (the default is this computer only)")
	local := fs.Bool("local", false, "listen on 127.0.0.1 only (this computer)")
	cert := fs.String("cert", "", "your own certificate (PEM), with -key; without them the service makes a self-signed one")
	key := fs.String("key", "", "the private key (PEM) of -cert")
	selfSigned := fs.Bool("self-signed", false, "go back to the service's own self-signed certificate")
	auth := fs.String("auth", "", "how people sign in: system (the computer's administrators) or password (the web password)")
	hosts := fs.String("hosts", "", "other host names browsers use to reach it, such as a reverse proxy's, separated by commas (-hosts= removes them)")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: salvanza-cli webui on [-network | -local] [-port <n>] [-cert <file> -key <file> | -self-signed] [-auth system|password] [-hosts <names>]\n\nTurns the service's web interface on. Options not given keep the value set before.\nRun as administrator (Windows) or root.\n\nOptions:")
		fs.PrintDefaults()
	}
	_ = fs.Parse(args)
	hostsGiven := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "hosts" {
			hostsGiven = true
		}
	})
	if fs.NArg() > 0 {
		fs.Usage()
		os.Exit(2)
	}
	if *network && *local {
		fatal(errors.New("give -network or -local, not both"))
	}
	if (*cert == "") != (*key == "") {
		fatal(errors.New("give -cert and -key together"))
	}
	if *selfSigned && *cert != "" {
		fatal(errors.New("give -cert and -key, or -self-signed, not both"))
	}
	if *cert != "" {
		for _, p := range []*string{cert, key} {
			abs, err := filepath.Abs(*p)
			if err != nil {
				fatal(err)
			}
			if _, err := os.Stat(abs); err != nil {
				fatal(err)
			}
			*p = abs
		}
	}
	change := func(w *api.WebSettings) error {
		w.Enabled = true
		if *port != 0 {
			w.Port = *port
		}
		if *network {
			w.Network = true
		}
		if *local {
			w.Network = false
		}
		if *cert != "" {
			w.CertFile, w.KeyFile = *cert, *key
		}
		if *selfSigned {
			w.CertFile, w.KeyFile = "", ""
		}
		if *auth != "" {
			w.Auth = strings.ToLower(*auth)
		}
		if hostsGiven {
			w.ExtraHosts = api.ParseHostList(*hosts)
		}
		return nil
	}
	webChange(*tokenFile, change)
}

func webOffMain(name string, args []string) {
	fs, tokenFile := webFlags(name)
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: salvanza-cli webui off [-token-file <file>]\n\nTurns the service's web interface off (the other settings are kept).")
	}
	_ = fs.Parse(args)
	webChange(*tokenFile, func(w *api.WebSettings) error { w.Enabled = false; return nil })
}

// webChange changes the setting: the running service applies it at once;
// a stopped one finds it in its settings file when it starts.
func webChange(tokenFile string, change func(*api.WebSettings) error) {
	t, err := openWebTarget(tokenFile)
	if err != nil {
		fatal(err)
	}
	if t.running {
		st, err := t.client.GetWebInterface()
		if err != nil {
			fatal(webCallErr(err))
		}
		w := st.Stored
		if err := change(&w); err != nil {
			fatal(err)
		}
		st, err = t.client.SetWebInterface(w)
		if err != nil {
			fatal(webCallErr(err))
		}
		printWebStatus(os.Stdout, st)
		fmt.Println("The running service applied it at once; a browser signed in to it has to sign in again.")
		return
	}
	if !isAdministrator() {
		fatal(errors.New("run this as administrator (Windows) or root (sudo): the service's settings are theirs"))
	}
	var saved api.WebSettings
	err = api.EditWebSettingsFile(t.configPath, func(w *api.WebSettings) error {
		if err := change(w); err != nil {
			return err
		}
		// As the service refuses it (a running one checks this itself).
		if w.Enabled && w.AuthMode() == api.WebAuthPassword {
			if err := api.WebPasswordAllowed(api.DetectContainer(), webSystemAccounts(runtime.GOOS)); err != nil {
				return err
			}
		}
		if w.Enabled && w.AuthMode() == api.WebAuthPassword && w.PasswordHash == "" {
			return errors.New("sign-in with the web password needs one: start the service and run salvanza-cli webui password first")
		}
		saved = *w
		return nil
	})
	if err != nil {
		fatal(webCallErr(err))
	}
	// The Windows installer shows the setting from a copy in the registry,
	// which the service also writes when it starts.
	if err := api.MirrorWebSettings(filepath.Base(filepath.Dir(t.configPath)), saved); err != nil {
		fmt.Fprintln(os.Stderr, "note:", err)
	}
	printWebSettings(os.Stdout, saved.Public(), nil)
	fmt.Println("The service is not running: the setting is saved in " + t.configPath + " and used when it starts.")
}

// webSystemAccounts says whether the service checks the computer's own
// accounts on goos (gui/webui: Windows, Linux and macOS), where the web
// password is for containers only.
func webSystemAccounts(goos string) bool {
	return goos == "windows" || goos == "linux" || goos == "darwin"
}

func webPasswordMain(name string, args []string) {
	fs, tokenFile := webFlags(name)
	clear := fs.Bool("remove", false, "remove the web password")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: salvanza-cli webui password [-remove] [-token-file <file>]\n\nSets the web password, which signs in to the web interface when it is set to\n-auth password (containers, or a computer whose accounts cannot sign in).\nAsked for on the terminal, twice; for scripts it can come from\nSALVANZA_WEBUI_PASSWORD (or its _FILE, _FD and _CMD forms). At least 12\ncharacters. The service keeps only its hash, and must be running.")
		fs.PrintDefaults()
	}
	_ = fs.Parse(args)
	t, err := openWebTarget(*tokenFile)
	if err != nil {
		fatal(err)
	}
	if !t.running {
		fatal(errors.New("the service is not running: start it first (it keeps only the password's hash, which it makes itself)"))
	}
	pw := ""
	if !*clear {
		pw, err = webPasswordInput()
		if err != nil {
			fatal(err)
		}
	}
	if err := t.client.SetWebPassword(pw); err != nil {
		fatal(webCallErr(err))
	}
	if *clear {
		fmt.Println("Web password removed.")
	} else {
		fmt.Println("Web password set. The web interface restarted: a signed in browser has to sign in again.")
	}
}

func webPasswordInput() (string, error) {
	if v, ok, err := pbscommon.SecretFromEnv("SALVANZA_WEBUI_PASSWORD", ""); err != nil {
		return "", err
	} else if ok {
		return v, nil
	}
	pw, err := promptSecret("New web password: ")
	if err != nil {
		return "", fmt.Errorf("unable to read the password (no terminal? SALVANZA_WEBUI_PASSWORD can give it): %w", err)
	}
	again, err := promptSecret("Again: ")
	if err != nil {
		return "", err
	}
	if pw != again {
		return "", errors.New("the two passwords differ")
	}
	return pw, nil
}

func printWebSettings(w io.Writer, s api.WebSettings, env []string) {
	state := "off"
	if s.Enabled {
		state = "on"
	}
	where := "this computer only (127.0.0.1)"
	if s.Network {
		where = "the network (every address)"
	}
	cert := "self-signed, made by the service"
	if s.CertFile != "" {
		cert = s.CertFile + " (key " + s.KeyFile + ")"
	}
	signIn := "the computer's administrators"
	if s.AuthMode() == api.WebAuthPassword {
		signIn = "the web password"
	}
	pw := "not set"
	if s.PasswordSet {
		pw = "set"
	}
	fmt.Fprintf(w, "Web interface: %s\nPort:          %d\nListens on:    %s\nCertificate:   %s\nSign-in:       %s\nWeb password:  %s\n",
		state, s.PortOrDefault(), where, cert, signIn, pw)
	if len(s.ExtraHosts) > 0 {
		fmt.Fprintf(w, "Other names:   %s\n", strings.Join(s.ExtraHosts, ", "))
	}
	if len(env) > 0 {
		fmt.Fprintf(w, "Overridden by: %s (the service's environment)\n", strings.Join(env, ", "))
	}
}

func printWebStatus(w io.Writer, st *api.WebStatus) {
	printWebSettings(w, st.Effective, st.EnvOverrides)
	switch {
	case st.Running:
		fmt.Fprintf(w, "Running:       yes, %s\nFingerprint:   %s\n", st.URL, st.Fingerprint)
	case st.Effective.Enabled:
		fmt.Fprintf(w, "Running:       no: %s\n", st.Error)
	default:
		fmt.Fprintln(w, "Running:       no")
	}
	if st.SignInNote != "" {
		fmt.Fprintln(w, "Note:          "+st.SignInNote)
	}
	if st.Running && st.Effective.Network {
		fmt.Fprintln(w, "Anyone who can reach this computer can open the sign-in page; only administrators can sign in.")
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "salvanza-cli webui:", err)
	os.Exit(1)
}
