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
	"strconv"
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
		{"password", "set the web password (sign-in in Docker, Podman or Kubernetes, -auth password)", webPasswordMain},
		{"allow", "who may reach it on the network: list, add, remove, same-network, card, any, local", webAllowMain},
		{"admins", "more groups whose members are administrators here, such as \"CORP\\Salvanza Admins\" (-sudo on|off: sudo's rights count)", webAdminsMain},
		{"directory", "the directory of -auth directory: LDAPS or StartTLS servers, bind name form, base DN, administrators' group", webDirectoryMain},
		{"deny", "addresses and ranges that may never reach it (the deny list wins over allow): list, add, remove, clear", webDenyMain},
		{"never-block", "addresses never blocked automatically, such as a trusted proxy: list, add, remove, clear", webNeverBlockMain},
		{"blocks", "the addresses blocked after repeated incorrect passwords, and how long a block lasts (-minutes)", webBlocksMain},
		{"unblock", "lift the block of an address (or all)", webUnblockMain},
	})
}

func webAdminsMain(name string, args []string) {
	fs, tokenFile := webFlags(name)
	clearList := fs.Bool("clear", false, "remove every extra administrator group")
	sudo := fs.String("sudo", "", "on: also let in the accounts sudo allows to run every command (Linux); off: not")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), `Usage: salvanza-cli webui admins [-token-file <file>] [-sudo on|off] [-clear] ["group" ...]

Without groups, shows the extra administrator groups. With groups, sets them:
their members sign in to the web interface as administrators of this
computer, beside root and the members of sudo, wheel or admin (Linux), admin
(macOS) or Administrators (Windows). Directory groups count: on Linux through
sssd or winbind, as id <account> shows them; on Windows as DOMAIN\group.
Quote a name with spaces: "CORP\Salvanza Admins". Give the domain: "CORP\Salvanza
Admins" or "Salvanza Admins@corp.example" matches only that domain's group
(CORP and corp.example are one domain when the computer's own join says so).
A name without a domain matches a group of that name in any domain the
computer trusts, and a local one. Run as administrator (Windows) or root.

Options:`)
		fs.PrintDefaults()
	}
	_ = fs.Parse(args)
	groups := api.ParseGroupList(strings.Join(fs.Args(), ","))
	sudoOn, sudoGiven := false, *sudo != ""
	if sudoGiven {
		switch strings.ToLower(*sudo) {
		case "on":
			sudoOn = true
		case "off":
		default:
			fatal(fmt.Errorf("-sudo %q is not on or off", *sudo))
		}
	}
	if *clearList && len(groups) > 0 {
		fatal(errors.New("give groups or -clear, not both"))
	}
	if len(groups) == 0 && !*clearList && !sudoGiven {
		webStatusAdmins(*tokenFile)
		return
	}
	webChange(*tokenFile, func(w *api.WebSettings) error {
		if *clearList {
			w.AdminGroups = nil
		} else if len(groups) > 0 {
			w.AdminGroups = groups
		}
		if sudoGiven {
			w.SudoAdmins = sudoOn
		}
		return nil
	})
}

// webStatusAdmins prints the extra administrator groups.
func webStatusAdmins(tokenFile string) {
	t, err := openWebTarget(tokenFile)
	if err != nil {
		fatal(err)
	}
	var w api.WebSettings
	if t.running {
		st, err := t.client.GetWebInterface()
		if err != nil {
			fatal(webCallErr(err))
		}
		w = st.Effective
	} else if w, err = api.ReadWebSettingsFile(t.configPath); err != nil {
		fatal(webCallErr(err))
	}
	printAdmins(os.Stdout, w)
}

func printAdmins(out io.Writer, w api.WebSettings) {
	groups := "none"
	if len(w.AdminGroups) > 0 {
		q := make([]string, len(w.AdminGroups))
		for i, g := range w.AdminGroups {
			q[i] = strconv.Quote(g)
		}
		groups = strings.Join(q, ", ")
	}
	sudo := "no"
	if w.SudoAdmins {
		sudo = "yes"
	}
	fmt.Fprintf(out, "Admin groups:  %s\n", groups)
	if runtime.GOOS == "linux" || w.SudoAdmins {
		fmt.Fprintf(out, "Sudo admins:   %s (whether accounts sudo allows to run every command may sign in)\n", sudo)
	}
}

