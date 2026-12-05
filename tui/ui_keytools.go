package tui

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"pbscommon"
)

// The key tools of the server editor's Encryption step, as salvanza-cli key
// and the desktop app have them: a copy of the key file, a new passphrase
// for a key that has one, a master key (made here, or a public key file
// used), and a lost key recovered with the master key. Passphrases are typed
// into masked fields and never shown; the master key's private half is made
// and read in this process only and never handed to the service.

// keyForm shows a small form over the editor; done closes it.
func (e *serverEditor) keyForm(page, title string, height int, build func(f *tview.Form, done func())) {
	a := e.a
	form := styleForm(tview.NewForm())
	form.SetTitle(" " + title + " ")
	done := func() {
		a.pages.RemovePage(page)
		a.modal = true // back to the server editor
		if _, front := e.pages.GetFrontPage(); front != nil {
			a.app.SetFocus(front)
		}
	}
	build(form, done)
	form.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev.Key() == tcell.KeyEscape {
			done()
			return nil
		}
		return ev
	})
	box := tview.NewFlex().AddItem(nil, 0, 1, false).
		AddItem(tview.NewFlex().SetDirection(tview.FlexRow).AddItem(nil, 0, 1, false).AddItem(form, height, 0, true).AddItem(nil, 0, 1, false), 90, 0, true).
		AddItem(nil, 0, 1, false)
	a.pages.AddPage(page, box, true, true)
	a.app.SetFocus(form)
}

// tools returns the backend's key tools, or says they are missing.
func (e *serverEditor) tools() (keyTools, bool) {
	kt, ok := keyToolsOf(e.a.be)
	if !ok {
		e.a.errorBox("This backend has no key tools.")
	}
	return kt, ok
}

// openKeyTools lists the key tools.
func (e *serverEditor) openKeyTools() {
	a := e.a
	list := tview.NewList().ShowSecondaryText(true)
	list.SetBorder(true).SetTitle(" Key tools ").SetBackgroundColor(colBg)
	list.SetMainTextColor(colText).SetSecondaryTextColor(colDim).SetSelectedBackgroundColor(colSel).SetSelectedTextColor(colWhite)
	closeList := func() {
		a.pages.RemovePage("keytools")
		a.modal = true
		if _, front := e.pages.GetFrontPage(); front != nil {
			a.app.SetFocus(front)
		}
	}
	item := func(text, more string, key rune, f func()) {
		list.AddItem(text, more, key, func() { closeList(); f() })
	}
	item("Save a copy of the key file", "to a USB stick, say: without the key the backups cannot be restored", '1', e.saveKeyCopy)
	item("Change the key's passphrase", "only for a key that has one; the key and its backups stay the same", '2', e.changePassphrase)
	item("Create a master key", "a key pair whose public half each backup stores a key copy with", '3', e.createMasterKey)
	item("Use a master public key file", "a master-public.pem made here, by the app, salvanza-cli or Proxmox", '4', e.importMasterKey)
	item("Show the master public key", "its fingerprint and size", '5', e.showMasterKey)
	item("Recover a lost key with the master key", "from a snapshot's key copy, with the master private key", '6', e.recoverKey)
	list.AddItem("Close", "", 'q', closeList)
	list.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev.Key() == tcell.KeyEscape {
			closeList()
			return nil
		}
		return ev
	})
	box := tview.NewFlex().AddItem(nil, 0, 1, false).
		AddItem(tview.NewFlex().SetDirection(tview.FlexRow).AddItem(nil, 0, 1, false).AddItem(list, 16, 0, true).AddItem(nil, 0, 1, false), 84, 0, true).
		AddItem(nil, 0, 1, false)
	a.pages.AddPage("keytools", box, true, true)
	a.app.SetFocus(list)
}

