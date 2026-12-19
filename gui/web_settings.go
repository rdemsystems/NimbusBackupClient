package main

// The background service's web interface setting (gui/webui, served by the
// service: web_service.go). Compiled into both programs: the app's window
// and the text window change it through the service's API, the installer
// and salvanza-cli webui through the service program or the API, a container
// through its environment. The web page itself can never change it.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/salvanza/salvanza_client/gui/api"
	"github.com/salvanza/salvanza_client/gui/webui"
)

// webSettingsMu keeps two changes of the web setting apart.
var webSettingsMu sync.Mutex

// webControl is the running service's web interface; nil in the app.
var webControl interface {
	// Apply starts, stops or restarts the web interface for the current
	// settings and reports what runs.
	Apply(cfg *Config) api.WebStatus
	Status(cfg *Config) api.WebStatus
	// Unblock lifts the automatic blocks covering addr (an address, a
	// range or "all").
	Unblock(addr string) error
}

// The environment variables of a container (and any other service whose
// environment the administrator sets). They override the stored setting.
const (
	envWeb             = "SALVANZA_WEBUI"               // on | off
	envWebPort         = "SALVANZA_WEBUI_PORT"          // a port number
	envWebListen       = "SALVANZA_WEBUI_LISTEN"        // network | local
	envWebAuth         = "SALVANZA_WEBUI_AUTH"          // password | system | directory
	envWebHosts        = "SALVANZA_WEBUI_HOSTS"         // other host names, commas between
	envWebAllow        = "SALVANZA_WEBUI_ALLOW"         // who may reach it (parseEnvAllow)
	envWebPassword     = "SALVANZA_WEBUI_PASSWORD"      // the first web password
	envWebPasswordFile = "SALVANZA_WEBUI_PASSWORD_FILE" // a file holding it
	envWebAdmins       = "SALVANZA_WEBUI_ADMINS"        // more administrator groups, commas between
	envWebSudoAdmins   = "SALVANZA_WEBUI_SUDO_ADMINS"   // on | off: sudo's ALL rights count
	// The directory sign-in (directory): its servers, certificate
	// authorities, bind name form, base DN, service account and the
	// administrators' group (api.WebDirectory).
	envLDAPURL          = "SALVANZA_WEBUI_LDAP_URL"
	envLDAPCAFile       = "SALVANZA_WEBUI_LDAP_CA_FILE"
	envLDAPUser         = "SALVANZA_WEBUI_LDAP_USER"
	envLDAPBase         = "SALVANZA_WEBUI_LDAP_BASE"
	envLDAPBindDN       = "SALVANZA_WEBUI_LDAP_BIND_DN"
	envLDAPBindPassFile = "SALVANZA_WEBUI_LDAP_BIND_PASSWORD_FILE"
	envLDAPAdminGroup   = "SALVANZA_WEBUI_LDAP_ADMIN_GROUP"
)

