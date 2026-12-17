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
}

// The environment variables of a container (and any other service whose
// environment the administrator sets). They override the stored setting.
const (
	envWeb             = "SALVANZA_WEBUI"               // on | off
	envWebPort         = "SALVANZA_WEBUI_PORT"          // a port number
	envWebListen       = "SALVANZA_WEBUI_LISTEN"        // network | local
	envWebAuth         = "SALVANZA_WEBUI_AUTH"          // password | system
	envWebHosts        = "SALVANZA_WEBUI_HOSTS"         // other host names, commas between
	envWebPassword     = "SALVANZA_WEBUI_PASSWORD"      // the first web password
	envWebPasswordFile = "SALVANZA_WEBUI_PASSWORD_FILE" // a file holding it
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
		case api.WebAuthPassword, api.WebAuthSystem:
			w.Auth = strings.ToLower(v)
		default:
			problems = append(problems, envWebAuth+"="+v+" (password or system)")
		}
		used = append(used, envWebAuth)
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
	if len(problems) > 0 {
		return w, used, fmt.Errorf("web interface: environment not understood: %s", strings.Join(problems, ", "))
	}
	return w, used, nil
}

// webContainer finds the container the service runs in ("" for none); a
// variable for tests.
var webContainer = api.DetectContainer

// webPasswordHere refuses the web password as the sign-in outside a
// container, where the computer's administrators sign in with their own
// accounts (api.WebPasswordAllowed). Checked when the setting is changed
// and each time the web interface starts (the environment can set it too).
func webPasswordHere() error {
	return api.WebPasswordAllowed(webContainer(), webui.SystemSignInNote() == "")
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
	st := &api.WebStatus{Stored: stored.Public(), Effective: eff.Public(), EnvOverrides: used}
	if err != nil {
		st.Error = err.Error()
	}
	return st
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
	a.config.WebInterface = &w
	if err := a.config.Save(); err != nil {
		a.config.WebInterface = old
		return nil, fmt.Errorf("web interface: saving the setting: %w", err)
	}
	writeDebugLog(fmt.Sprintf("Web interface setting changed: on %v, port %d, network %v, sign-in %s, own certificate %v",
		w.Enabled, w.PortOrDefault(), w.Network, w.AuthMode(), w.CertFile != ""))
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

// The calls of the text window, salvanza-cli webui and the app's window.
// Never on the web page's list (web_service.go).
func init() {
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
	apiCalls["SetWebPassword"] = func(a *App, args []json.RawMessage) (interface{}, error) {
		var pw string
		if err := arg(args, 0, &pw); err != nil {
			return nil, err
		}
		return nil, a.SetWebPassword(pw)
	}
}
