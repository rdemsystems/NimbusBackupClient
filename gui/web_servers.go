//go:build service

package main

// The web page's changes to the Proxmox Backup Servers and to the
// encryption keys. Each needs the password typed again
// (webui.Caller.ConfirmFor) and is written to the access log with who, from
// where, and the server's name, address and user, or the key's file: never
// a password, an API token's secret, a key or its passphrase.

import (
	"encoding/json"
	"fmt"
	"strings"

	"security"

	"github.com/salvanza/salvanza_client/gui/webui"
)

// What the calls change; tests put stand-ins here.
var (
	webAddServer     = (*App).AddPBSServer
	webUpdateServer  = (*App).UpdatePBSServer
	webDeleteServer  = (*App).DeletePBSServer
	webDefaultServer = (*App).SetDefaultPBSServer
	webPinServer     = (*App).PinPBSServerFingerprint
	webKeyCall       = func(a *App, name string, args []json.RawMessage) (any, error) { return apiCalls[name](a, args) }
)

// Why the password is asked again, shown in the page's password box.
const (
	webWhyServerAdd     = "A backup server receives the backups of this computer, and its login is used for every backup and restore on it."
	webWhyServerChange  = "Changing a backup server changes where backups go and which login and encryption key they use."
	webWhyServerDelete  = "Backup Sets on a removed backup server cannot run or be restored until it is added again."
	webWhyServerDefault = "New Backup Sets and restores use the default backup server."
	webWhyServerPin     = "The pinned certificate decides which server the backups trust as this backup server."
	webWhyKeyGenerate   = "A new encryption key decides who can read the backups made with it."
	webWhyKeyRestrict   = "This changes who may read the encryption key file on this computer."
	webWhyKeyPaper      = "A paper key shows the encryption key itself, which reads every backup made with it."
)

// webServerKeyCalls are the page's server and key changes, as CallerFuncs.
var webServerKeyCalls = []string{
	"AddPBSServer", "UpdatePBSServer", "DeletePBSServer", "SetDefaultPBSServer", "PinPBSServerFingerprint",
	"GenerateEncryptionKeyFile", "RestrictEncryptionKeyFileAccess", "EncryptionPaperKey",
}

// webServerCalls makes the page's server and key changes CallerFuncs of d.
func webServerCalls(a *App, d *webui.Dispatcher) error {
	calls := map[string]webui.CallerFunc{
		"AddPBSServer": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			pbs, err := webNewServerArg(a, args)
			if err != nil {
				return nil, err
			}
			if err := c.ConfirmFor(webWhyServerAdd); err != nil {
				return nil, err
			}
			if err := webAddServer(a, pbs); err != nil {
				return nil, err
			}
			c.Log(webui.EventServerChanged, "Backup server added", webServerFields(pbs)...)
			return nil, nil
		},
		"UpdatePBSServer": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			pbs, err := webServerArg(a, args)
			if err != nil {
				return nil, err
			}
			if err := c.ConfirmFor(webWhyServerChange); err != nil {
				return nil, err
			}
			if err := webUpdateServer(a, pbs); err != nil {
				return nil, err
			}
			c.Log(webui.EventServerChanged, "Backup server changed", webServerFields(pbs)...)
			return nil, nil
		},
		"DeletePBSServer": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			var id string
			if err := webArgs(args, &id); err != nil {
				return nil, err
			}
			fields := webStoredServerFields(a, id)
			if err := c.ConfirmFor(webWhyServerDelete); err != nil {
				return nil, err
			}
			if err := webDeleteServer(a, id); err != nil {
				return nil, err
			}
			c.Log(webui.EventServerChanged, "Backup server removed", fields...)
			return nil, nil
		},
		"SetDefaultPBSServer": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			var id string
			if err := webArgs(args, &id); err != nil {
				return nil, err
			}
			if err := c.ConfirmFor(webWhyServerDefault); err != nil {
				return nil, err
			}
			if err := webDefaultServer(a, id); err != nil {
				return nil, err
			}
			c.Log(webui.EventServerChanged, "Default backup server set", webStoredServerFields(a, id)...)
			return nil, nil
		},
		"PinPBSServerFingerprint": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			var id, fp string
			if err := webArgs(args, &id, &fp); err != nil {
				return nil, err
			}
			if err := c.ConfirmFor(webWhyServerPin); err != nil {
				return nil, err
			}
			if err := webPinServer(a, id, fp); err != nil {
				return nil, err
			}
			c.Log(webui.EventServerChanged, "Backup server certificate pinned",
				append(webStoredServerFields(a, id), "fingerprint", fp)...)
			return nil, nil
		},
	}
	for name, why := range map[string]string{
		"GenerateEncryptionKeyFile":       webWhyKeyGenerate,
		"RestrictEncryptionKeyFileAccess": webWhyKeyRestrict,
		"EncryptionPaperKey":              webWhyKeyPaper,
	} {
		name, why := name, why
		calls[name] = func(c *webui.Caller, args []json.RawMessage) (any, error) {
			var path string
			if err := webArgs(args, &path); err != nil {
				return nil, err
			}
			if err := c.ConfirmFor(why); err != nil {
				return nil, err
			}
			out, err := webKeyCall(a, name, args)
			if err != nil {
				return nil, err
			}
			c.Log(webui.EventKeyChanged, webKeyVerb[name], "file", path)
			return out, nil
		}
	}
	for _, name := range webServerKeyCalls {
		f, ok := calls[name]
		if !ok {
			return fmt.Errorf("web interface: no call for %s", name)
		}
		if name != "EncryptionPaperKey" {
			// A change of the settings or of a key file: an administrator's
			// only (actor.mayChange), before the password is asked again.
			inner := f
			f = func(c *webui.Caller, args []json.RawMessage) (any, error) {
				if err := webAdminOnly(c); err != nil {
					return nil, err
				}
				return inner(c, args)
			}
		}
		if err := d.SetCallerFunc(name, f); err != nil {
			return err
		}
	}
	return nil
}

