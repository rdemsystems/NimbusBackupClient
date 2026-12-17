//go:build service

package main

// -web-interface and -web-network: the Windows installer's WEBUI and
// WEBUI_NETWORK (and its check boxes), run as SYSTEM before the service
// starts. They change the web interface setting in config.json, as
// salvanza-cli web does with the service stopped.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/salvanza/salvanza_client/gui/api"
)

// webInstallArgs finds -web-interface and -web-network ("1", "0", or ""
// for no change) among args; ok is false when neither is there.
func webInstallArgs(args []string) (on, network string, ok bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			continue
		}
		name, val, hasVal := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if name != "web-interface" && name != "web-network" {
			continue
		}
		if !hasVal && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			val = args[i+1]
			i++
		}
		ok = true
		if name == "web-interface" {
			on = strings.TrimSpace(val)
		} else {
			network = strings.TrimSpace(val)
		}
	}
	return on, network, ok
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
	msg := fmt.Sprintf("web interface setting from the installer: on %v, network %v", saved.Enabled, saved.Network)
	writeDebugLog("[Install] " + msg)
	fmt.Println(msg)
	return 0
}