// effectiveWebSettings is the stored setting with the environment's
// overrides, and the names of the variables that changed it.
func effectiveWebSettings(stored *api.WebSettings, getenv func(string) string) (api.WebSettings, []string, error) {
	var w api.WebSettings
	if stored != nil {
		w = *stored
	}
	var used []string
	var problems []string
	if v := strings.TrimSpace(getenv(envWeb)); v != "" {
		switch strings.ToLower(v) {
		case "on", "1", "true", "yes":
			w.Enabled = true
		case "off", "0", "false", "no":
			w.Enabled = false
		default:
			problems = append(problems, envWeb+"="+v+" (on or off)")
		}
		used = append(used, envWeb)
	}
	if v := strings.TrimSpace(getenv(envWebPort)); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil || p < 1 || p > 65535 {
			problems = append(problems, envWebPort+"="+v+" (a port number)")
		} else {
			w.Port = p
		}
		used = append(used, envWebPort)
	}
	if v := strings.TrimSpace(getenv(envWebListen)); v != "" {
		switch strings.ToLower(v) {
		case "network", "all":
			w.Network = true
		case "local", "localhost":
			w.Network = false
		default:
			problems = append(problems, envWebListen+"="+v+" (network or local)")
		}
		used = append(used, envWebListen)
	}
	if v := strings.TrimSpace(getenv(envWebAuth)); v != "" {
		switch strings.ToLower(v) {
		case api.WebAuthPassword, api.WebAuthSystem, api.WebAuthDirectory:
			w.Auth = strings.ToLower(v)
		default:
			problems = append(problems, envWebAuth+"="+v+" (password, system or directory)")
		}
		used = append(used, envWebAuth)
	}
	if v := strings.TrimSpace(getenv(envWebAdmins)); v != "" {
		groups := api.ParseGroupList(v)
		if err := (api.WebSettings{AdminGroups: groups}).Validate(); err != nil {
			problems = append(problems, envWebAdmins+" ("+err.Error()+")")
		} else {
			w.AdminGroups = groups
		}
		used = append(used, envWebAdmins)
	}
	if v := strings.TrimSpace(getenv(envWebSudoAdmins)); v != "" {
		switch strings.ToLower(v) {
		case "on", "1", "true", "yes":
			w.SudoAdmins = true
		case "off", "0", "false", "no":
			w.SudoAdmins = false
		default:
			problems = append(problems, envWebSudoAdmins+"="+v+" (on or off)")
		}
		used = append(used, envWebSudoAdmins)
	}
	// The directory: each variable replaces its own part of the stored one.
	var dir api.WebDirectory
	if w.Directory != nil {
		dir = *w.Directory
		dir.URLs = append([]string(nil), w.Directory.URLs...)
	}
	dirUsed := false
	for _, f := range []struct {
		env string
		set func(string)
	}{
		{envLDAPURL, func(v string) { dir.URLs = api.ParseHostList(v) }},
		{envLDAPCAFile, func(v string) { dir.CAFile = v }},
		{envLDAPUser, func(v string) { dir.User = v }},
		{envLDAPBase, func(v string) { dir.Base = v }},
		{envLDAPBindDN, func(v string) { dir.BindDN = v }},
		{envLDAPBindPassFile, func(v string) { dir.BindPasswordFile = v }},
		{envLDAPAdminGroup, func(v string) { dir.AdminGroup = v }},
	} {
		if v := strings.TrimSpace(getenv(f.env)); v != "" {
			f.set(v)
			used = append(used, f.env)
			dirUsed = true
		}
	}
	if dirUsed {
		if err := dir.Validate(); err != nil {
			problems = append(problems, err.Error())
		} else {
			w.Directory = &dir
		}
	}
	if v := strings.TrimSpace(getenv(envWebHosts)); v != "" {
		hosts := api.ParseHostList(v)
		if err := (api.WebSettings{ExtraHosts: hosts}).Validate(); err != nil {
			problems = append(problems, envWebHosts+" ("+err.Error()+")")
		} else {
			w.ExtraHosts = hosts
		}
		used = append(used, envWebHosts)
	}
	if v := strings.TrimSpace(getenv(envWebAllow)); v != "" {
		if a, err := parseEnvAllow(v); err != nil {
			problems = append(problems, envWebAllow+" ("+err.Error()+")")
		} else {
			w.Allow = a
		}
		used = append(used, envWebAllow)
	}
	if len(problems) > 0 {
		return w, used, fmt.Errorf("web interface: environment not understood: %s", strings.Join(problems, ", "))
	}
	return w, used, nil
}

// parseEnvAllow reads SALVANZA_WEBUI_ALLOW, which replaces the stored
// allow list: commas between ranges (CIDR) and single addresses, and the
// words same-network (the real cards' own ranges), tailscale (its two
// ranges), any (every address), local (this computer only, the same as
// nothing else), !card or !range to leave a card or one of its ranges out
// of same-network, and +card or +range to take in an internal one (a
// container or virtual machine network). The list is all of it: same
// network only when it says same-network, !card or +card.
func parseEnvAllow(v string) (api.WebAllow, error) {
	a := api.LocalOnly
	for _, f := range api.ParseAllowList(v) {
		switch strings.ToLower(f) {
		case "same-network", "same_network", "samenetwork":
			a.SameNetworkOff = false
		case "any", "all", "every-address":
			a.Any = true
		case "tailscale":
			a.Ranges = append(a.Ranges, api.TailscaleRanges...)
		case "local", "this-computer":
		default:
			switch {
			case strings.HasPrefix(f, "!"):
				a.SameNetworkOff = false
				a.CardsOff = append(a.CardsOff, strings.TrimPrefix(f, "!"))
			case strings.HasPrefix(f, "+"):
				a.SameNetworkOff = false
				a.CardsOn = append(a.CardsOn, strings.TrimPrefix(f, "+"))
			default:
				a.Ranges = append(a.Ranges, f)
			}
		}
	}
	return a.Normalized()
}

// webCards reads this computer's network cards (a variable for tests).
var webCards = func() []api.NetworkCard {
	cards, _ := api.SystemNetwork()
	return cards
}

// webContainer finds the container the service runs in ("" for none); a
// variable for tests.
var webContainer = api.DetectContainer

// webPasswordHere refuses the web password as the sign-in outside a
// container, where the computer's administrators sign in with their own
// accounts (api.WebPasswordAllowed). Checked when the setting is changed
// and each time the web interface starts (the environment can set it too).
func webPasswordHere() error {
	return api.WebPasswordAllowed(webContainer())
}