var webKeyVerb = map[string]string{
	"GenerateEncryptionKeyFile":       "Encryption key made",
	"RestrictEncryptionKeyFileAccess": "Encryption key file locked down to administrators",
	"EncryptionPaperKey":              "Encryption key shown as a paper key",
}

// webNewServerArg reads a new server from the page.
func webNewServerArg(a *App, args []json.RawMessage) (*PBSServer, error) {
	if len(args) != 1 {
		return nil, fmt.Errorf("takes 1 argument, %d given", len(args))
	}
	var pbs PBSServer
	if err := json.Unmarshal(args[0], &pbs); err != nil {
		return nil, fmt.Errorf("argument 1: %w", err)
	}
	if err := webCheckKeyFiles(a, pbs.EncryptionKeyFile, pbs.MasterPubkeyFile); err != nil {
		return nil, err
	}
	return &pbs, nil
}

// webCheckKeyFiles holds the encryption key file and the master public key
// file a server form from the page names to the service's own folder, as the
// key calls are (serviceKeyArg): checking a server's settings opens them as
// the service, and one on a network share would reach that server as the
// computer itself. The path is followed through its links (checkWebReach,
// which reaches no other computer) and must still lead into that folder
// (resolvedPath): a link or junction there to somewhere else is refused. A
// file the settings already use (for any server) is taken as it is: it was
// chosen on this computer. No file is opened here; the service refuses a key
// file that is a link when it reads one (serviceKeyFileCheck).
func webCheckKeyFiles(a *App, files ...string) error {
	dir, err := getConfigDir()
	if err != nil {
		return err
	}
	for _, f := range files {
		f = strings.TrimSpace(f)
		if f == "" || webKeyFileInUse(a, f) {
			continue
		}
		notIn := fmt.Errorf("from the web page a key file is only taken from the service's own folder %s: %s is not in it", dir, quotePath(f))
		if checkWebPath(f) != nil || !pathWithin(f, dir) {
			return notIn
		}
		// Spelled in the folder: it must also lead there.
		leads := fmt.Errorf("from the web page a key file is only taken from the service's own folder %s: %s is in that folder but leads outside it through a symbolic link or junction", dir, quotePath(f))
		if err := checkWebReach(f); err != nil {
			return fmt.Errorf("%w (%w)", leads, err)
		}
		if !keyFileStaysIn(f, dir) {
			return leads
		}
	}
	return nil
}

// webKeyFileInUse reports whether the settings use f already, as a server's
// encryption key or master public key.
func webKeyFileInUse(a *App, f string) bool {
	if a == nil || a.config == nil {
		return false
	}
	used := []string{a.config.EncryptionKeyFile, a.config.MasterPubkeyFile}
	// A copy: another request may add or remove a server meanwhile.
	for _, s := range a.config.serversSnapshot() {
		if s != nil {
			used = append(used, s.EncryptionKeyFile, s.MasterPubkeyFile)
		}
	}
	for _, u := range used {
		if u != "" && u == f {
			return true
		}
	}
	return false
}

// webServerFields are the access log's fields for a server: its id, name,
// address (without any user or password in it), datastore and user, and
// its encryption key's file. Never a secret.
func webServerFields(pbs *PBSServer) []string {
	if pbs == nil {
		return nil
	}
	user := pbs.AuthID
	if user == "" {
		user = pbs.Username
	}
	f := []string{"server", pbs.ID, "name", pbs.Name, "url", security.SanitizeURL(pbs.BaseURL), "datastore", pbs.Datastore, "user", user}
	if pbs.EncryptionKeyFile != "" {
		f = append(f, "key_file", pbs.EncryptionKeyFile)
	}
	return f
}

// webStoredServerFields are webServerFields of the stored server id (only
// its id when it is not known).
func webStoredServerFields(a *App, id string) []string {
	if a.config != nil {
		if pbs, err := a.config.GetPBSServer(id); err == nil && pbs != nil {
			return webServerFields(pbs)
		}
	}
	return []string{"server", id}
}
