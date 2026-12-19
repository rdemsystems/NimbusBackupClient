import React, { useCallback, useEffect, useState } from 'react'
import { askConfirm } from './ConfirmDialog'

// The background service's web interface: whether it is on, on the network,
// and who may reach it there (the allow list). The app changes it; the web
// page only shows it (its controls are greyed out), as the page can never
// change how it is served.

const IN_WEB_PAGE = typeof window !== 'undefined' && !!window.__SALVANZA_WEB__
const TAILSCALE = ['100.64.0.0/10', 'fd7a:115c:a1e0::/48']

// Nothing chosen is the same network (each real card's own range).
const emptyAllow = { same_network_off: false, cards_off: [], cards_on: [], ranges: [], any: false }

function normalAllow(a) {
  return {
    same_network_off: !!(a && a.same_network_off),
    cards_off: (a && a.cards_off) || [],
    cards_on: (a && a.cards_on) || [],
    ranges: (a && a.ranges) || [],
    any: !!(a && a.any),
  }
}

const sameText = (a, b) => String(a).toLowerCase() === String(b).toLowerCase()

// Group names typed as one line: commas or semicolons between them (a name
// may hold spaces, as "domain admins" does), without repeats.
export function parseGroups(text) {
  const out = []
  for (const g of String(text || '').split(/[,;\n]+/)) {
    const name = g.trim()
    if (name && !out.some((o) => sameText(o, name))) out.push(name)
  }
  return out
}
// Whether a card (its name or this range) is in a list.
const listed = (list, c) => list.some((o) => sameText(o, c.name) || o === c.range)

