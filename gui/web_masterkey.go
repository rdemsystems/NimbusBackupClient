//go:build service

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/salvanza/salvanza_client/gui/webui"
	"pbscommon"
)

// The master key and a key's passphrase from the web page. The app writes a
// new master key pair to a folder the user picks (a USB stick); from the web
// page the private half goes to the browser as a download instead, and is
// never written on this computer: it belongs away from the computers it
// serves. A key is recovered with a private half picked in the page's folder
// browser, on this computer (a stick plugged in here): it is never sent from
// the browser.

const (
	webWhyMasterCreate  = "The master private key, with its passphrase, opens the copy of the encryption key every backup with this master key stores."
	webWhyMasterRecover = "Recovering a key reads the master private key on this computer and saves the encryption key it opens in the keys folder."
	webWhyKeyPassphrase = "A key's passphrase decides who can unlock it, and the passphrase remembered for scheduled backups is replaced."
)

// webMasterKeyDownload is a new master key pair from the page: the private
// half as a file for the browser to save, and the public half as stored in
// the keys folder.
type webMasterKeyDownload struct {
	Name     string              `json:"name"`
	Data     []byte              `json:"data"`
	Imported MasterPublicKeyInfo `json:"imported"`
}

// webGenerateMasterKey makes the pair (a variable for the tests: a 4096 bit
// key takes seconds).
var webGenerateMasterKey = func(pass []byte) (pub, priv []byte, err error) {
	pub, priv, _, err = pbscommon.GenerateMasterKey(pass)
	return pub, priv, err
}

// webMasterKeySmall refuses a file too large to be a master private key or a
// key copy, before the password is asked (the read checks it again).
func webMasterKeySmall(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if st.Size() > masterKeyMaxFile {
		return fmt.Errorf("%s is too large (over %d KiB) to be what was expected", path, masterKeyMaxFile>>10)
	}
	return nil
}

// webMasterKeyCalls makes the page's master key and passphrase calls
// CallerFuncs of d, each for administrators only, with the password again.
func webMasterKeyCalls(a *App, d *webui.Dispatcher) error {
	calls := map[string]webui.CallerFunc{
		"CreateMasterKeyForWeb": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			var pass string
			if err := webArgs(args, &pass); err != nil {
				return nil, err
			}
			// The rule first, so a passphrase that fails it asks nothing.
			if err := pbscommon.CheckMasterPassphrase([]byte(pass)); err != nil {
				return nil, err
			}
			if err := c.ConfirmFor(webWhyMasterCreate); err != nil {
				return nil, err
			}
			pub, priv, err := webGenerateMasterKey([]byte(pass))
			if err != nil {
				return nil, err
			}
			stored, err := a.storeMasterPublicKey(pub)
			if err != nil {
				return nil, fmt.Errorf("the master key was made, but its public half could not be stored in the keys folder (nothing was downloaded, make it again): %w", err)
			}
			info := describeMasterPublicKey(MasterPublicKeyInfo{Path: stored, Exists: true}, pub)
			c.Log(webui.EventKeyChanged, "Master key made, private half downloaded", "public", stored, "fingerprint", info.Fingerprint)
			name := fmt.Sprintf("master-private-%s.pem", time.Now().Format("2006-01-02"))
			return webMasterKeyDownload{Name: name, Data: priv, Imported: info}, nil
		},
		"RecoverKeyWithMasterKey": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			var req RecoverKeyRequest
			if err := webArgs(args, &req); err != nil {
				return nil, err
			}
			p, err := webLocalFile(req.PrivateKeyFile)
			if err != nil {
				return nil, fmt.Errorf("the master private key: %w", err)
			}
			req.PrivateKeyFile = p
			if err := webMasterKeySmall(p); err != nil {
				return nil, err
			}
			if strings.TrimSpace(req.KeyCopyFile) != "" {
				if req.KeyCopyFile, err = webLocalFile(req.KeyCopyFile); err != nil {
					return nil, fmt.Errorf("the key copy: %w", err)
				}
				if err := webMasterKeySmall(req.KeyCopyFile); err != nil {
					return nil, err
				}
			} else if req.BackupID == "" || req.Unix == 0 {
				return nil, errors.New("choose the snapshot to recover the key from, or a saved key copy")
			}
			if err := c.ConfirmFor(webWhyMasterRecover); err != nil {
				return nil, err
			}
			res, err := a.RecoverKeyWithMasterKey(req)
			if err != nil {
				return nil, err
			}
			from := req.KeyCopyFile
			if from == "" {
				from = fmt.Sprintf("%s/%s/%d", req.BackupType, req.BackupID, req.Unix)
			}
			c.Log(webui.EventKeyChanged, "Encryption key recovered with the master key", "master", req.PrivateKeyFile, "from", from, "file", res.Info.Path, "fingerprint", res.Info.Fingerprint)
			return res, nil
		},
		// The service's own version: the key must be in its folder.
		"ChangeEncryptionKeyPassphrase": func(c *webui.Caller, args []json.RawMessage) (any, error) {
			var path, oldPass, newPass string
			if err := webArgs(args, &path, &oldPass, &newPass); err != nil {
				return nil, err
			}
			// What fails anyway fails before the password is asked: a key
			// outside the service's folder, no new passphrase. (The current
			// passphrase is only tried after it.)
			if _, err := serviceKeyArg(args); err != nil {
				return nil, err
			}
			if newPass == "" {
				return nil, errors.New("give the new passphrase")
			}
			if err := c.ConfirmFor(webWhyKeyPassphrase); err != nil {
				return nil, err
			}
			out, err := webKeyCall(a, "ChangeEncryptionKeyPassphrase", args)
			if err != nil {
				return nil, err
			}
			fp := ""
			if info, ok := out.(EncryptionKeyInfo); ok {
				fp = info.Fingerprint
			}
			c.Log(webui.EventKeyChanged, "Encryption key passphrase changed", "file", path, "fingerprint", fp)
			return out, nil
		},
	}
	for name, f := range calls {
		inner := f
		if err := d.SetCallerFunc(name, func(c *webui.Caller, args []json.RawMessage) (any, error) {
			if err := webAdminGeneral(c); err != nil {
				return nil, err
			}
			return inner(c, args)
		}); err != nil {
			return err
		}
	}
	return nil
}
