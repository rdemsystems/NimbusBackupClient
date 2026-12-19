package tui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/rivo/tview"
	"github.com/salvanza/salvanza_client/gui/api"
)

var webAuthModes = []string{"the computer's administrators", "the web password", "a directory (salvanza-cli webui directory)"}

// webAuthValues are the setting's values of webAuthModes, in order.
var webAuthValues = []string{api.WebAuthSystem, api.WebAuthPassword, api.WebAuthDirectory}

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
	p.webAdmins = tview.NewInputField().SetLabel("More administrator groups, such as CORP\\Salvanza Admins (commas between) ").SetFieldWidth(40)
	p.webSudo = tview.NewCheckbox().SetLabel("Also accounts sudo allows to run every command (Linux) ")
	f := styleForm(tview.NewForm()).AddFormItem(p.webOn).AddFormItem(p.webNetwork).AddFormItem(p.webPort).
		AddFormItem(p.webAuth).AddFormItem(p.webCert).AddFormItem(p.webKey).AddFormItem(p.webPass).AddFormItem(p.webHosts).
		AddFormItem(p.webAdmins).AddFormItem(p.webSudo)
	addHint(f, tag(colDim)+"The service shows the app's screens in a browser, over HTTPS, to one signed in administrator at a time. Saving restarts it: a signed in browser signs in again. The web password (at least 12 characters) is only for application containers (Docker, Podman, Kubernetes, a Windows container): the service refuses it on a computer with its own accounts, an LXC, LXD, Proxmox or systemd-nspawn container included. Set web password saves only that. Administrators are root and the members of sudo, wheel or admin (Administrators on Windows) and of the groups listed here, directory groups included. On the network, the same network may reach it unless the next page says otherwise.", 8)
	f.SetTitle(" Web interface ")
	return f
}

// buildWebAllowForm is the Preferences page for who may reach the web
// interface on the network (saved with the Web interface page).
func (p *prefsView) buildWebAllowForm() *tview.Form {
	p.webAllowState = tview.NewTextView().SetDynamicColors(true).SetWrap(true)
	p.webSame = tview.NewCheckbox().SetLabel("Same network (each network card's own range) ")
	p.webCardsOff = tview.NewInputField().SetLabel("Leave out these cards or card ranges (commas between) ").SetFieldWidth(40)
	p.webCardsOn = tview.NewInputField().SetLabel("Take in these cards or ranges, off unless taken in (commas between) ").SetFieldWidth(40)
	p.webRanges = tview.NewInputField().SetLabel("Also these ranges and addresses (commas; tailscale adds its ranges) ").SetFieldWidth(50)
	p.webAny = tview.NewCheckbox().SetLabel("Every address (not recommended) ")
	p.webDeny = tview.NewInputField().SetLabel("Never these ranges and addresses, the deny list (commas between) ").SetFieldWidth(50)
	p.webNeverBlock = tview.NewInputField().SetLabel("Never block these automatically, such as a trusted proxy (commas between) ").SetFieldWidth(40)
	p.webBlockMinutes = tview.NewInputField().SetLabel("Blocked address time, minutes (0 = default) ").SetFieldWidth(6).SetAcceptanceFunc(tview.InputFieldInteger)
	p.webUnblockAddr = tview.NewInputField().SetLabel("Unblock this address now (or all) ").SetFieldWidth(40)
	f := styleForm(tview.NewForm()).AddFormItem(p.webSame).AddFormItem(p.webCardsOff).AddFormItem(p.webCardsOn).AddFormItem(p.webRanges).AddFormItem(p.webAny).
		AddFormItem(p.webDeny).AddFormItem(p.webNeverBlock).AddFormItem(p.webBlockMinutes).AddFormItem(p.webUnblockAddr)
	addHint(f, tag(colDim)+"This computer always may; with network access on and nothing else chosen, the same network may too. Container and virtual machine networks (docker0, virbr0), Tailscale's card and other tunnels and VPNs (wg0, tun0), public ranges and very wide ones are not part of it unless taken in (a public or very wide range by its range). Allowing more asks first. The deny list wins over everything allowed. An address that reaches the limit of incorrect passwords is blocked from signing in for the blocked address time (default twice pam_faillock's unlock time where it is used, else 20 minutes); this computer's own addresses and the never block list never are. Unblock lifts a block at once. To reach the web interface from outside, use WireGuard or Tailscale rather than port forwarding or a DMZ.", 6)
	f.SetTitle(" Web access ")
	return f
}