// saveKeyCopy writes a copy of the server's key file where the user says,
// never over a file, and checks it reads back as the same key.
func (e *serverEditor) saveKeyCopy() {
	a := e.a
	path := e.keyPath()
	if path == "" {
		a.infoBox("No key file is set for this server.")
		return
	}
	kt, ok := e.tools()
	if !ok {
		return
	}
	home, _ := os.UserHomeDir()
	dest := tview.NewInputField().SetLabel("Save the copy as ").SetFieldWidth(60).SetText(filepath.Join(home, filepath.Base(path)))
	e.keyForm("keycopy", "Save a copy of the key file", 10, func(f *tview.Form, done func()) {
		f.AddFormItem(dest)
		addHint(f, tag(colDim)+"Keep the copy away from this computer. A key with a passphrase stays protected by it.", 2)
		f.AddButton("Save", func() {
			to := strings.TrimSpace(dest.GetText())
			done()
			go func() {
				fp, err := saveKeyCopyTo(kt, path, to)
				a.app.QueueUpdateDraw(func() {
					if err != nil {
						a.errorBox(describeErr(err))
						return
					}
					a.infoBox(fmt.Sprintf("A copy of the key was saved:\n%s\n\nFingerprint:\n%s\n\nKeep it somewhere safe, away from this computer.", to, fp))
				})
			}()
		})
		f.AddButton("Cancel", done)
	})
}