// webPasswordFromEnv is the first web password a container was given, ""
// when none. The value is never logged.
func webPasswordFromEnv(getenv func(string) string) (string, error) {
	if path := strings.TrimSpace(getenv(envWebPasswordFile)); path != "" {
		b, err := os.ReadFile(path) // #nosec G304 -- a file the administrator named
		if err != nil {
			return "", fmt.Errorf("%s: %w", envWebPasswordFile, err)
		}
		return strings.TrimRight(string(b), "\r\n"), nil
	}
	return getenv(envWebPassword), nil
}

// webDirectoryAuth makes the "directory" sign-in from its setting: the
// service account's password is read from its file (never stored in the
// settings), with a final line break dropped.
func webDirectoryAuth(d *api.WebDirectory) (*webui.DirectoryAuth, error) {
	if why := d.Ready(); why != "" {
		return nil, fmt.Errorf("sign-in is set to a directory, and %s", why)
	}
	cfg := webui.DirectoryConfig{URLs: d.URLs, CAFile: d.CAFile, UserTemplate: d.User, BaseDN: d.Base,
		BindDN: d.BindDN, AdminGroup: d.AdminGroup}
	if d.BindPasswordFile != "" {
		b, err := os.ReadFile(d.BindPasswordFile) // #nosec G304 -- a file the administrator named
		if err != nil {
			return nil, fmt.Errorf("directory sign-in: the service account's password file: %w", err)
		}
		cfg.BindPassword = strings.TrimRight(string(b), "\r\n")
	}
	return webui.NewDirectoryAuth(cfg)
}

// GetWebInterface reports the service's web interface setting and state.
func (a *App) GetWebInterface() (*api.WebStatus, error) {
	if a.delegated() {
		return a.apiClient.GetWebInterface()
	}
	webSettingsMu.Lock()
	defer webSettingsMu.Unlock()
	return a.webStatusLocked(), nil
}

func (a *App) webStatusLocked() *api.WebStatus {
	if webControl != nil {
		st := webControl.Status(a.config)
		return &st
	}
	var stored api.WebSettings
	if a.config != nil && a.config.WebInterface != nil {
		stored = *a.config.WebInterface
	}
	eff, used, err := effectiveWebSettings(&stored, os.Getenv)
	st := &api.WebStatus{Stored: stored.Public(), Effective: eff.Public(), EnvOverrides: used,
		Allow: api.DescribeAllow(eff.Allow, webCards())}
	if err != nil {
		st.Error = err.Error()
	}
	return st
}

// PreviewWebAllow shows a changed allow list as it would apply on this
// computer, with the warnings for what it widens against the stored one.
// Nothing is changed.
func (a *App) PreviewWebAllow(next api.WebAllow) (*api.AllowPreview, error) {
	if a.delegated() {
		return a.apiClient.PreviewWebAllow(next)
	}
	n, err := next.Normalized()
	if err != nil {
		return nil, err
	}
	webSettingsMu.Lock()
	// Against who may reach it now: this computer only when it is not on
	// the network.
	old := api.LocalOnly
	if a.config != nil && a.config.WebInterface != nil {
		old = api.EffectiveAllow(*a.config.WebInterface)
	}
	webSettingsMu.Unlock()
	cards := webCards()
	return &api.AllowPreview{Allow: n, View: api.DescribeAllow(n, cards), Warnings: api.AllowWidening(old, n, cards)}, nil
}