func webDirectoryMain(name string, args []string) {
	fs, tokenFile := webFlags(name)
	urls := fs.String("url", "", "the directory's servers, commas between: ldaps://dc1.corp.example or ldap://ldap.corp.example (StartTLS; plain text is never used)")
	ca := fs.String("ca", "", "PEM file of the certificate authorities of the servers' certificates (default: the system's); -ca= clears it")
	user := fs.String("user", "", `the name to bind as, {user} for the account: "{user}@corp.example" (Active Directory) or "uid={user},ou=people,dc=corp,dc=example"`)
	base := fs.String("base", "", "where accounts and groups are searched, such as dc=corp,dc=example")
	bindDN := fs.String("bind-dn", "", "a service account to search for accounts with, when no -user form fits")
	bindPw := fs.String("bind-password-file", "", "a file holding the service account's password (read when the web interface starts; never stored in the settings)")
	group := fs.String("group", "", "the group whose members may sign in: its name (cn) or DN; nested groups count on Active Directory")
	clearAll := fs.Bool("clear", false, "remove the directory setting")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), `Usage: salvanza-cli webui directory [-token-file <file>] [-url <urls>] [-ca <file>] [-user <form>] [-base <dn>]
       [-bind-dn <dn> -bind-password-file <file>] [-group <name or dn>] [-clear]

Without options, shows the directory setting. The directory sign-in
(salvanza-cli webui on -auth directory) checks accounts against Active
Directory or another LDAP directory itself, for a container or NAS whose own
accounts cannot be checked: it binds as the account over TLS, then checks
that it is in the group. Options not given keep the value set before.
Run as administrator (Windows) or root.

Options:`)
		fs.PrintDefaults()
	}
	_ = fs.Parse(args)
	if fs.NArg() > 0 {
		fs.Usage()
		os.Exit(2)
	}
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	delete(given, "token-file")
	if len(given) == 0 {
		t, err := openWebTarget(*tokenFile)
		if err != nil {
			fatal(err)
		}
		var w api.WebSettings
		if t.running {
			st, err := t.client.GetWebInterface()
			if err != nil {
				fatal(webCallErr(err))
			}
			w = st.Effective
		} else if w, err = api.ReadWebSettingsFile(t.configPath); err != nil {
			fatal(webCallErr(err))
		}
		printDirectory(os.Stdout, w.Directory)
		return
	}
	if *clearAll && len(given) > 1 {
		fatal(errors.New("give -clear alone"))
	}
	for _, p := range []*string{ca, bindPw} {
		if *p == "" {
			continue
		}
		abs, err := filepath.Abs(*p)
		if err != nil {
			fatal(err)
		}
		*p = abs
	}
	webChange(*tokenFile, func(w *api.WebSettings) error {
		if *clearAll {
			w.Directory = nil
			return nil
		}
		var d api.WebDirectory
		if w.Directory != nil {
			d = *w.Directory
		}
		if given["url"] {
			d.URLs = api.ParseHostList(*urls)
		}
		if given["ca"] {
			d.CAFile = *ca
		}
		if given["user"] {
			d.User = *user
		}
		if given["base"] {
			d.Base = *base
		}
		if given["bind-dn"] {
			d.BindDN = *bindDN
		}
		if given["bind-password-file"] {
			d.BindPasswordFile = *bindPw
		}
		if given["group"] {
			d.AdminGroup = *group
		}
		w.Directory = &d
		return nil
	})
}

