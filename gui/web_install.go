//go:build service

package main

// -web-interface and -web-network: the Windows installer's WEBUI and
// WEBUI_NETWORK (and its check boxes), run as SYSTEM before the service
// starts. They change the web interface setting in config.json, as
// salvanza-cli webui does with the service stopped.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/salvanza/salvanza_client/gui/api"
)

// webInstallArgs finds -web-interface and -web-network ("1", "0", or ""
// for no change) in args; ok is false when neither is there. When one is,
// args must hold nothing else: each of the two at most once, with its value
// as the next argument or after "=". Anything more is an error, so the
// command cannot be made to do something else as well.
func webInstallArgs(args []string) (on, network string, ok bool, err error) {
	for _, a := range args {
		name, _, _ := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if strings.HasPrefix(a, "-") && (name == "web-interface" || name == "web-network") {
			ok = true
		}
	}
	if !ok {
		return "", "", false, nil
	}
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, val, hasVal := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !strings.HasPrefix(a, "-") || (name != "web-interface" && name != "web-network") || seen[name] {
			return "", "", true, fmt.Errorf("-web-interface and -web-network take nothing else: %q", a)
		}
		seen[name] = true
		if !hasVal {
			if i+1 >= len(args) {
				return "", "", true, fmt.Errorf("-%s needs a value (1, 0, or empty)", name)
			}
			val = args[i+1]
			i++
		}
		val = strings.TrimSpace(val)
		if val != "" && val != "0" && val != "1" {
			return "", "", true, fmt.Errorf("-%s=%s: give 1, 0, or nothing", name, val)
		}
		if name == "web-interface" {
			on = val
		} else {
			network = val
		}
	}
	return on, network, true, nil
}

// applyWebInstall changes w as the installer's values ask.
func applyWebInstall(w *api.WebSettings, on, network string) error {
	switch on {
	case "":
	case "1":
		w.Enabled = true
	case "0":
		w.Enabled = false
	default:
		return fmt.Errorf("WEBUI=%s: give 1 (on) or 0 (off)", on)
	}
	switch network {
	case "":
	case "1":
		w.Network = true
	case "0":
		w.Network = false
	default:
		return fmt.Errorf("WEBUI_NETWORK=%s: give 1 (network) or 0 (this computer only)", network)
	}
	return nil
}

// runWebInstall is the command: it returns the exit code (0 done, 1 not,
// which fails the install).
func runWebInstall(on, network string) int {
	dir, err := getConfigDir()
	if err == nil {
		if fi, lerr := os.Lstat(dir); lerr != nil || !fi.IsDir() || fi.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			err = fmt.Errorf("the settings folder %s is not a plain folder", dir)
		}
	}
	if err == nil {
		err = hardenConfigDir(dir)
	}
	var saved api.WebSettings
	if err == nil {
		err = api.EditWebSettingsFile(filepath.Join(dir, "config.json"), func(w *api.WebSettings) error {
			if err := applyWebInstall(w, on, network); err != nil {
				return err
			}
			saved = *w
			return nil
		})
	}
	if err != nil {
		writeDebugLog("[Install] web interface setting not changed: " + err.Error())
		fmt.Fprintln(os.Stderr, "web interface setting not changed:", err)
		return 1
	}
	if err := api.MirrorWebSettings(folderName(), saved); err != nil {
		writeDebugLog("[Install] " + err.Error())
	}
	msg := fmt.Sprintf("web interface setting from the installer: on %v, network %v", saved.Enabled, saved.Network)
	writeDebugLog("[Install] " + msg)
	fmt.Println(msg)
	return 0
}