// SetWebInterface changes the web interface setting; the service starts,
// stops or restarts it at once. The web password is not changed here
// (SetWebPassword).
func (a *App) SetWebInterface(w api.WebSettings) (*api.WebStatus, error) {
	if a.delegated() {
		return a.apiClient.SetWebInterface(w)
	}
	if err := w.Validate(); err != nil {
		return nil, err
	}
	allow, err := w.Allow.Normalized()
	if err != nil {
		return nil, err
	}
	w.Allow = allow
	w.Deny, w.NeverBlock = api.NormalAddrList(w.Deny), api.NormalAddrList(w.NeverBlock)
	// Only turning it on is refused: off must always work.
	if w.Enabled && w.AuthMode() == api.WebAuthPassword {
		if err := webPasswordHere(); err != nil {
			return nil, fmt.Errorf("web interface: %w", err)
		}
	}
	webSettingsMu.Lock()
	defer webSettingsMu.Unlock()
	if a.config == nil {
		a.config = LoadConfig()
	}
	if a.config.WebInterface != nil {
		w.PasswordHash = a.config.WebInterface.PasswordHash
	} else {
		w.PasswordHash = ""
	}
	w.PasswordSet = false
	if w.Enabled && w.AuthMode() == api.WebAuthPassword && w.PasswordHash == "" {
		return nil, errors.New("web interface: set the web password first (salvanza-cli webui password, or the text window)")
	}
	old := a.config.WebInterface
	oldAllow := api.LocalOnly
	if old != nil {
		oldAllow = api.EffectiveAllow(*old)
	}
	a.config.WebInterface = &w
	if err := a.config.Save(); err != nil {
		a.config.WebInterface = old
		return nil, fmt.Errorf("web interface: saving the setting: %w", err)
	}
	cards := webCards()
	writeDebugLog(fmt.Sprintf("Web interface setting changed: on %v, port %d, network %v, sign-in %s, administrator groups %q, sudo rights count %v, own certificate %v, allowed: %s",
		w.Enabled, w.PortOrDefault(), w.Network, w.AuthMode(), w.AdminGroups, w.SudoAdmins, w.CertFile != "", strings.Join(api.DescribeAllow(api.EffectiveAllow(w), cards).Lines, "; ")))
	for _, warn := range api.AllowWidening(oldAllow, api.EffectiveAllow(w), cards) {
		writeDebugLog("Web interface: " + warn)
	}
	writeDebugLog(fmt.Sprintf("Web interface: deny list %q, never blocked %q, blocked address time %d minutes (0: the default)", w.Deny, w.NeverBlock, w.BlockMinutes))
	if webControl != nil {
		st := webControl.Apply(a.config)
		return &st, nil
	}
	return a.webStatusLocked(), nil
}

// SetWebPassword sets the web password, the sign-in of a container or any
// computer set to "password" sign-in; "" removes it. Only its hash is kept.
func (a *App) SetWebPassword(password string) error {
	if a.delegated() {
		return a.apiClient.SetWebPassword(password)
	}
	hash := ""
	if password != "" {
		h, err := webui.HashPassword(password)
		if err != nil {
			return err
		}
		hash = h
	}
	webSettingsMu.Lock()
	defer webSettingsMu.Unlock()
	if a.config == nil {
		a.config = LoadConfig()
	}
	var w api.WebSettings
	if a.config.WebInterface != nil {
		w = *a.config.WebInterface
	}
	old := a.config.WebInterface
	w.PasswordHash, w.PasswordSet = hash, false
	a.config.WebInterface = &w
	if err := a.config.Save(); err != nil {
		a.config.WebInterface = old
		return fmt.Errorf("web interface: saving the password: %w", err)
	}
	if hash == "" {
		writeDebugLog("Web interface: web password removed")
	} else {
		writeDebugLog("Web interface: web password changed")
	}
	if webControl != nil {
		webControl.Apply(a.config)
	}
	return nil
}

// UnblockWebAddress lifts the automatic block of an address blocked after
// repeated incorrect passwords (addr: an address, a range, or "all"). Only
// the service keeps blocks.
func (a *App) UnblockWebAddress(addr string) (*api.WebStatus, error) {
	if a.delegated() {
		return a.apiClient.UnblockWebAddress(addr)
	}
	webSettingsMu.Lock()
	defer webSettingsMu.Unlock()
	if webControl == nil {
		return nil, errors.New("web interface: only the background service blocks addresses, and it does not answer")
	}
	if err := webControl.Unblock(addr); err != nil {
		return nil, fmt.Errorf("web interface: %w", err)
	}
	return a.webStatusLocked(), nil
}

// The calls of the text window, salvanza-cli webui and the app's window.
// Never on the web page's list (web_service.go).
func init() {
	apiCalls["UnblockWebAddress"] = func(a *App, args []json.RawMessage) (interface{}, error) {
		var addr string
		if err := arg(args, 0, &addr); err != nil {
			return nil, err
		}
		return a.UnblockWebAddress(addr)
	}
	apiCalls["GetWebInterface"] = func(a *App, _ []json.RawMessage) (interface{}, error) {
		return a.GetWebInterface()
	}
	apiCalls["SetWebInterface"] = func(a *App, args []json.RawMessage) (interface{}, error) {
		var w api.WebSettings
		if err := arg(args, 0, &w); err != nil {
			return nil, err
		}
		return a.SetWebInterface(w)
	}
	apiCalls["PreviewWebAllow"] = func(a *App, args []json.RawMessage) (interface{}, error) {
		var w api.WebAllow
		if err := arg(args, 0, &w); err != nil {
			return nil, err
		}
		return a.PreviewWebAllow(w)
	}
	apiCalls["SetWebPassword"] = func(a *App, args []json.RawMessage) (interface{}, error) {
		var pw string
		if err := arg(args, 0, &pw); err != nil {
			return nil, err
		}
		return nil, a.SetWebPassword(pw)
	}
}