func (p *prefsView) fillWeb(st *api.WebStatus) {
	w := st.Stored
	p.webOld = w
	p.webOn.SetChecked(w.Enabled)
	p.webNetwork.SetChecked(w.Network)
	p.webPort.SetText(strconv.Itoa(w.Port))
	p.webAuth.SetCurrentOption(0)
	for i, v := range webAuthValues {
		if w.AuthMode() == v {
			p.webAuth.SetCurrentOption(i)
		}
	}
	p.webCert.SetText(w.CertFile)
	p.webKey.SetText(w.KeyFile)
	p.webPass.SetText("")
	p.webHosts.SetText(strings.Join(w.ExtraHosts, ", "))
	p.webAdmins.SetText(strings.Join(w.AdminGroups, ", "))
	p.webSudo.SetChecked(w.SudoAdmins)
	p.webSame.SetChecked(w.Allow.SameNetwork())
	p.webCardsOff.SetText(strings.Join(w.Allow.CardsOff, ", "))
	p.webCardsOn.SetText(strings.Join(w.Allow.CardsOn, ", "))
	p.webRanges.SetText(strings.Join(w.Allow.Ranges, ", "))
	p.webAny.SetChecked(w.Allow.Any)
	p.webDeny.SetText(strings.Join(w.Deny, ", "))
	p.webNeverBlock.SetText(strings.Join(w.NeverBlock, ", "))
	p.webBlockMinutes.SetText(strconv.Itoa(w.BlockMinutes))
	p.webUnblockAddr.SetText("")
	p.webCards = nil
	for _, c := range st.Allow.Cards {
		if r, err := api.ParseAllowEntry(c.Range); err == nil {
			p.webCards = append(p.webCards, api.NetworkCard{Name: c.Name, Range: r, Kind: c.Kind})
		}
	}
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
		b.WriteString("\n" + tag(colDim) + tview.Escape(st.SignInNote) + tag(colText))
	}
	if st.ContainerNote != "" {
		b.WriteString("\n" + tag(colDim) + tview.Escape(st.ContainerNote) + tag(colText))
	}
	if fw := st.Firewall; fw != nil {
		b.WriteString("\n" + tag(colDim) + tview.Escape(fw.Note) + tag(colText))
		if fw.Warning != "" {
			b.WriteString("\n" + tag(colErr) + "Warning: " + tag(colText) + tview.Escape(fw.Warning))
		}
	}
	if st.NATWarning != "" {
		b.WriteString("\n" + tag(colErr) + "Warning: " + tag(colText) + tview.Escape(st.NATWarning))
	}
	p.webState.SetText(b.String())
	p.webAllowState.SetText(strings.TrimPrefix(webAllowText(st), "\n"))
}

// webAllowText is who may reach the web interface, each range as first to
// last address and how many, and the cards there are.
func webAllowText(st *api.WebStatus) string {
	var b strings.Builder
	head := "\nAllowed from"
	if !st.Effective.Network {
		head += " (when on the network)"
	}
	b.WriteString(head + ":")
	for _, l := range st.Allow.Lines {
		b.WriteString("\n  ")
		if strings.HasSuffix(l, "[public range: not recommended]") || strings.HasSuffix(l, "[very wide range: not recommended]") || l == api.DescribeAny {
			b.WriteString(tag(colErr) + tview.Escape(l) + tag(colText))
		} else {
			b.WriteString(tview.Escape(l))
		}
	}
	if len(st.Allow.Cards) > 0 {
		b.WriteString("\n" + tag(colDim) + "Cards:")
		for _, c := range st.Allow.Cards {
			b.WriteString("\n  ")
			mark := "off"
			switch {
			case c.On:
				mark = "on"
			case c.DefaultOff == "public":
				mark = "off, public range: not recommended"
			case c.DefaultOff == "wide":
				mark = "off, very wide range: not recommended"
			}
			label := c.Label
			if label == "" {
				label = c.Name
			}
			b.WriteString(tview.Escape(label + " " + c.Display + " (" + mark + ")"))
		}
		b.WriteString(tag(colText))
	}
	b.WriteString(webBlocksText(st))
	return b.String()
}