// saveKeyCopyTo writes the key at path to dest (owner only, never over a
// file) and returns its fingerprint once the copy reads back as that key.
func saveKeyCopyTo(kt keyTools, path, dest string) (string, error) {
	if dest == "" {
		return "", errors.New("give the path for the copy")
	}
	data, err := kt.KeyFileData(path)
	if err != nil {
		return "", err
	}
	cfg, err := pbscommon.ParseKeyConfig(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
	if err != nil {
		return "", err
	}
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- where the user asked for the copy
	if err != nil {
		if os.IsExist(err) {
			return "", fmt.Errorf("%s already exists: choose another name", dest)
		}
		return "", err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(dest)
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	back, err := pbscommon.LoadKeyConfig(dest)
	if err != nil || back.Fingerprint != cfg.Fingerprint {
		return "", fmt.Errorf("the copy at %s does not read back as the same key", dest)
	}
	return cfg.Fingerprint, nil
}

// changePassphrase gives the server's key a new passphrase.
func (e *serverEditor) changePassphrase() {
	a := e.a
	path := e.keyPath()
	if path == "" {
		a.infoBox("No key file is set for this server.")
		return
	}
	kt, ok := e.tools()
	if !ok {
		return
	}
	masked := func(label string) *tview.InputField {
		return tview.NewInputField().SetLabel(label).SetFieldWidth(40).SetMaskCharacter('*')
	}
	cur, n1, n2 := masked("Current passphrase "), masked("New passphrase "), masked("New passphrase again ")
	e.keyForm("keypass", "Change the key's passphrase", 15, func(f *tview.Form, done func()) {
		f.AddFormItem(cur).AddFormItem(n1).AddFormItem(n2)
		addHint(f, tag(colDim)+"The key stays the same, so its backups still restore. Copies made earlier keep the old passphrase. A passphrase the service remembers for it is replaced.", 2)
		f.AddButton("Change", func() {
			old, p1, p2 := cur.GetText(), n1.GetText(), n2.GetText()
			if len(p1) < 5 {
				a.errorBox("The new passphrase needs at least 5 characters.")
				return
			}
			if p1 != p2 {
				a.errorBox("The two new passphrases are not the same.")
				return
			}
			done()
			go func() {
				info, err := kt.ChangeKeyPassphrase(path, old, p1)
				a.app.QueueUpdateDraw(func() {
					if err != nil {
						a.errorBox(describeErr(err))
						return
					}
					e.keyPass.SetText("")
					a.forgetKeyInfo(path)
					a.infoBox("The passphrase was changed.\n\n" + describeKey(info) + "\n\nMake a new copy of the key file: older copies need the old passphrase.")
				})
			}()
		})
		f.AddButton("Cancel", done)
	})
}

// createMasterKey makes a master key pair in a folder the user names (here,
// in this process), stores its public half in the service's keys folder and
// sets it for the server.
func (e *serverEditor) createMasterKey() {
	a := e.a
	kt, ok := e.tools()
	if !ok {
		return
	}
	home, _ := os.UserHomeDir()
	dir := tview.NewInputField().SetLabel("Folder ").SetFieldWidth(60).SetText(home)
	p1 := tview.NewInputField().SetLabel("Passphrase ").SetFieldWidth(40).SetMaskCharacter('*')
	p2 := tview.NewInputField().SetLabel("Passphrase again ").SetFieldWidth(40).SetMaskCharacter('*')
	e.keyForm("mastercreate", "Create a master key", 19, func(f *tview.Form, done func()) {
		f.AddFormItem(dir).AddFormItem(p1).AddFormItem(p2)
		addHint(f, tag(colWarn)+"master-private.pem and its passphrase are the only way to open the key copies. Keep them away from this computer (a USB stick in a drawer, a password manager). This window never stores them. Lose them and a lost key cannot be recovered, by anyone.", 4)
		f.AddButton("Create", func() {
			folder, pass, again := strings.TrimSpace(dir.GetText()), p1.GetText(), p2.GetText()
			if len(pass) < 5 {
				a.errorBox("The passphrase needs at least 5 characters.")
				return
			}
			if pass != again {
				a.errorBox("The two passphrases are not the same.")
				return
			}
			done()
			a.setFlash("making a 4096 bit master key ...")
			go func() {
				priv, info, err := makeMasterKey(kt, folder, []byte(pass))
				a.app.QueueUpdateDraw(func() {
					if err != nil {
						a.errorBox(describeErr(err))
						return
					}
					e.masterKey.SetText(info.Path)
					a.setFlash("master key made")
					a.infoBox(fmt.Sprintf("The master key was made.\n\nPrivate half: %s\nMove it off this computer now.\n\nPublic half, set for this server:\n%s\nFingerprint %s\n\nSave the server to use it.", priv, info.Path, info.Fingerprint))
				})
			}()
		})
		f.AddButton("Cancel", done)
	})
}

// makeMasterKey writes a new pair in folder and stores its public half.
func makeMasterKey(kt keyTools, folder string, pass []byte) (string, MasterKeyInfo, error) {
	if st, err := os.Stat(folder); err != nil || !st.IsDir() {
		return "", MasterKeyInfo{}, fmt.Errorf("%s is not a folder", folder)
	}
	pubPath, privPath := filepath.Join(folder, "master-public.pem"), filepath.Join(folder, "master-private.pem")
	pub, priv, _, err := pbscommon.GenerateMasterKey(pass)
	if err != nil {
		return "", MasterKeyInfo{}, err
	}
	if err := pbscommon.StoreMasterKeyPair(pubPath, privPath, pub, priv, false); err != nil {
		return "", MasterKeyInfo{}, err
	}
	info, err := kt.StoreMasterPublicKey(pub)
	if err != nil {
		return privPath, MasterKeyInfo{}, fmt.Errorf("the master key was made in %s, but its public half could not be stored: %w", folder, err)
	}
	return privPath, info, nil
}

// importMasterKey stores a master public key file and sets it.
func (e *serverEditor) importMasterKey() {
	a := e.a
	kt, ok := e.tools()
	if !ok {
		return
	}
	path := tview.NewInputField().SetLabel("master-public.pem ").SetFieldWidth(60)
	e.keyForm("masterimport", "Use a master public key file", 10, func(f *tview.Form, done func()) {
		f.AddFormItem(path)
		addHint(f, tag(colDim)+"Only the public half: the private half stays away from this computer.", 2)
		f.AddButton("Use", func() {
			p := strings.TrimSpace(path.GetText())
			done()
			go func() {
				info, err := importMasterKeyFile(kt, p)
				a.app.QueueUpdateDraw(func() {
					if err != nil {
						a.errorBox(describeErr(err))
						return
					}
					e.masterKey.SetText(info.Path)
					a.infoBox(fmt.Sprintf("Master public key set:\n%s\n%d bits, fingerprint %s\n\nSave the server to use it.", info.Path, info.Length, info.Fingerprint))
				})
			}()
		})
		f.AddButton("Cancel", done)
	})
}

func importMasterKeyFile(kt keyTools, path string) (MasterKeyInfo, error) {
	if path == "" {
		return MasterKeyInfo{}, errors.New("give the path of master-public.pem")
	}
	data, err := os.ReadFile(path) // #nosec G304 -- the file the user names
	if err != nil {
		return MasterKeyInfo{}, err
	}
	if bytes.Contains(data, []byte("PRIVATE KEY")) {
		return MasterKeyInfo{}, errors.New("that is a master PRIVATE key: give the public half (master-public.pem)")
	}
	return kt.StoreMasterPublicKey(data)
}

func (e *serverEditor) showMasterKey() {
	a := e.a
	path := strings.TrimSpace(e.masterKey.GetText())
	if path == "" {
		a.infoBox("No master public key is set for this server: backups to it store no key copy.")
		return
	}
	kt, ok := e.tools()
	if !ok {
		return
	}
	go func() {
		info, err := kt.MasterKeyInfo(path)
		a.app.QueueUpdateDraw(func() {
			switch {
			case err != nil:
				a.errorBox(describeErr(err))
			case !info.Usable:
				a.errorBox(path + "\n\nNot usable: " + info.Reason)
			default:
				a.infoBox(fmt.Sprintf("%s\n\nMaster public key, %d bits\nFingerprint %s\n\nEach backup to this server stores a copy of the encryption key, locked with it.", path, info.Length, info.Fingerprint))
			}
		})
	}()
}

// recoverKey opens a key copy with the master private key and stores the
// key in the keys folder again (without a passphrase, as Generate makes
// them), then sets it as the server's key.
func (e *serverEditor) recoverKey() {
	a := e.a
	kt, ok := e.tools()
	if !ok {
		return
	}
	priv := tview.NewInputField().SetLabel("master-private.pem ").SetFieldWidth(60)
	pass := tview.NewInputField().SetLabel("Its passphrase ").SetFieldWidth(40).SetMaskCharacter('*')
	copyFile := tview.NewInputField().SetLabel("Saved key copy ").SetFieldWidth(60)
	from := tview.NewDropDown().SetLabel("Key copy from ").SetOptions([]string{"a saved file (rsa-encrypted.key)"}, nil).SetCurrentOption(0)
	var snaps []SnapshotInfo
	if !e.isNew && e.serverID != "" {
		from.SetOptions([]string{"a saved file (rsa-encrypted.key)", "(looking for snapshots ...)"}, nil)
		go func() {
			s, err := kt.KeyCopySnapshots(e.serverID)
			a.app.QueueUpdateDraw(func() {
				opts := []string{"a saved file (rsa-encrypted.key)"}
				if err != nil {
					opts = append(opts, "(snapshots could not be listed: "+describeErr(err)+")")
				}
				snaps = s
				for _, sn := range s {
					opts = append(opts, fmt.Sprintf("snapshot %s/%s %s", sn.Type, sn.BackupID, sn.Time.Format("2006-01-02 15:04:05")))
				}
				if len(s) == 0 && err == nil {
					opts = append(opts, "(no snapshot here holds a key copy)")
				}
				from.SetOptions(opts, nil)
				if len(s) > 0 {
					from.SetCurrentOption(1)
				} else {
					from.SetCurrentOption(0)
				}
			})
		}()
	}
	e.keyForm("keyrecover", "Recover a lost key with the master key", 19, func(f *tview.Form, done func()) {
		f.AddFormItem(priv).AddFormItem(pass).AddFormItem(from).AddFormItem(copyFile)
		addHint(f, tag(colDim)+"Backups made with a master public key hold a copy of their key. salvanza-cli restore <snapshot> rsa-encrypted.key <file> saves one as a file.", 2)
		f.AddButton("Recover", func() {
			privPath, mp, cp := strings.TrimSpace(priv.GetText()), pass.GetText(), strings.TrimSpace(copyFile.GetText())
			i, _ := from.GetCurrentOption()
			var snap *SnapshotInfo
			if i >= 1 {
				if i-1 >= len(snaps) {
					a.errorBox("Choose a snapshot, or a saved file.")
					return
				}
				snap = &snaps[i-1]
			} else if cp == "" {
				a.errorBox("Give the saved key copy, or choose a snapshot.")
				return
			}
			done()
			go func() {
				info, err := recoverKeyWith(a.be, kt, e.serverID, privPath, mp, cp, snap)
				a.app.QueueUpdateDraw(func() {
					if err != nil {
						a.errorBox(describeErr(err))
						return
					}
					e.keyFile.SetText(info.Path)
					e.forgetPass.SetChecked(true) // the recovered key has no passphrase
					a.forgetKeyInfo(info.Path)
					a.infoBox(fmt.Sprintf("The key was recovered:\n%s\n\nFingerprint:\n%s\n\nCompare it with your notes, save the server, and keep a copy of the key file somewhere safe.", info.Path, info.Fingerprint))
				})
			}()
		})
		f.AddButton("Cancel", done)
	})
}

// recoverKeyWith reads the key copy (a file, or snap's), opens it with the
// master private key and stores the key through the backend.
func recoverKeyWith(be Backend, kt keyTools, serverID, privPath, masterPass, copyPath string, snap *SnapshotInfo) (KeyInfo, error) {
	if privPath == "" {
		return KeyInfo{}, errors.New("give the master private key (master-private.pem)")
	}
	privPEM, err := os.ReadFile(privPath) // #nosec G304 -- the master private key the user names
	if err != nil {
		return KeyInfo{}, err
	}
	var enc []byte
	if snap != nil {
		if enc, err = kt.FetchKeyCopy(serverID, *snap); err != nil {
			return KeyInfo{}, err
		}
	} else if enc, err = os.ReadFile(copyPath); err != nil { // #nosec G304 -- the key copy the user names
		return KeyInfo{}, err
	}
	recovered, crypt, err := pbscommon.RecoverKeyWithMasterKey(privPEM, []byte(masterPass), enc)
	if err != nil {
		return KeyInfo{}, err
	}
	cfg, err := pbscommon.NewKeyConfig(crypt.RawKey(), "none", nil, "", recovered.Created)
	if err != nil {
		return KeyInfo{}, err
	}
	data, err := cfg.Marshal()
	if err != nil {
		return KeyInfo{}, err
	}
	short := strings.ReplaceAll(crypt.Fingerprint(), ":", "")
	if len(short) > 8 {
		short = short[:8]
	}
	name := "encryption-key-" + short + "-recovered.json"
	info, err := be.StoreKey(name, data)
	if err != nil && strings.Contains(err.Error(), "already exists") {
		info, err = be.StoreKey(uniqueKeyName(name), data)
	}
	if err != nil {
		return KeyInfo{}, err
	}
	if info.Fingerprint == "" {
		info.Fingerprint = crypt.Fingerprint()
	}
	return info, nil
}

// cryptModes are the Backups choices of the Encryption step, as stored.
var cryptModes = []struct{ label, mode string }{
	{"are encrypted with the key", ""},
	{"are only signed with it (data not encrypted)", pbscommon.CryptModeSignOnly},
}

func cryptModeOption(mode string) int {
	for i, m := range cryptModes {
		if m.mode == mode {
			return i
		}
	}
	return 0
}