export default function WebInterfaceSettings({ t, showStatus }) {
  const tl = (k, en) => { const v = t ? t(k) : k; return v === k ? en : v }
  const app = (typeof window !== 'undefined' && window.go && window.go.main && window.go.main.App) || {}
  const [status, setStatus] = useState(null)
  const [loadError, setLoadError] = useState('')
  const [enabled, setEnabled] = useState(false)
  const [network, setNetwork] = useState(false)
  const [allow, setAllow] = useState(emptyAllow)
  const [entry, setEntry] = useState('')
  const [entryError, setEntryError] = useState('')
  const [preview, setPreview] = useState(null)
  const [saving, setSaving] = useState(false)
  const [adminGroups, setAdminGroups] = useState('')
  const [sudoAdmins, setSudoAdmins] = useState(false)

  const fill = useCallback((st) => {
    setStatus(st)
    const s = (st && st.stored) || {}
    setEnabled(!!s.enabled)
    setNetwork(!!s.network)
    setAllow(normalAllow(s.allow))
    setAdminGroups((s.admin_groups || []).join(', '))
    setSudoAdmins(!!s.sudo_admins)
  }, [])

  const load = useCallback(async () => {
    if (!app.GetWebInterface) { setLoadError(tl('webuiNoService', 'The service does not answer: start it to see this setting.')); return }
    try {
      fill(await app.GetWebInterface())
      setLoadError('')
    } catch (err) {
      setLoadError(String(err))
    }
  }, []) // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => { load() }, [load])

  // How the changed list would apply, and what it widens (the app only).
  useEffect(() => {
    if (IN_WEB_PAGE || !app.PreviewWebAllow || !status) { setPreview(null); return }
    let gone = false
    app.PreviewWebAllow(allow).then((p) => { if (!gone) setPreview(p) }).catch(() => { if (!gone) setPreview(null) })
    return () => { gone = true }
  }, [allow, status]) // eslint-disable-line react-hooks/exhaustive-deps

  const view = (preview && preview.view) || (status && status.allow) || { lines: [], cards: [] }
  const warnings = (preview && preview.warnings) || []
  const locked = IN_WEB_PAGE || !app.SetWebInterface || saving || !status
  // Greyed while nothing puts it on the network (the setting here, or the
  // service's environment).
  const onNetwork = network || !!(status && status.effective && status.effective.network)
  const allowLocked = locked || !onNetwork

  const sameOn = !allow.same_network_off
  // Ranges off by default (c.default_off: container and virtual machine
  // networks, Tailscale and other tunnels, public and very wide ranges) are
  // only on when taken in, by their range.
  const cardOn = (c) => sameOn && !listed(allow.cards_off, c) && (!c.default_off || listed(allow.cards_on, c))
  const setCard = (c, on) => {
    if (c.default_off) {
      const off = allow.cards_off.filter((o) => o !== c.range && !sameText(o, c.name))
      const taken = allow.cards_on.filter((o) => o !== c.range && !sameText(o, c.name))
      if (on) taken.push(c.range)
      setAllow({ ...allow, cards_off: off, cards_on: taken })
      return
    }
    let off = allow.cards_off.filter((o) => o !== c.range)
    if (on && off.some((o) => sameText(o, c.name))) {
      // The whole card was left out: keep its other ranges out.
      off = off.filter((o) => !sameText(o, c.name))
      for (const other of view.cards || []) {
        if (sameText(other.name, c.name) && other.range !== c.range) off.push(other.range)
      }
    }
    if (!on) off.push(c.range)
    setAllow({ ...allow, cards_off: off })
  }

  const addEntries = (list) => {
    const next = [...allow.ranges]
    for (const e of list) if (!next.includes(e)) next.push(e)
    setAllow({ ...allow, ranges: next })
  }
  const addTyped = () => {
    const words = entry.split(/[\s,;]+/).filter(Boolean)
    if (words.length === 0) return
    const list = []
    for (const w of words) {
      if (w.toLowerCase() === 'tailscale') list.push(...TAILSCALE)
      else list.push(w)
    }
    if (app.PreviewWebAllow) {
      // The service reads and checks them (a bad one says why).
      app.PreviewWebAllow({ ...allow, ranges: [...allow.ranges, ...list] })
        .then((p) => { setAllow(normalAllow(p.allow)); setEntry(''); setEntryError('') })
        .catch((err) => setEntryError(String(err)))
      return
    }
    addEntries(list)
    setEntry('')
  }

  const save = async () => {
    if (!status) return
    if (warnings.length > 0 && onNetwork) {
      const ok = await askConfirm({
        title: tl('webuiWidenTitle', 'Allow more addresses?'),
        message: warnings.join('\n\n'),
        confirmLabel: tl('webuiWidenSave', 'Save anyway'),
        cancelLabel: tl('webuiWidenCancel', 'Cancel'),
        danger: allow.any || warnings.some((w) => w.startsWith('Not recommended')),
      })
      if (!ok) return
    }
    setSaving(true)
    try {
      const st = await app.SetWebInterface({ ...status.stored, enabled, network, allow, admin_groups: parseGroups(adminGroups), sudo_admins: sudoAdmins })
      fill(st)
      if (showStatus) showStatus(`✅ ${tl('webuiSaved', 'Web interface setting saved')}`, 'success')
    } catch (err) {
      if (showStatus) showStatus(`❌ ${err}`, 'error')
    } finally {
      setSaving(false)
    }
  }

  const st = status || {}
  const eff = st.effective || {}
  let state = tl('webuiOff', 'Off')
  if (st.running) state = `${tl('webuiRunning', 'Running at')} ${st.url}`
  else if (eff.enabled && st.error) state = `${tl('webuiNotRunning', 'On but not running:')} ${st.error}`

  return (
    <div className="webui-settings">
      <h2 style={{ marginTop: 0 }}>{tl('webuiTitle', 'Web interface')}</h2>
      {loadError && <div className="info-box" role="alert">{loadError}</div>}
      {IN_WEB_PAGE && (
        <div className="info-box">{tl('webuiSeeOnly', 'Shown here only: the web page cannot change how it is served. Change it in the app on this computer, the text window or salvanza-cli webui.')}</div>
      )}
      {status && (
        <>
          <p className="webui-state">{state}</p>
          {st.env_overrides && st.env_overrides.length > 0 && (
            <p className="webui-note">{tl('webuiEnv', 'The service’s environment overrides this setting:')} {st.env_overrides.join(', ')}</p>
          )}
          {st.sign_in_note && <p className="webui-note">{st.sign_in_note}</p>}
          {st.container_note && <p className="webui-note">{st.container_note}</p>}
          {st.firewall && st.firewall.note && <p className="webui-note">{st.firewall.note}</p>}
          {st.firewall && st.firewall.warning && <div className="webui-warning" role="alert">{st.firewall.warning}</div>}
          {st.nat_warning && <div className="webui-warning" role="alert">{st.nat_warning}</div>}

          <div className="form-group">
            <label className="tick-row">
              <input type="checkbox" checked={enabled} disabled={locked} onChange={(e) => setEnabled(e.target.checked)} />
              <span>{tl('webuiOn', 'Turn on the web interface')}</span>
            </label>
            <label className="tick-row">
              <input type="checkbox" checked={network} disabled={locked} onChange={(e) => setNetwork(e.target.checked)} />
              <span>{tl('webuiNetwork', 'Other computers may reach it (network)')}</span>
            </label>
          </div>

          <div className="form-group webui-admins">
            <label htmlFor="webui-admin-groups">{tl('webuiAdminGroups', 'More administrator groups (commas between)')}</label>
            <input
              id="webui-admin-groups"
              type="text"
              value={adminGroups}
              disabled={locked}
              placeholder="domain admins, Salvanza Admins"
              onChange={(e) => setAdminGroups(e.target.value)}
            />
            <p className="webui-note">{tl('webuiAdminGroupsHelp', 'Administrators are root and the members of sudo, wheel or admin (Administrators on Windows), and the members of these groups. Directory groups count: on Linux as id shows them through sssd or winbind, on Windows as DOMAIN\\group. A name without a domain matches that group in any domain.')}</p>
            <label className="tick-row">
              <input type="checkbox" checked={sudoAdmins} disabled={locked} onChange={(e) => setSudoAdmins(e.target.checked)} />
              <span>{tl('webuiSudoAdmins', 'Also the accounts sudo allows to run every command (Linux)')}</span>
            </label>
          </div>

          <fieldset className="webui-allow" disabled={allowLocked}>
            <legend>{tl('webuiAllowTitle', 'Who may reach it on the network')}</legend>
            {!onNetwork && <p className="webui-note">{tl('webuiAllowOff2', 'Used when other computers may reach it: now only this computer can. Turned on with nothing changed here, the same network may reach it.')}</p>}
            <label className="tick-row">
              <input type="checkbox" checked readOnly disabled />
              <span>{tl('webuiThisComputer', 'This computer (always)')}</span>
            </label>
            <label className="tick-row">
              <input type="checkbox" checked={sameOn} onChange={(e) => setAllow({ ...allow, same_network_off: !e.target.checked })} />
              <span>{tl('webuiSameNetwork', 'Same network: the range each network card is set to (followed as the cards change)')}</span>
            </label>
            <div className="webui-cards">
              {(view.cards || []).length === 0 && <p className="webui-note">{tl('webuiNoCards', 'No network card has an address now.')}</p>}
              {(view.cards || []).map((c) => (
                <label className="tick-row" key={c.name + ' ' + c.range}>
                  <input type="checkbox" checked={cardOn(c)} disabled={!sameOn} onChange={(e) => setCard(c, e.target.checked)} />
                  <span>
                    {c.label || c.name}: {c.display}
                    {c.default_off === 'wide' && <em className="webui-public"> {tl('webuiWide', 'very wide range: not recommended')}</em>}
                    {c.default_off !== 'wide' && c.public && <em className="webui-public"> {tl('webuiPublic', 'public range: not recommended')}</em>}
                  </span>
                </label>
              ))}
              {(view.cards || []).some((c) => c.default_off) && (
                <p className="webui-note">{tl('webuiInternalCards2', 'Container and virtual machine networks, Tailscale’s card and other tunnels and VPNs, public ranges and very wide ones are not part of the same network unless ticked here. Add Tailscale below covers Tailscale.')}</p>
              )}
            </div>
            <div className="webui-ranges">
              <div className="webui-subhead">{tl('webuiRanges', 'Also these ranges and addresses')}</div>
              {(view.ranges || []).map((r) => (
                <div className="webui-range" key={r.entry}>
                  <span>{r.display}{r.public && <em className="webui-public"> {tl('webuiPublic', 'public range: not recommended')}</em>}</span>
                  <button className="btn btn-secondary btn-small" onClick={() => setAllow({ ...allow, ranges: allow.ranges.filter((x) => x !== r.entry) })}>
                    {tl('webuiRemove', 'Remove')}
                  </button>
                </div>
              ))}
              <div className="webui-add">
                <input
                  type="text"
                  value={entry}
                  placeholder="192.168.10.0/24, 192.168.0.50, fd00::/64"
                  aria-label={tl('webuiAddLabel', 'Range or address to allow')}
                  onChange={(e) => { setEntry(e.target.value); setEntryError('') }}
                  onKeyDown={(e) => { if (e.key === 'Enter') addTyped() }}
                />
                <button className="btn btn-secondary" onClick={addTyped} disabled={!entry.trim()}>{tl('webuiAdd', 'Add')}</button>
                <button className="btn btn-secondary" onClick={() => addEntries(TAILSCALE)} disabled={TAILSCALE.every((x) => allow.ranges.includes(x))}>
                  {tl('webuiAddTailscale', 'Add Tailscale')}
                </button>
              </div>
              {entryError && <p className="webui-error" role="alert">{entryError}</p>}
            </div>
            <label className="tick-row webui-any">
              <input type="checkbox" checked={allow.any} onChange={(e) => setAllow({ ...allow, any: e.target.checked })} />
              <span>{tl('webuiAny', 'Every address (not recommended)')}</span>
            </label>
          </fieldset>

          <div className="webui-summary">
            <div className="webui-subhead">{tl('webuiAllowed', 'Allowed with these settings:')}</div>
            <ul>
              {(view.lines || []).map((l, i) => <li key={i}>{l}</li>)}
            </ul>
          </div>
          {warnings.length > 0 && onNetwork && (
            <div className="webui-warning" role="alert">
              {warnings.map((w, i) => <p key={i}>{w}</p>)}
            </div>
          )}
          <div className="info-box">
            {tl('webuiOutside', 'To reach the web interface from outside, use WireGuard or Tailscale rather than port forwarding or a DMZ.')}
          </div>
          <div style={{ marginTop: '14px', display: 'flex', gap: '10px' }}>
            <button className="btn" onClick={save} disabled={locked}>{tl('webuiSave', 'Save')}</button>
            <button className="btn btn-secondary" onClick={() => { fill(status); load() }} disabled={saving}>{tl('webuiRevert', 'Revert')}</button>
          </div>
        </>
      )}
    </div>
  )
}