// webBlocksText is the deny list, pam_faillock as the sign-in finds it, the
// blocked address time and the addresses blocked now.
func webBlocksText(st *api.WebStatus) string {
	var b strings.Builder
	if len(st.Effective.Deny) > 0 {
		b.WriteString("\nNever from (deny list): " + tview.Escape(strings.Join(st.Effective.Deny, ", ")))
	}
	if fl := st.Faillock; fl != nil {
		unlock := "until an administrator unlocks it"
		if fl.UnlockSeconds > 0 {
			unlock = fmt.Sprintf("for %d minutes", (fl.UnlockSeconds+59)/60)
		}
		fmt.Fprintf(&b, "\n%spam_faillock: %d incorrect passwords within %d minutes lock an account %s; a browser that has not signed in here before stops one attempt short of that.%s",
			tag(colDim), fl.Deny, (fl.FailIntervalSeconds+59)/60, unlock, tag(colText))
	}
	if st.BlockMinutes > 0 {
		fmt.Fprintf(&b, "\nBlocked address time: %d minutes", st.BlockMinutes)
	}
	if len(st.Blocks) == 0 {
		b.WriteString("\nBlocked now: none")
		return b.String()
	}
	b.WriteString("\nBlocked now:")
	for _, k := range st.Blocks {
		b.WriteString("\n  " + tag(colErr) + tview.Escape(k.Addr) + tag(colText) + " until " + k.Until.Local().Format("2006-01-02 15:04") + ": " + tview.Escape(k.Reason))
	}
	return b.String()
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
	w.Auth = api.WebAuthSystem
	if i, _ := p.webAuth.GetCurrentOption(); i >= 0 && i < len(webAuthValues) {
		w.Auth = webAuthValues[i]
	}
	w.CertFile, w.KeyFile = strings.TrimSpace(p.webCert.GetText()), strings.TrimSpace(p.webKey.GetText())
	w.ExtraHosts = api.ParseHostList(p.webHosts.GetText())
	w.AdminGroups = api.ParseGroupList(p.webAdmins.GetText())
	w.SudoAdmins = p.webSudo.IsChecked()
	allow, err := webAllowFromForm(p.webSame.IsChecked(), p.webAny.IsChecked(), p.webCardsOff.GetText(), p.webCardsOn.GetText(), p.webRanges.GetText())
	if err != nil {
		p.a.errorBox(err.Error())
		return
	}
	w.Allow = allow
	w.Deny, w.NeverBlock = api.NormalAddrList(api.ParseAllowList(p.webDeny.GetText())), api.NormalAddrList(api.ParseAllowList(p.webNeverBlock.GetText()))
	w.BlockMinutes = atoi(p.webBlockMinutes)
	if err := w.Validate(); err != nil {
		p.a.errorBox(err.Error())
		return
	}
	pw := p.webPass.GetText()
	save := func() {
		p.saveWebNow(w, pw)
	}
	// Widening (turning network access on too) asks first, and says why it
	// is not recommended when it is not.
	if warnings := api.AllowWidening(api.EffectiveAllow(p.webOld), api.EffectiveAllow(w), p.webCards); len(warnings) > 0 {
		p.a.confirm(strings.Join(warnings, "\n\n")+"\n\nSave?", save)
		return
	}
	save()
}

// webAllowFromForm reads the allow list from the form's fields.
func webAllowFromForm(same, anyAddr bool, cardsOff, cardsOn, ranges string) (api.WebAllow, error) {
	a := api.WebAllow{SameNetworkOff: !same, Any: anyAddr, CardsOff: api.ParseAllowList(cardsOff), CardsOn: api.ParseAllowList(cardsOn)}
	for _, r := range api.ParseAllowList(ranges) {
		if strings.EqualFold(r, "tailscale") {
			a.Ranges = append(a.Ranges, api.TailscaleRanges...)
			continue
		}
		a.Ranges = append(a.Ranges, r)
	}
	return a.Normalized()
}

func (p *prefsView) saveWebNow(w api.WebSettings, pw string) {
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

// unblockWeb lifts the automatic block of the address typed (or all).
func (p *prefsView) unblockWeb() {
	addr := strings.TrimSpace(p.webUnblockAddr.GetText())
	if addr == "" {
		p.a.errorBox("Type the blocked address to unblock (as listed above), or all.")
		return
	}
	go func() {
		st, err := p.a.be.UnblockWebAddress(addr)
		p.a.app.QueueUpdateDraw(func() {
			if err != nil {
				p.a.errorBox(describeErr(err))
				return
			}
			p.fillWeb(st)
			p.a.setFlash("unblocked " + addr)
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