func printDirectory(out io.Writer, d *api.WebDirectory) {
	if d == nil {
		fmt.Fprintln(out, "Directory:     not set")
		return
	}
	val := func(s string) string {
		if s == "" {
			return "-"
		}
		return s
	}
	fmt.Fprintf(out, "Directory:     %s\nCA file:       %s\nBind as:       %s\nBase DN:       %s\nService acct:  %s\nPassword file: %s\nAdmin group:   %s\n",
		val(strings.Join(d.URLs, ", ")), val(d.CAFile), val(d.User), val(d.Base), val(d.BindDN), val(d.BindPasswordFile), val(d.AdminGroup))
	if why := d.Ready(); why != "" {
		fmt.Fprintln(out, "Not complete:  "+why)
	}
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
		printWebSettings(os.Stdout, w.Public(), nil, nil)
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
	network := fs.Bool("network", false, "listen on every address, so other computers can reach it: those on the same network unless salvanza-cli webui allow says otherwise (without it, this computer only)")
	local := fs.Bool("local", false, "listen on 127.0.0.1 only (this computer)")
	cert := fs.String("cert", "", "your own certificate (PEM), with -key; without them the service makes a self-signed one")
	key := fs.String("key", "", "the private key (PEM) of -cert")
	selfSigned := fs.Bool("self-signed", false, "go back to the service's own self-signed certificate")
	auth := fs.String("auth", "", "how people sign in: system (the computer's administrators), password (the web password) or directory (salvanza-cli webui directory)")
	hosts := fs.String("hosts", "", "other host names browsers use to reach it, such as a reverse proxy's, separated by commas (-hosts= removes them)")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: salvanza-cli webui on [-network | -local] [-port <n>] [-cert <file> -key <file> | -self-signed] [-auth system|password|directory] [-hosts <names>]\n\nTurns the service's web interface on. Options not given keep the value set before.\nRun as administrator (Windows) or root.\n\nOptions:")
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
	var warnings []string
	change := func(w *api.WebSettings) error {
		old := api.LocalOnly // off: nobody, so warn as from this computer only
		if w.Enabled {
			old = api.EffectiveAllow(*w)
		}
		defer func() { warnings = api.AllowWidening(old, api.EffectiveAllow(*w), webCards()) }()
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
	// -network widens who may reach it from this computer only to the
	// allow list: what is new is warned of, as webui allow does.
	for _, warn := range warnings {
		fmt.Println("Warning: " + warn)
	}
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
			if err := api.WebPasswordAllowed(api.DetectContainer()); err != nil {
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
	printWebSettings(os.Stdout, saved.Public(), nil, nil)
	fmt.Println("The service is not running: the setting is saved in " + t.configPath + " and used when it starts.")
}

func webPasswordMain(name string, args []string) {
	fs, tokenFile := webFlags(name)
	clear := fs.Bool("remove", false, "remove the web password")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: salvanza-cli webui password [-remove] [-token-file <file>]\n\nSets the web password, which signs in to the web interface when it is set to\n-auth password (in an application container only: Docker, Podman, Kubernetes or\na Windows container; refused on a computer with its own accounts, an LXC, LXD,\nProxmox or systemd-nspawn container included).\nAsked for on the terminal, twice; for scripts it can come from\nSALVANZA_WEBUI_PASSWORD (or its _FILE, _FD and _CMD forms). At least 12\ncharacters. The service keeps only its hash, and must be running.")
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

func printWebSettings(w io.Writer, s api.WebSettings, env []string, allow *api.AllowView) {
	state := "off"
	if s.Enabled {
		state = "on"
	}
	where := "this computer only (127.0.0.1)"
	if s.Network {
		where = "the network"
	}
	cert := "self-signed, made by the service"
	if s.CertFile != "" {
		cert = s.CertFile + " (key " + s.KeyFile + ")"
	}
	signIn := "the computer's administrators"
	switch s.AuthMode() {
	case api.WebAuthPassword:
		signIn = "the web password"
	case api.WebAuthDirectory:
		signIn = "a directory's accounts (salvanza-cli webui directory)"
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
	switch s.AuthMode() {
	case api.WebAuthSystem:
		printAdmins(w, s)
	case api.WebAuthDirectory:
		printDirectory(w, s.Directory)
	}
	if allow == nil {
		v := api.DescribeAllow(s.Allow, webCards())
		allow = &v
	}
	printAllow(w, *allow, s.Network)
	if len(env) > 0 {
		fmt.Fprintf(w, "Overridden by: %s (the service's environment)\n", strings.Join(env, ", "))
	}
}

// webCards reads this computer's network cards.
func webCards() []api.NetworkCard {
	cards, _ := api.SystemNetwork()
	return cards
}

// quoteCardName puts a card name in double quotes when it holds a space or
// a quote, so the printed command can be pasted as it stands (for example
// "VMware Network Adapter VMnet1"). Double quotes work in cmd, PowerShell
// and POSIX shells alike.
func quoteCardName(name string) string {
	if !strings.ContainsAny(name, " \t\"'") {
		return name
	}
	return `"` + strings.ReplaceAll(name, `"`, `\"`) + `"`
}

// printAllow prints who may reach the web interface, each range as first
// to last address and how many.
func printAllow(w io.Writer, v api.AllowView, network bool) {
	note := ""
	if !network {
		note = " (used when it is on the network: salvanza-cli webui on -network)"
	}
	fmt.Fprintf(w, "Allowed from:%s\n", note)
	for _, l := range v.Lines {
		fmt.Fprintln(w, "  "+l)
	}
	if v.SameNetwork {
		for _, c := range v.Cards {
			switch {
			case c.On:
			case c.DefaultOff == "internal":
				fmt.Fprintf(w, "  (not included, internal: %s, %s; salvanza-cli webui allow card %s on)\n", c.Label, c.Display, quoteCardName(c.Name))
			case c.DefaultOff != "":
				// A public or very wide range (not recommended): taken in by
				// its range only.
				kind := "public range"
				if c.DefaultOff == "wide" {
					kind = "very wide range"
				}
				fmt.Fprintf(w, "  (not included, %s, not recommended: %s, %s; salvanza-cli webui allow card %s on)\n", kind, c.Label, c.Display, c.Range)
			default:
				fmt.Fprintf(w, "  (left out: %s, %s)\n", c.Label, c.Display)
			}
		}
	}
}

func printWebStatus(w io.Writer, st *api.WebStatus) {
	var allow *api.AllowView
	if len(st.Allow.Lines) > 0 {
		allow = &st.Allow
	}
	printWebSettings(w, st.Effective, st.EnvOverrides, allow)
	if len(st.Effective.Deny) > 0 {
		printAddrList(w, "Deny list", st.Effective.Deny)
	}
	if len(st.Effective.NeverBlock) > 0 {
		printAddrList(w, "Never blocked", st.Effective.NeverBlock)
	}
	if st.Running {
		printBlocks(w, st)
	}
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
	if st.ContainerNote != "" {
		fmt.Fprintln(w, "Note:          "+st.ContainerNote)
	}
	if fw := st.Firewall; fw != nil {
		rule := "no rule"
		if fw.Rule {
			rule = "rule present"
		}
		fmt.Fprintf(w, "Firewall:      %s (%s)\n", rule, fw.Note)
		if fw.Warning != "" {
			fmt.Fprintln(w, "Warning:       "+fw.Warning)
		}
	}
	if st.NATWarning != "" {
		fmt.Fprintln(w, "Warning:       "+st.NATWarning)
	}
	if st.Running && st.Effective.Network {
		if st.Effective.Allow.Any {
			fmt.Fprintln(w, "Anyone who can reach this computer can open the sign-in page; only administrators can sign in.")
		} else {
			fmt.Fprintln(w, "Only the addresses above can open the sign-in page; only administrators can sign in.")
		}
	}
}

func webAllowMain(name string, args []string) {
	fs, tokenFile := webFlags(name)
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), `Usage: salvanza-cli webui allow [-token-file <file>] [list]
       salvanza-cli webui allow add <range|address|tailscale>...
       salvanza-cli webui allow remove <range|address|tailscale>...
       salvanza-cli webui allow same-network on|off
       salvanza-cli webui allow card <card name|card range> on|off
       salvanza-cli webui allow any on|off
       salvanza-cli webui allow local

Who may reach the web interface when it is on the network. This computer
always may (in a Docker, Podman or Kubernetes container on the network, only
when listed). same-network, on unless turned off, is the range each network
card is set to (read again as the cards change); container and virtual
machine networks (docker0, virbr0 and the like), Tailscale's card and other
tunnels and VPNs (tun0, wg0, OpenVPN, WireGuard), public ranges and very
wide ones are listed but not included unless taken in with card (a public or
very wide range by its range). card leaves one card, or one of its ranges,
out or takes it in; add lists more ranges (192.168.10.0/24, fd00::/64) and
single addresses, and tailscale adds Tailscale's two ranges; any allows
every address (not recommended); local is this computer only, nothing else.
Each range is shown as its first and last address and how many it holds.
To reach the web interface from outside, use WireGuard or Tailscale rather
than port forwarding or a DMZ.

Options:`)
		fs.PrintDefaults()
	}
	_ = fs.Parse(args)
	rest := fs.Args()
	if len(rest) == 0 || rest[0] == "list" {
		if len(rest) > 1 {
			fs.Usage()
			os.Exit(2)
		}
		webAllowList(*tokenFile)
		return
	}
	cards := webCards()
	change, err := webAllowChange(rest, cards)
	if err != nil {
		fmt.Fprintln(os.Stderr, "salvanza-cli webui allow:", err)
		fs.Usage()
		os.Exit(2)
	}
	var warnings, notes []string
	var network bool
	webChange(*tokenFile, func(w *api.WebSettings) error {
		// Against who may reach it now (this computer only when it is not on
		// the network), so the warnings are of what is new.
		old := api.EffectiveAllow(*w)
		next, n, err := change(w.Allow)
		if err != nil {
			return err
		}
		if next, err = next.Normalized(); err != nil {
			return err
		}
		w.Allow = next
		warnings = api.AllowWidening(old, api.EffectiveAllow(*w), cards)
		notes = n
		network = w.Network
		return nil
	})
	for _, warn := range warnings {
		fmt.Println("Warning: " + warn)
	}
	for _, n := range notes {
		fmt.Println("Note: " + n)
	}
	if !network {
		fmt.Println("The web interface is not on the network now, so this applies once it is (salvanza-cli webui on -network).")
	}
}

// webAllowList prints who may reach the web interface.
func webAllowList(tokenFile string) {
	t, err := openWebTarget(tokenFile)
	if err != nil {
		fatal(err)
	}
	if t.running {
		st, err := t.client.GetWebInterface()
		if err != nil {
			fatal(webCallErr(err))
		}
		v := st.Allow
		if len(v.Lines) == 0 {
			v = api.DescribeAllow(st.Effective.Allow, webCards())
		}
		printAllow(os.Stdout, v, st.Effective.Network)
		if len(st.EnvOverrides) > 0 {
			fmt.Printf("Overridden by: %s (the service's environment)\n", strings.Join(st.EnvOverrides, ", "))
		}
		return
	}
	w, err := api.ReadWebSettingsFile(t.configPath)
	if err != nil {
		fatal(webCallErr(err))
	}
	printAllow(os.Stdout, api.DescribeAllow(w.Allow, webCards()), w.Network)
}

// allowChange is a change to the allow list, with notes on what it does.
type allowChange func(api.WebAllow) (api.WebAllow, []string, error)

// plain is an allowChange without notes.
func plain(f func(api.WebAllow) (api.WebAllow, error)) allowChange {
	return func(a api.WebAllow) (api.WebAllow, []string, error) {
		a, err := f(a)
		return a, nil, err
	}
}

// webAllowChange reads an allow command's words into the change it makes;
// cards are this computer's network cards (for card on).
func webAllowChange(args []string, cards []api.NetworkCard) (allowChange, error) {
	onOff := func(i int) (bool, error) {
		if len(args) != i+1 {
			return false, errors.New(args[0] + ": give on or off")
		}
		switch strings.ToLower(args[i]) {
		case "on":
			return true, nil
		case "off":
			return false, nil
		}
		return false, fmt.Errorf("%s: %q is not on or off", args[0], args[i])
	}
	entries := func() ([]string, error) {
		if len(args) < 2 {
			return nil, errors.New(args[0] + ": give at least one range or address")
		}
		var out []string
		for _, a := range args[1:] {
			for _, f := range api.ParseAllowList(a) {
				if strings.EqualFold(f, "tailscale") {
					out = append(out, api.TailscaleRanges...)
					continue
				}
				p, err := api.ParseAllowEntry(f)
				if err != nil {
					return nil, err
				}
				out = append(out, api.AllowEntryString(p))
			}
		}
		return out, nil
	}
	switch strings.ToLower(args[0]) {
	case "add":
		add, err := entries()
		if err != nil {
			return nil, err
		}
		return plain(func(a api.WebAllow) (api.WebAllow, error) {
			a.Ranges = append(append([]string(nil), a.Ranges...), add...)
			return a, nil
		}), nil
	case "remove":
		rm, err := entries()
		if err != nil {
			return nil, err
		}
		return plain(func(a api.WebAllow) (api.WebAllow, error) {
			gone := map[string]bool{}
			for _, r := range rm {
				gone[r] = true
			}
			var keep []string
			found := map[string]bool{}
			for _, r := range a.Ranges {
				s := r
				if p, err := api.ParseAllowEntry(r); err == nil {
					s = api.AllowEntryString(p)
				}
				if gone[s] {
					found[s] = true
					continue
				}
				keep = append(keep, r)
			}
			for _, r := range rm {
				if !found[r] {
					return a, fmt.Errorf("%s is not on the list", r)
				}
			}
			a.Ranges = keep
			return a, nil
		}), nil
	case "same-network":
		on, err := onOff(1)
		if err != nil {
			return nil, err
		}
		return plain(func(a api.WebAllow) (api.WebAllow, error) { a.SameNetworkOff = !on; return a, nil }), nil
	case "any":
		on, err := onOff(1)
		if err != nil {
			return nil, err
		}
		return plain(func(a api.WebAllow) (api.WebAllow, error) { a.Any = on; return a, nil }), nil
	case "card":
		if len(args) < 2 {
			return nil, errors.New("card: give a card's name or range, then on or off")
		}
		on, err := onOff(2)
		if err != nil {
			return nil, err
		}
		card := args[1]
		if p, err := api.ParseAllowEntry(card); err == nil && strings.Contains(card, "/") {
			card = p.String()
		}
		without := func(list []string) []string {
			var out []string
			for _, c := range list {
				if !strings.EqualFold(c, card) {
					out = append(out, c)
				}
			}
			return out
		}
		return func(a api.WebAllow) (api.WebAllow, []string, error) {
			a.CardsOff, a.CardsOn = without(a.CardsOff), without(a.CardsOn)
			if !on {
				a.CardsOff = append(a.CardsOff, card)
				return a, nil, nil
			}
			var notes []string
			// On takes in a range off by default (an internal card, a public
			// or very wide range) by its name or range. For a card that also
			// has ranges of the same network, on only stops leaving it out:
			// its ranges off by default stay out unless named one by one.
			var real, off []api.NetworkCard
			for _, c := range cards {
				if strings.EqualFold(c.Name, card) || c.Range.Masked().String() == card {
					if c.DefaultOff() == "" {
						real = append(real, c)
					} else {
						off = append(off, c)
					}
				}
			}
			if len(real) == 0 {
				a.CardsOn = append(a.CardsOn, card)
			}
			if len(real) > 0 {
				for _, c := range off {
					notes = append(notes, fmt.Sprintf("%s on %s stays out (%s): salvanza-cli webui allow card %s on takes it in.",
						c.Range.Masked(), c.Name, c.DefaultOff(), c.Range.Masked()))
				}
			}
			if a.SameNetworkOff {
				notes = append(notes, "same network is off, so no card is included until salvanza-cli webui allow same-network on.")
			}
			return a, notes, nil
		}, nil
	case "local":
		if len(args) != 1 {
			return nil, errors.New("local: nothing more is given")
		}
		return plain(func(api.WebAllow) (api.WebAllow, error) { return api.LocalOnly, nil }), nil
	}
	return nil, fmt.Errorf("%q is not list, add, remove, same-network, card, any or local", args[0])
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "salvanza-cli webui:", err)
	os.Exit(1)
}
