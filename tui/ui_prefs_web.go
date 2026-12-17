package tui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/rivo/tview"
	"github.com/salvanza/salvanza_client/gui/api"
)

var webAuthModes = []string{"the computer's administrators", "the web password"}

// buildWebForm is the Preferences page for the service's web interface: the
// same setting as salvanza-cli webui and the Windows installer.
func (p *prefsView) buildWebForm() *tview.Form {
	p.webState = tview.NewTextView().SetDynamicColors(true).SetWrap(true)
	p.webOn = tview.NewCheckbox().SetLabel("Turn on the web interface ")
	p.webNetwork = tview.NewCheckbox().SetLabel("Other computers may reach it (network) ")
	p.webPort = tview.NewInputField().SetLabel(fmt.Sprintf("Port (0 = %d) ", api.DefaultWebPort)).SetFieldWidth(6).SetAcceptanceFunc(tview.InputFieldInteger)
	p.webAuth = tview.NewDropDown().SetLabel("Who signs in ").SetOptions(webAuthModes, nil)
	p.webCert = tview.NewInputField().SetLabel("Own certificate, PEM (empty = self-signed) ").SetFieldWidth(50)
	p.webKey = tview.NewInputField().SetLabel("Its private key, PEM ").SetFieldWidth(50)
	p.webPass = tview.NewInputField().SetLabel("New web password ").SetFieldWidth(30).SetMaskCharacter('*')
	p.webHosts = tview.NewInputField().SetLabel("Other host names, such as a reverse proxy's (commas between) ").SetFieldWidth(40)
	f := styleForm(tview.NewForm()).AddFormItem(p.webOn).AddFormItem(p.webNetwork).AddFormItem(p.webPort).
		AddFormItem(p.webAuth).AddFormItem(p.webCert).AddFormItem(p.webKey).AddFormItem(p.webPass).AddFormItem(p.webHosts)
	addHint(f, tag(colDim)+"The service shows the app's screens in a browser, over HTTPS, to one signed in administrator at a time. Saving restarts it: a signed in browser signs in again. The web password (at least 12 characters) is only for containers: the service refuses it on a computer with its own accounts. Set web password saves only that.", 7)
	f.SetTitle(" Web interface ")
	return f
}

func (p *prefsView) fillWeb(st *api.WebStatus) {
	w := st.Stored
	p.webOld = w
	p.webOn.SetChecked(w.Enabled)
	p.webNetwork.SetChecked(w.Network)
	p.webPort.SetText(strconv.Itoa(w.Port))
	if w.AuthMode() == api.WebAuthPassword {
		p.webAuth.SetCurrentOption(1)
	} else {
		p.webAuth.SetCurrentOption(0)
	}
	p.webCert.SetText(w.CertFile)
	p.webKey.SetText(w.KeyFile)
	p.webPass.SetText("")
	p.webHosts.SetText(strings.Join(w.ExtraHosts, ", "))
	var b strings.Builder
	switch {
	case st.Running:
		fmt.Fprintf(&b, "%sRunning%s at %s\nCertificate fingerprint %s\n", tag(colOK), tag(colText), st.URL, st.Fingerprint)
	case st.Effective.Enabled && st.Error != "":
		fmt.Fprintf(&b, "%sOn but not running:%s %s\n", tag(colErr), tag(colText), tview.Escape(st.Error))
	default:
		b.WriteString("Off\n")
	}
	pw := "no web password is set"
	if w.PasswordSet {
		pw = "a web password is set"
	}
	b.WriteString(pw)
	if len(st.EnvOverrides) > 0 {
		fmt.Fprintf(&b, "; the service's environment overrides this (%s)", strings.Join(st.EnvOverrides, ", "))
	}
	if st.SignInNote != "" {
		b.WriteString("\n" + tag(colDim) + tview.Escape(st.SignInNote))
	}
	p.webState.SetText(b.String())
}

func (p *prefsView) loadWeb() {
	go func() {
		st, err := p.a.be.WebInterface()
		p.a.app.QueueUpdateDraw(func() {
			if err != nil {
				p.webState.SetText(tag(colErr) + "The web interface setting cannot be read: " + tview.Escape(describeErr(err)))
				return
			}
			p.fillWeb(st)
		})
	}()
}

func (p *prefsView) saveWeb() {
	w := p.webOld
	w.Enabled = p.webOn.IsChecked()
	w.Network = p.webNetwork.IsChecked()
	w.Port = atoi(p.webPort)
	if i, _ := p.webAuth.GetCurrentOption(); i == 1 {
		w.Auth = api.WebAuthPassword
	} else {
		w.Auth = api.WebAuthSystem
	}
	w.CertFile, w.KeyFile = strings.TrimSpace(p.webCert.GetText()), strings.TrimSpace(p.webKey.GetText())
	w.ExtraHosts = api.ParseHostList(p.webHosts.GetText())
	pw := p.webPass.GetText()
	go func() {
		var err error
		if pw != "" {
			err = p.a.be.SetWebPassword(pw)
		}
		var st *api.WebStatus
		if err == nil {
			st, err = p.a.be.SetWebInterface(w)
		}
		p.a.app.QueueUpdateDraw(func() {
			if err != nil {
				p.a.errorBox(describeErr(err))
				return
			}
			p.fillWeb(st)
			p.a.setFlash("web interface saved")
		})
	}()
}

func (p *prefsView) setWebPassword() {
	pw := p.webPass.GetText()
	if pw == "" {
		p.a.errorBox("Type the new web password first.")
		return
	}
	go func() {
		err := p.a.be.SetWebPassword(pw)
		p.a.app.QueueUpdateDraw(func() {
			if err != nil {
				p.a.errorBox(describeErr(err))
				return
			}
			p.a.setFlash("web password set")
			p.loadWeb()
		})
	}()
}
