import { useEffect, useRef, useState } from 'react'
import { useTranslation } from '../i18n/i18nContext'
import Icon from './Icon'
import TabStrip from './TabStrip'
import { askConfirm, showNotice } from './ConfirmDialog'
import {
  whyNoForget, whyNoEdit, whyNoUploadLog, whyNoRead, whyNoModify, whyNoParentModify, rightsNote,
  keepRulesEmpty, keepRulesFrom, pruneSummary, namespacesBelow, nsLabel, isBlob, snapshotLabel,
  taskTitle, taskState, formatBytes,
} from './serverAdmin.mjs'

// Manage: what salvanza-cli's snapshot, group, prune, garbage-collect,
// change-owner, namespace, status and task commands do, for a configured
// server (gui/server_admin.go, over pbscommon/datastore_admin.go). Four
// parts: Backups (groups and their snapshots), Namespaces, Datastore (its
// use and garbage collection) and Tasks. Whatever removes something asks
// first, naming what goes and how much, and prune shows its dry run first.
// A control the login has no right for is greyed out with the reason.

const call = (fn, ...a) => {
  const app = window.go && window.go.main && window.go.main.App
  return app && app[fn] ? app[fn](...a) : Promise.reject(new Error('not available'))
}

const muted = { color: 'var(--fg-718096, #718096)', fontSize: '12px' }
const border = '1px solid var(--bd-e2e8f0, #e2e8f0)'
const small = { margin: 0, padding: '4px 10px', fontSize: '12px' }
const when = (secs) => (secs ? new Date(secs * 1000).toLocaleString() : '')

// A button that is greyed out, with the reason as its tooltip, when why is set.
function Act({ why, onClick, children, danger, primary, style, label }) {
  const cls = primary ? 'btn' : 'btn btn-secondary'
  const btn = (
    <button type="button" className={cls} disabled={!!why} onClick={onClick} aria-label={label}
      title={why || label || undefined}
      style={{ ...small, ...(danger && !why ? { background: 'var(--bg-c53030, #c53030)', color: 'var(--fg-ffffff, #fff)' } : {}), ...style }}>
      {children}
    </button>
  )
  // A disabled button gets no mouse events, so its tooltip sits on a wrapper.
  return why ? <span title={why} style={{ display: 'inline-block' }}>{btn}</span> : btn
}

function Modal({ title, onClose, children, wide }) {
  return (
    <div style={{ position: 'fixed', inset: 0, background: 'var(--bg-000000-a45, rgba(0,0,0,0.45))', display: 'flex', alignItems: 'center', justifyContent: 'center', zIndex: 1100, padding: '16px' }}
      onMouseDown={(e) => { if (e.target === e.currentTarget) onClose() }}
      onKeyDown={(e) => { if (e.key === 'Escape') onClose() }}>
      <div className="card" role="dialog" aria-modal="true" aria-label={title}
        style={{ maxWidth: wide ? '860px' : '520px', width: '100%', margin: 0, maxHeight: '88vh', display: 'flex', flexDirection: 'column' }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '10px' }}>
          <h3 style={{ margin: 0 }}>{title}</h3>
          <button type="button" onClick={onClose} aria-label="Close" style={{ background: 'none', border: 'none', cursor: 'pointer', display: 'inline-flex' }}><Icon name="cross" /></button>
        </div>
        <div style={{ overflowY: 'auto', flex: '1 1 auto' }}>{children}</div>
      </div>
    </div>
  )
}

export default function ServerAdmin({ active, pbsServers, defaultPBSID }) {
  const { t } = useTranslation()
  const tl = (k, en, params) => {
    let v = t(k, params)
    if (v === k) {
      v = en
      for (const [p, x] of Object.entries(params || {})) v = v.split(`{${p}}`).join(String(x))
    }
    return v
  }
  const servers = pbsServers || []
  const [pbsID, setPbsID] = useState('')
  const [overview, setOverview] = useState(null)
  const [ns, setNs] = useState('')
  const [rights, setRights] = useState(null)
  const [section, setSection] = useState('backups')
  const [groups, setGroups] = useState([])
  const [group, setGroup] = useState(null)
  const [snaps, setSnaps] = useState([])
  const [open, setOpen] = useState({}) // snapshot time -> files, or 'loading'
  const [err, setErr] = useState('')
  const [note, setNote] = useState('')
  const [busy, setBusy] = useState(false)
  const [dialog, setDialog] = useState(null)
  const [reload, setReload] = useState(0)

  // The default server first; a server that was removed falls back to it.
  useEffect(() => {
    if (!active) return
    if (!pbsID || !servers.some(s => s.id === pbsID)) setPbsID(defaultPBSID || (servers[0] && servers[0].id) || '')
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [active, servers.length, defaultPBSID])

  useEffect(() => {
    if (!active || !pbsID) return
    setOverview(null); setErr(''); setGroup(null); setGroups([]); setSnaps([])
    call('AdminOverview', pbsID).then(o => { setOverview(o); setNs(o.namespace || '') }).catch(e => setErr(String(e)))
  }, [active, pbsID])

  useEffect(() => {
    if (!active || !overview) return
    setRights(null)
    call('AdminRights', pbsID, ns).then(setRights).catch(() => setRights(null))
    setBusy(true)
    call('AdminListGroups', pbsID, ns)
      .then(g => { setGroups((g || []).sort((a, b) => (a['backup-type'] + a['backup-id']).localeCompare(b['backup-type'] + b['backup-id']))) })
      .catch(e => setErr(String(e)))
      .finally(() => setBusy(false))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [active, overview, ns, reload])

  const loadSnaps = (g) => {
    if (!g) { setSnaps([]); return }
    setOpen({})
    call('AdminListSnapshots', pbsID, ns, g['backup-type'], g['backup-id']).then(s => setSnaps(s || [])).catch(e => setErr(String(e)))
  }
  useEffect(() => { loadSnaps(group) /* eslint-disable-next-line react-hooks/exhaustive-deps */ }, [group])

  const refresh = () => { setReload(n => n + 1); if (group) loadSnaps(group) }
  const fail = (e) => setErr(String(e && e.message ? e.message : e))
  const done = (msg) => { setNote(msg); setErr('') }

  const gLabel = (g) => `${g['backup-type']}/${g['backup-id']}`
  const owner = group ? group.owner : ''

  // ---- snapshot actions ----------------------------------------------------

  const toggleFiles = (s) => {
    const k = s['backup-time']
    if (open[k]) { setOpen(o => { const n = { ...o }; delete n[k]; return n }); return }
    setOpen(o => ({ ...o, [k]: 'loading' }))
    call('AdminSnapshotFiles', pbsID, ns, s['backup-type'], s['backup-id'], k)
      .then(f => setOpen(o => ({ ...o, [k]: f || [] })))
      .catch(e => { setOpen(o => ({ ...o, [k]: [] })); fail(e) })
  }

  const editNotes = (s) => {
    call('AdminGetNotes', pbsID, ns, s['backup-type'], s['backup-id'], s['backup-time'])
      .then(text => setDialog({ kind: 'notes', snap: s, text: text || '' }))
      .catch(fail)
  }

  const setProtected = async (s, on) => {
    try {
      await call('AdminSetProtected', pbsID, ns, s['backup-type'], s['backup-id'], s['backup-time'], on)
      done(on ? tl('mgProtectedOn', '{snap} is protected.', { snap: snapshotLabel(s) }) : tl('mgProtectedOff', '{snap} is no longer protected.', { snap: snapshotLabel(s) }))
      loadSnaps(group)
    } catch (e) { fail(e) }
  }

  const forgetSnapshot = async (s) => {
    const ok = await askConfirm({
      title: tl('mgForgetSnapTitle', 'Remove this snapshot?'),
      message: tl('mgForgetSnapMsg', 'This removes 1 snapshot from the server. It cannot be undone; its data goes at the next garbage collection.'),
      details: [[tl('mgSnapshot', 'Snapshot'), snapshotLabel(s)], [tl('mgSize', 'Size'), formatBytes(s.size)], [tl('mgNamespace', 'Namespace'), nsLabel(ns, tl)]],
      confirmLabel: tl('mgForgetSnapBtn', 'Remove 1 snapshot'), danger: true,
    })
    if (!ok) return
    try {
      await call('AdminForgetSnapshot', pbsID, ns, s['backup-type'], s['backup-id'], s['backup-time'])
      done(tl('mgForgotSnap', 'Removed {snap}.', { snap: snapshotLabel(s) }))
      refresh()
    } catch (e) { fail(e) }
  }

  const uploadLog = async (s, encrypted) => {
    try {
      const path = await call('AdminUploadLog', pbsID, ns, s['backup-type'], s['backup-id'], s['backup-time'], encrypted)
      if (path) { done(tl('mgLogAttached', '{file} is attached to {snap} as client.log.blob.', { file: path, snap: snapshotLabel(s) })); setOpen({}) }
    } catch (e) { fail(e) }
  }

  const viewBlob = (s, name) => {
    setDialog({ kind: 'blob', name, snap: s, text: null })
    call('AdminViewBlob', pbsID, ns, s['backup-type'], s['backup-id'], s['backup-time'], name)
      .then(text => setDialog(d => (d && d.kind === 'blob' ? { ...d, text } : d)))
      .catch(e => setDialog(d => (d && d.kind === 'blob' ? { ...d, text: '', error: String(e) } : d)))
  }

  const saveBlob = async (s, name) => {
    try {
      const path = await call('AdminSaveBlob', pbsID, ns, s['backup-type'], s['backup-id'], s['backup-time'], name)
      if (path) done(tl('mgSaved', 'Saved {name} to {path}.', { name, path }))
    } catch (e) { fail(e) }
  }

  // ---- group actions ---------------------------------------------------------

  const forgetGroup = async (g) => {
    let list = []
    try { list = await call('AdminListSnapshots', pbsID, ns, g['backup-type'], g['backup-id']) || [] } catch (e) { fail(e); return }
    const prot = list.filter(s => s.protected).length
    const size = list.reduce((a, s) => a + (s.size || 0), 0)
    const ok = await askConfirm({
      title: tl('mgForgetGroupTitle', 'Remove this backup group?'),
      message: prot
        ? tl('mgForgetGroupMsgProt', 'This removes {n} snapshot(s) of the group from the server. The {p} protected snapshot(s) stay, and so does the group. It cannot be undone.', { n: list.length - prot, p: prot })
        : tl('mgForgetGroupMsg', 'This removes the group and all its {n} snapshot(s) from the server. It cannot be undone.', { n: list.length }),
      details: [[tl('mgGroup', 'Group'), gLabel(g)], [tl('mgNamespace', 'Namespace'), nsLabel(ns, tl)], [tl('mgSnapshots', 'Snapshots'), String(list.length)], [tl('mgSize', 'Size'), formatBytes(size)]],
      confirmLabel: tl('mgForgetGroupBtn', 'Remove {n} snapshot(s)', { n: list.length - prot }), danger: true,
    })
    if (!ok) return
    const kept = tl('mgForgotGroupProt', 'Removed {n} snapshot(s) of {g}; the {p} protected snapshot(s) stay.', { n: list.length - prot, g: gLabel(g), p: prot })
    try {
      await call('AdminForgetGroup', pbsID, ns, g['backup-type'], g['backup-id'])
      done(prot ? kept : tl('mgForgotGroup', 'Removed the group {g}.', { g: gLabel(g) }))
    } catch (e) {
      // The server removes the rest and then refuses the group itself.
      if (prot && /protect/i.test(String(e))) done(kept)
      else fail(e)
    }
    setGroup(null)
    refresh()
  }

  // ---- task log ---------------------------------------------------------------

  const openTask = (upid, title) => setDialog({ kind: 'task', upid, title })

  // ---- render -------------------------------------------------------------------

  if (!active) return null
  const nsList = (overview && overview.namespaces) || []
  const noServer = servers.length === 0

  return (
    <div>
      <h2>{tl('mgTitle', 'Manage')}</h2>
      <p style={{ marginTop: 0, color: 'var(--fg-4a5568, #4a5568)' }}>
        {tl('mgIntro', 'The backups on a server: notes, protection, removing snapshots and groups, prune, namespaces, the datastore\'s use, garbage collection and the server\'s tasks.')}
      </p>
      {noServer && <div className="info-box"><Icon name="warning" /> {tl('mgNoServer', 'No server is set up yet: add one in Preferences.')}</div>}

      <div style={{ display: 'flex', gap: '15px', flexWrap: 'wrap', alignItems: 'flex-end' }}>
        <div className="form-group" style={{ flex: '1 1 220px', marginBottom: '10px' }}>
          <label htmlFor="mgServer">{tl('mgServer', 'Server')}</label>
          <select id="mgServer" value={pbsID} onChange={e => setPbsID(e.target.value)} disabled={noServer}>
            {servers.map(s => <option key={s.id} value={s.id}>{s.name}{s.id === defaultPBSID ? ` (${t('default')})` : ''}</option>)}
          </select>
        </div>
        <div className="form-group" style={{ flex: '1 1 220px', marginBottom: '10px' }}>
          <label htmlFor="mgNs">{tl('mgNamespace', 'Namespace')}</label>
          <select id="mgNs" value={ns} onChange={e => { setNs(e.target.value); setGroup(null); setErr('') }} disabled={!overview}>
            {nsList.map(n => <option key={n.ns} value={n.ns}>{nsLabel(n.ns, tl)}{overview && n.ns === overview.namespace ? ` (${tl('mgServersNs', 'the server\'s')})` : ''}</option>)}
          </select>
        </div>
        <div style={{ marginBottom: '10px' }}>
          <button type="button" className="btn btn-secondary" style={{ margin: 0 }} onClick={refresh} disabled={!overview}>{tl('mgRefresh', 'Refresh')}</button>
        </div>
      </div>
      {overview && (
        <div style={{ ...muted, marginBottom: '10px' }}>
          {tl('mgDatastoreLine', 'Datastore {store}, signed in as {login}', { store: overview.datastore, login: overview.login })}
          {rights && rights.known && <> · {tl('mgRightsLine', 'rights here: {list}', { list: ['audit', 'read', 'backup', 'prune', 'modify'].filter(k => rights[k]).map(k => k[0].toUpperCase() + k.slice(1)).join(', ') || tl('mgNone', 'none') })}</>}
          {overview.namespacesError && <> · {tl('mgNsError', 'namespaces could not be listed: {e}', { e: overview.namespacesError })}</>}
        </div>
      )}
      {overview && rightsNote(rights, tl) && (
        <div className="info-box" style={{ marginBottom: '10px' }}><Icon name="warning" /> {rightsNote(rights, tl)}</div>
      )}

      {err && <div className="status error visible" style={{ marginBottom: '8px' }}><Icon name="cross" /> {err}</div>}
      {note && !err && <div className="info-box" style={{ marginBottom: '8px', display: 'flex', justifyContent: 'space-between', gap: '8px' }}><span><Icon name="check" /> {note}</span><button type="button" onClick={() => setNote('')} aria-label="Close" style={{ background: 'none', border: 'none', cursor: 'pointer' }}><Icon name="cross" /></button></div>}

      <TabStrip>
        {[['backups', tl('mgTabBackups', 'Backups')], ['namespaces', tl('mgTabNamespaces', 'Namespaces')], ['datastore', tl('mgTabDatastore', 'Datastore')], ['tasks', tl('mgTabTasks', 'Tasks')]].map(([k, label]) => (
          <button key={k} className={`tabhead ${section === k ? 'active' : ''}`} onClick={() => setSection(k)}>{label}</button>
        ))}
      </TabStrip>

      <div style={{ paddingTop: '14px' }}>
        {section === 'backups' && (
          <div style={{ display: 'flex', gap: '16px', alignItems: 'flex-start', flexWrap: 'wrap' }}>
            <div style={{ flex: '0 1 300px', minWidth: '240px', border, borderRadius: '8px', overflow: 'hidden' }}>
              <div style={{ maxHeight: '620px', overflowY: 'auto' }}>
                {busy && <div style={{ padding: '10px', ...muted }}>{tl('mgLoading', 'Reading the server...')}</div>}
                {!busy && groups.length === 0 && <div style={{ padding: '10px', ...muted }}>{tl('mgNoGroups', 'No backups in this namespace.')}</div>}
                {groups.map((g, i) => {
                  const on = group && gLabel(group) === gLabel(g)
                  return (
                    <div key={gLabel(g)} onClick={() => setGroup(g)} role="button" tabIndex={0} onKeyDown={e => { if (e.key === 'Enter') setGroup(g) }}
                      style={{ padding: '9px 12px', cursor: 'pointer', borderTop: i === 0 ? 'none' : border, backgroundColor: on ? 'var(--bg-eff6ff, #eff6ff)' : 'var(--bg-ffffff, #fff)' }}>
                      <div style={{ fontSize: '13px', fontWeight: 600, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{gLabel(g)}</div>
                      <div style={muted}>{tl('mgGroupLine', '{n} snapshot(s), last {when}', { n: g['backup-count'], when: when(g['last-backup']) })}</div>
                      {g.comment && <div style={{ ...muted, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{g.comment}</div>}
                    </div>
                  )
                })}
              </div>
            </div>
            <div style={{ flex: '1 1 460px', minWidth: 0 }}>
              {!group && <p style={muted}>{tl('mgPickGroup', 'Choose a backup group to see its snapshots.')}</p>}
              {group && (
                <>
                  <div style={{ display: 'flex', flexWrap: 'wrap', gap: '8px', alignItems: 'center', marginBottom: '6px' }}>
                    <strong style={{ fontSize: '15px' }}>{gLabel(group)}</strong>
                    <span style={muted}>{tl('mgOwner', 'owner {o}', { o: group.owner || '?' })}</span>
                  </div>
                  <div style={{ display: 'flex', flexWrap: 'wrap', gap: '6px', marginBottom: '10px' }}>
                    <Act why={whyNoForget(rights, owner, tl, false)} onClick={() => setDialog({ kind: 'prune', group })}>{tl('mgPrune', 'Prune...')}</Act>
                    <Act why={whyNoModify(rights, tl) || (nsList.length < 2 ? tl('mgWhyOneNs', 'There is no other namespace to move it to.') : '')} onClick={() => setDialog({ kind: 'moveGroup', group })}>{tl('mgMoveGroup', 'Move to namespace...')}</Act>
                    <Act why={whyNoEdit(rights, owner, tl)} onClick={() => setDialog({ kind: 'owner', group, text: '' })}>{tl('mgChangeOwner', 'Change owner...')}</Act>
                    <Act danger why={whyNoForget(rights, owner, tl, false)} onClick={() => forgetGroup(group)}>{tl('mgForgetGroup', 'Remove group...')}</Act>
                  </div>
                  <div style={{ border, borderRadius: '8px', overflowX: 'auto' }}>
                    <table style={{ width: '100%', borderCollapse: 'collapse', fontSize: '13px' }}>
                      <thead>
                        <tr style={{ textAlign: 'left', background: 'var(--bg-f7fafc, #f7fafc)' }}>
                          <th style={{ padding: '7px 10px' }}>{tl('mgColTime', 'Snapshot')}</th>
                          <th style={{ padding: '7px 10px' }}>{tl('mgColSize', 'Size')}</th>
                          <th style={{ padding: '7px 10px' }}>{tl('mgColComment', 'Comment')}</th>
                          <th style={{ padding: '7px 10px' }}>{tl('mgColState', 'State')}</th>
                          <th style={{ padding: '7px 10px' }} />
                        </tr>
                      </thead>
                      <tbody>
                        {snaps.length === 0 && <tr><td colSpan={5} style={{ padding: '10px', ...muted }}>{tl('mgNoSnaps', 'No snapshots.')}</td></tr>}
                        {snaps.map(s => {
                          const k = s['backup-time']
                          const files = open[k]
                          const encrypted = (s.files || []).some(f => f['crypt-mode'] === 'encrypt')
                          return [
                            <tr key={k} style={{ borderTop: border }}>
                              <td style={{ padding: '7px 10px', whiteSpace: 'nowrap' }}>
                                <button type="button" onClick={() => toggleFiles(s)} aria-label={tl('mgFiles', 'Files')} aria-expanded={!!files}
                                  style={{ background: 'none', border: 'none', cursor: 'pointer', padding: 0, marginRight: '4px', display: 'inline-flex', verticalAlign: 'middle' }}>
                                  <Icon name={files ? 'chevronDown' : 'chevronRight'} />
                                </button>
                                {when(k)}
                              </td>
                              <td style={{ padding: '7px 10px', whiteSpace: 'nowrap' }}>{s.size ? formatBytes(s.size) : ''}</td>
                              <td style={{ padding: '7px 10px', maxWidth: '240px', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }} title={s.comment || ''}>{s.comment || ''}</td>
                              <td style={{ padding: '7px 10px', whiteSpace: 'nowrap' }}>
                                {s.protected && <span title={tl('mgProtected', 'Protected')}><Icon name="lock" /> {tl('mgProtected', 'Protected')} </span>}
                                {encrypted && <span title={tl('mgEncrypted', 'Encrypted')}><Icon name="key" /> </span>}
                                {s.verification && <span style={muted}>{tl('mgVerified', 'verify {s}', { s: s.verification.state })}</span>}
                              </td>
                              <td style={{ padding: '7px 10px' }}>
                                <div style={{ display: 'flex', gap: '4px', flexWrap: 'wrap', justifyContent: 'flex-end' }}>
                                  <Act why={whyNoEdit(rights, owner, tl)} onClick={() => editNotes(s)}>{tl('mgNotes', 'Notes...')}</Act>
                                  <Act why={whyNoEdit(rights, owner, tl)} onClick={() => setProtected(s, !s.protected)}>{s.protected ? tl('mgUnprotect', 'Unprotect') : tl('mgProtect', 'Protect')}</Act>
                                  <Act danger why={whyNoForget(rights, owner, tl, s.protected)} onClick={() => forgetSnapshot(s)}>{tl('mgForget', 'Remove...')}</Act>
                                </div>
                              </td>
                            </tr>,
                            files && (
                              <tr key={k + '-files'}>
                                <td colSpan={5} style={{ padding: '4px 10px 10px 34px', background: 'var(--bg-fbfbfc, #fbfbfc)' }}>
                                  {files === 'loading' ? <span style={muted}>{tl('mgLoading', 'Reading the server...')}</span> : (
                                    <>
                                      <table style={{ borderCollapse: 'collapse', fontSize: '12px', width: '100%' }}>
                                        <thead><tr style={{ textAlign: 'left', ...muted }}><th style={{ padding: '3px 8px' }}>{tl('mgColFile', 'File')}</th><th style={{ padding: '3px 8px' }}>{tl('mgColSize', 'Size')}</th><th style={{ padding: '3px 8px' }}>{tl('mgColCrypt', 'Encryption')}</th><th /></tr></thead>
                                        <tbody>
                                          {files.map(f => (
                                            <tr key={f.filename}>
                                              <td style={{ padding: '3px 8px', fontFamily: 'Consolas, "DejaVu Sans Mono", monospace' }}>{f.filename}</td>
                                              <td style={{ padding: '3px 8px' }}>{f.size ? formatBytes(f.size) : ''}</td>
                                              <td style={{ padding: '3px 8px' }}>{f['crypt-mode'] || ''}</td>
                                              <td style={{ padding: '3px 8px', textAlign: 'right' }}>
                                                {isBlob(f.filename) && (
                                                  <span style={{ display: 'inline-flex', gap: '4px' }}>
                                                    <Act why={whyNoRead(rights, owner, tl)} onClick={() => viewBlob(s, f.filename)}>{tl('mgView', 'View')}</Act>
                                                    <Act why={whyNoRead(rights, owner, tl)} onClick={() => saveBlob(s, f.filename)}>{tl('mgSave', 'Save...')}</Act>
                                                  </span>
                                                )}
                                              </td>
                                            </tr>
                                          ))}
                                        </tbody>
                                      </table>
                                      <div style={{ marginTop: '6px', display: 'flex', gap: '6px', alignItems: 'center', flexWrap: 'wrap' }}>
                                        <Act why={whyNoUploadLog(rights, owner, tl)} onClick={() => uploadLog(s, encrypted)}>{tl('mgAttachLog', 'Attach a log file...')}</Act>
                                        <span style={muted}>{tl('mgAttachLogHint', 'Stored with the snapshot as client.log.blob (replacing one already there){enc}.', { enc: encrypted ? tl('mgAttachLogEnc', ', encrypted with this server\'s key') : '' })}</span>
                                      </div>
                                    </>
                                  )}
                                </td>
                              </tr>
                            ),
                          ]
                        })}
                      </tbody>
                    </table>
                  </div>
                </>
              )}
            </div>
          </div>
        )}

        {section === 'namespaces' && overview && (
          <NamespacesPart tl={tl} pbsID={pbsID} overview={overview} current={ns} fail={fail} done={done}
            openNs={(n) => { setNs(n); setGroup(null); setSection('backups') }}
            reloadOverview={() => call('AdminOverview', pbsID).then(o => {
              setOverview(o)
              // A namespace shown that is gone (removed, moved) falls back to the root.
              if (!(o.namespaces || []).some(n => n.ns === ns)) { setNs(''); setGroup(null) }
            }).catch(fail)}
            openTask={openTask} />
        )}

        {section === 'datastore' && overview && (
          <DatastorePart tl={tl} pbsID={pbsID} overview={overview} fail={fail} openTask={openTask} />
        )}

        {section === 'tasks' && overview && (
          <TasksPart tl={tl} pbsID={pbsID} fail={fail} openTask={openTask} />
        )}
      </div>

      {dialog && dialog.kind === 'notes' && (
        <NotesDialog tl={tl} dialog={dialog} onClose={() => setDialog(null)} onSave={async (text) => {
          const s = dialog.snap
          await call('AdminSetNotes', pbsID, ns, s['backup-type'], s['backup-id'], s['backup-time'], text)
          setDialog(null); done(tl('mgNotesSaved', 'Notes of {snap} saved.', { snap: snapshotLabel(s) })); loadSnaps(group)
        }} />
      )}
      {dialog && dialog.kind === 'blob' && (
        <Modal wide title={`${dialog.name} · ${snapshotLabel(dialog.snap)}`} onClose={() => setDialog(null)}>
          {dialog.error && <div className="status error visible"><Icon name="cross" /> {dialog.error}</div>}
          {dialog.text === null ? <span style={muted}>{tl('mgLoading', 'Reading the server...')}</span> : (
            <pre style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-all', fontSize: '12px', margin: 0, maxHeight: '64vh', overflow: 'auto', background: 'var(--bg-fbfbfc, #fbfbfc)', border, borderRadius: '6px', padding: '8px' }}>{dialog.text}</pre>
          )}
        </Modal>
      )}
      {dialog && dialog.kind === 'prune' && (
        <PruneDialog tl={tl} pbsID={pbsID} ns={ns} group={dialog.group} onClose={() => setDialog(null)} onDone={(n) => {
          setDialog(null); done(tl('mgPruned', 'Prune removed {n} snapshot(s) of {g}.', { n, g: gLabel(dialog.group) })); refresh()
        }} />
      )}
      {dialog && dialog.kind === 'moveGroup' && (
        <MoveDialog tl={tl} title={tl('mgMoveGroupTitle', 'Move {g} to another namespace', { g: gLabel(dialog.group) })}
          from={ns} namespaces={nsList} mergeLabel={tl('mgMergeGroup', 'Merge into a group of the same name there (same owner, no snapshot at the same time)')}
          onClose={() => setDialog(null)} onMove={async (target, merge) => {
            const upid = await call('AdminMoveGroup', pbsID, ns, dialog.group['backup-type'], dialog.group['backup-id'], target, merge)
            setDialog(null); setGroup(null); refresh(); openTask(upid, tl('mgTaskMoveGroup', 'Move group'))
          }} />
      )}
      {dialog && dialog.kind === 'owner' && (
        <OwnerDialog tl={tl} group={dialog.group} login={overview ? overview.login : ''} onClose={() => setDialog(null)} onSave={async (who) => {
          const ok = await askConfirm({
            title: tl('mgOwnerConfirmTitle', 'Give this group another owner?'),
            message: tl('mgOwnerConfirmMsg', 'All {n} snapshot(s) of {g} pass to {who}. A login that is not the new owner may then be unable to back up into the group or change it.', { n: dialog.group['backup-count'], g: gLabel(dialog.group), who }),
            details: [[tl('mgOwnerNow', 'Owner now'), dialog.group.owner || '?'], [tl('mgOwnerNew', 'New owner'), who]],
            confirmLabel: tl('mgOwnerBtn', 'Change owner'), danger: true,
          })
          if (!ok) return
          await call('AdminChangeOwner', pbsID, ns, dialog.group['backup-type'], dialog.group['backup-id'], who)
          setDialog(null); done(tl('mgOwnerDone', '{g} now belongs to {who}.', { g: gLabel(dialog.group), who })); refresh(); setGroup(null)
        }} />
      )}
      {dialog && dialog.kind === 'task' && (
        <TaskLogDialog tl={tl} pbsID={pbsID} upid={dialog.upid} title={dialog.title} onClose={() => { setDialog(null); refresh() }} />
      )}
    </div>
  )
}

function NotesDialog({ tl, dialog, onClose, onSave }) {
  const [text, setText] = useState(dialog.text)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  return (
    <Modal title={tl('mgNotesTitle', 'Notes of {snap}', { snap: snapshotLabel(dialog.snap) })} onClose={onClose}>
      <p style={{ marginTop: 0, ...muted }}>{tl('mgNotesHint', 'The first line is the snapshot\'s comment, shown in lists.')}</p>
      <textarea value={text} onChange={e => setText(e.target.value)} rows={8} style={{ width: '100%', boxSizing: 'border-box', fontFamily: 'inherit' }} autoFocus />
      {err && <div className="status error visible"><Icon name="cross" /> {err}</div>}
      <div style={{ display: 'flex', justifyContent: 'flex-end', gap: '10px', marginTop: '12px' }}>
        <button type="button" className="btn btn-secondary" style={{ margin: 0 }} onClick={onClose}>{tl('cancel', 'Cancel')}</button>
        <button type="button" className="btn" style={{ margin: 0 }} disabled={busy || text === dialog.text}
          onClick={async () => { setBusy(true); try { await onSave(text) } catch (e) { setErr(String(e)); setBusy(false) } }}>{tl('mgSaveNotes', 'Save notes')}</button>
      </div>
    </Modal>
  )
}

function OwnerDialog({ tl, group, login, onClose, onSave }) {
  const [who, setWho] = useState('')
  const [err, setErr] = useState('')
  return (
    <Modal title={tl('mgOwnerTitle', 'Change the owner of {g}', { g: `${group['backup-type']}/${group['backup-id']}` })} onClose={onClose}>
      <div style={muted}>{tl('mgOwnerNowLine', 'Owner now: {o}', { o: group.owner || '?' })}</div>
      <div className="form-group" style={{ marginTop: '10px' }}>
        <label htmlFor="mgOwnerNew">{tl('mgOwnerNew', 'New owner')}</label>
        <input id="mgOwnerNew" type="text" value={who} onChange={e => setWho(e.target.value)} placeholder={login || 'user@pbs or user@pbs!token'} autoFocus spellCheck={false} />
        <div style={muted}>{tl('mgOwnerHint', 'A user (name@realm) or an API token (name@realm!token).')}</div>
      </div>
      {err && <div className="status error visible"><Icon name="cross" /> {err}</div>}
      <div style={{ display: 'flex', justifyContent: 'flex-end', gap: '10px' }}>
        <button type="button" className="btn btn-secondary" style={{ margin: 0 }} onClick={onClose}>{tl('cancel', 'Cancel')}</button>
        <button type="button" className="btn" style={{ margin: 0 }} disabled={!who.trim() || who.trim() === group.owner}
          onClick={async () => { try { await onSave(who.trim()) } catch (e) { setErr(String(e)) } }}>{tl('mgOwnerNext', 'Change owner...')}</button>
      </div>
    </Modal>
  )
}

function MoveDialog({ tl, title, from, namespaces, exclude, mergeLabel, onClose, onMove, extra }) {
  const targets = (namespaces || []).map(n => n.ns).filter(n => n !== from && !(exclude && exclude(n)))
  const [target, setTarget] = useState(targets[0] ?? '')
  const [merge, setMerge] = useState(true)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  return (
    <Modal title={title} onClose={onClose}>
      <div className="form-group">
        <label htmlFor="mgMoveTarget">{tl('mgMoveTo', 'Move to')}</label>
        <select id="mgMoveTarget" value={target} onChange={e => setTarget(e.target.value)}>
          {targets.map(n => <option key={n} value={n}>{nsLabel(n, tl)}</option>)}
        </select>
      </div>
      {extra}
      <label style={{ display: 'flex', gap: '8px', alignItems: 'flex-start', fontSize: '13px' }}>
        <input type="checkbox" checked={merge} onChange={e => setMerge(e.target.checked)} /> {mergeLabel}
      </label>
      {err && <div className="status error visible"><Icon name="cross" /> {err}</div>}
      <div style={{ display: 'flex', justifyContent: 'flex-end', gap: '10px', marginTop: '12px' }}>
        <button type="button" className="btn btn-secondary" style={{ margin: 0 }} onClick={onClose}>{tl('cancel', 'Cancel')}</button>
        <button type="button" className="btn" style={{ margin: 0 }} disabled={busy || targets.length === 0}
          onClick={async () => { setBusy(true); try { await onMove(target, merge) } catch (e) { setErr(String(e)); setBusy(false) } }}>{tl('mgMoveBtn', 'Move')}</button>
      </div>
    </Modal>
  )
}

function PruneDialog({ tl, pbsID, ns, group, onClose, onDone }) {
  const [fields, setFields] = useState({ Last: '', Hourly: '', Daily: '7', Weekly: '4', Monthly: '6', Yearly: '' })
  const [preview, setPreview] = useState(null)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const keep = keepRulesFrom(fields)
  const g = `${group['backup-type']}/${group['backup-id']}`
  const run = async (dryRun) => {
    setBusy(true); setErr('')
    try {
      const items = await call('AdminPrune', pbsID, ns, group['backup-type'], group['backup-id'], keep, dryRun)
      if (dryRun) { setPreview(items || []); setBusy(false); return }
      onDone(pruneSummary(items).remove)
    } catch (e) { setErr(String(e)); setBusy(false) }
  }
  const sum = preview && pruneSummary(preview)
  const apply = async () => {
    const ok = await askConfirm({
      title: tl('mgPruneConfirmTitle', 'Prune {g}?', { g }),
      message: tl('mgPruneConfirmMsg', 'This removes {n} snapshot(s) of the group and keeps {k}. It cannot be undone. Protected snapshots are always kept.', { n: sum.remove, k: sum.keep }),
      details: sum.removed.slice(0, 12).map(i => [tl('mgRemoves', 'Removes'), snapshotLabel(i)]).concat(sum.remove > 12 ? [['', tl('mgAndMore', 'and {n} more', { n: sum.remove - 12 })]] : []),
      confirmLabel: tl('mgPruneBtn', 'Remove {n} snapshot(s)', { n: sum.remove }), danger: true,
    })
    if (ok) run(false)
  }
  const field = (n, label) => (
    <div className="form-group" style={{ flex: '1 1 120px', marginBottom: '8px' }} key={n}>
      <label htmlFor={'mgKeep' + n}>{label}</label>
      <input id={'mgKeep' + n} type="number" min="0" value={fields[n]} onChange={e => { setFields(f => ({ ...f, [n]: e.target.value })); setPreview(null) }} />
    </div>
  )
  return (
    <Modal wide title={tl('mgPruneTitle', 'Prune {g}', { g })} onClose={onClose}>
      <p style={{ marginTop: 0, ...muted }}>{tl('mgPruneHint', 'Keep the newest snapshot of each of the last N hours, days, weeks, months and years, and the last N in any case; the rest of the group goes. Protected snapshots are always kept. Preview first: nothing is removed until you confirm.')}</p>
      <div style={{ display: 'flex', gap: '10px', flexWrap: 'wrap' }}>
        {field('Last', tl('mgKeepLast', 'Keep last'))}
        {field('Hourly', tl('mgKeepHourly', 'Hourly'))}
        {field('Daily', tl('mgKeepDaily', 'Daily'))}
        {field('Weekly', tl('mgKeepWeekly', 'Weekly'))}
        {field('Monthly', tl('mgKeepMonthly', 'Monthly'))}
        {field('Yearly', tl('mgKeepYearly', 'Yearly'))}
      </div>
      {keepRulesEmpty(keep) && <div className="info-box"><Icon name="warning" /> {tl('mgPruneNoRule', 'Give at least one keep rule: with none, prune would remove every snapshot of the group.')}</div>}
      {err && <div className="status error visible"><Icon name="cross" /> {err}</div>}
      {preview && (
        <div style={{ marginTop: '8px' }}>
          <div style={{ fontWeight: 600, marginBottom: '6px' }}>{tl('mgPruneWould', 'Would remove {n}, keep {k} ({p} protected).', { n: sum.remove, k: sum.keep, p: sum.protectedKept })}</div>
          <div style={{ maxHeight: '300px', overflowY: 'auto', border, borderRadius: '6px' }}>
            <table style={{ width: '100%', borderCollapse: 'collapse', fontSize: '12px' }}>
              <tbody>
                {preview.map(i => (
                  <tr key={i['backup-time']} style={{ borderTop: border, color: i.keep ? undefined : 'var(--fg-c53030, #c53030)' }}>
                    <td style={{ padding: '4px 8px' }}>{when(i['backup-time'])}</td>
                    <td style={{ padding: '4px 8px' }}>{i.keep ? tl('mgKeep', 'keep') : tl('mgRemove', 'remove')}{i.protected ? ` (${tl('mgProtected', 'Protected')})` : ''}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      )}
      <div style={{ display: 'flex', justifyContent: 'flex-end', gap: '10px', marginTop: '12px', flexWrap: 'wrap' }}>
        <button type="button" className="btn btn-secondary" style={{ margin: 0 }} onClick={onClose}>{tl('cancel', 'Cancel')}</button>
        <button type="button" className="btn btn-secondary" style={{ margin: 0 }} disabled={busy || keepRulesEmpty(keep)} onClick={() => run(true)}>{tl('mgPreview', 'Preview')}</button>
        <span title={!preview ? tl('mgPreviewFirst', 'Preview first') : ''}>
          <button type="button" className="btn" style={{ margin: 0, background: preview && sum.remove ? 'var(--bg-c53030, #c53030)' : undefined }}
            disabled={busy || !preview || sum.remove === 0} onClick={apply}>
            {preview ? tl('mgPruneBtn', 'Remove {n} snapshot(s)', { n: sum.remove }) : tl('mgPruneBtnNone', 'Remove...')}
          </button>
        </span>
      </div>
    </Modal>
  )
}

function NamespacesPart({ tl, pbsID, overview, current, fail, done, openNs, reloadOverview, openTask }) {
  const list = overview.namespaces || []
  const [rightsOf, setRightsOf] = useState({})
  const [dialog, setDialog] = useState(null)
  useEffect(() => {
    let live = true
    const all = list.slice(0, 60)
    Promise.all(all.map(n => call('AdminRights', pbsID, n.ns).then(r => [n.ns, r]).catch(() => [n.ns, null])))
      .then(pairs => { if (live) setRightsOf(Object.fromEntries(pairs)) })
    return () => { live = false }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pbsID, overview])

  const parentOf = (n) => (n.includes('/') ? n.slice(0, n.lastIndexOf('/')) : '')

  const remove = async (n, withGroups) => {
    const below = namespacesBelow(list, n)
    let groups = 0
    let snaps = 0
    for (const x of below) {
      try {
        const g = await call('AdminListGroups', pbsID, x) || []
        groups += g.length
        snaps += g.reduce((a, y) => a + (y['backup-count'] || 0), 0)
      } catch { /* counted as none */ }
    }
    if (!withGroups && groups > 0) {
      await showNotice({ title: tl('mgNsNotEmpty', 'The namespace is not empty'), message: tl('mgNsNotEmptyMsg', '{ns} and the namespaces below it hold {g} backup group(s). Tick "Also remove the backups in it" to remove them too, or move them first.', { ns: n, g: groups }) })
      return
    }
    const ok = await askConfirm({
      title: tl('mgNsDeleteTitle', 'Remove namespace {ns}?', { ns: n }),
      message: withGroups
        ? tl('mgNsDeleteMsgAll', 'This removes {c} namespace(s) with {g} backup group(s) and {s} snapshot(s). Protected snapshots stay, and so do the namespaces that hold them. It cannot be undone.', { c: below.length, g: groups, s: snaps })
        : tl('mgNsDeleteMsg', 'This removes {c} empty namespace(s).', { c: below.length }),
      details: below.slice(0, 12).map(x => [tl('mgNamespace', 'Namespace'), x]),
      confirmLabel: withGroups ? tl('mgNsDeleteBtnAll', 'Remove {s} snapshot(s) and the namespace', { s: snaps }) : tl('mgNsDeleteBtn', 'Remove namespace'), danger: true,
    })
    if (!ok) return
    try {
      await call('AdminDeleteNamespace', pbsID, n, withGroups)
      done(tl('mgNsDeleted', 'Removed the namespace {ns}.', { ns: n }))
      setDialog(null)
      reloadOverview()
    } catch (e) { fail(e) }
  }

  return (
    <div>
      <div style={{ display: 'flex', gap: '8px', marginBottom: '10px', flexWrap: 'wrap' }}>
        <button type="button" className="btn" style={{ margin: 0 }} onClick={() => setDialog({ kind: 'create', parent: current })}>{tl('mgNsNew', 'New namespace...')}</button>
      </div>
      <div style={{ border, borderRadius: '8px', overflow: 'hidden' }}>
        <table style={{ width: '100%', borderCollapse: 'collapse', fontSize: '13px' }}>
          <thead><tr style={{ textAlign: 'left', background: 'var(--bg-f7fafc, #f7fafc)' }}><th style={{ padding: '7px 10px' }}>{tl('mgNamespace', 'Namespace')}</th><th style={{ padding: '7px 10px' }}>{tl('mgColComment', 'Comment')}</th><th /></tr></thead>
          <tbody>
            {list.map(n => {
              const r = rightsOf[n.ns]
              const parentRights = rightsOf[parentOf(n.ns)]
              const rootWhy = n.ns === '' ? tl('mgWhyRoot', 'The root namespace is always there.') : ''
              return (
                <tr key={n.ns} style={{ borderTop: border }}>
                  <td style={{ padding: '7px 10px', paddingLeft: `${10 + 16 * (n.ns ? n.ns.split('/').length - 1 : 0)}px` }}>
                    {nsLabel(n.ns, tl)}{n.ns === overview.namespace ? <span style={muted}> ({tl('mgServersNs', 'the server\'s')})</span> : ''}{n.ns === current ? <span style={muted}> · {tl('mgShown', 'shown')}</span> : ''}
                  </td>
                  <td style={{ padding: '7px 10px', ...muted }}>{n.comment || ''}</td>
                  <td style={{ padding: '7px 10px' }}>
                    <div style={{ display: 'flex', gap: '4px', justifyContent: 'flex-end', flexWrap: 'wrap' }}>
                      <Act onClick={() => openNs(n.ns)}>{tl('mgNsOpen', 'Show backups')}</Act>
                      <Act why={rootWhy || whyNoModify(r, tl) || (list.length < 2 ? tl('mgWhyOneNs', 'There is no other namespace to move it to.') : '')} onClick={() => setDialog({ kind: 'move', ns: n.ns })}>{tl('mgNsMove', 'Move...')}</Act>
                      <Act danger why={rootWhy || whyNoModify(parentRights ? { ...parentRights } : null, tl)} onClick={() => setDialog({ kind: 'delete', ns: n.ns, withGroups: false })}>{tl('mgNsDelete', 'Remove...')}</Act>
                    </div>
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
      {dialog && dialog.kind === 'create' && (
        <CreateNsDialog tl={tl} pbsID={pbsID} list={list} parent={dialog.parent} rightsOf={rightsOf} onClose={() => setDialog(null)}
          onCreate={async (name) => { await call('AdminCreateNamespace', pbsID, name); setDialog(null); done(tl('mgNsCreated', 'Created the namespace {ns}.', { ns: name })); reloadOverview() }} />
      )}
      {dialog && dialog.kind === 'delete' && (
        <Modal title={tl('mgNsDeleteTitle', 'Remove namespace {ns}?', { ns: dialog.ns })} onClose={() => setDialog(null)}>
          <p style={{ marginTop: 0 }}>{tl('mgNsDeleteIntro', 'An empty namespace is removed with the namespaces below it. One that holds backups is removed only with them.')}</p>
          <label style={{ display: 'flex', gap: '8px', alignItems: 'flex-start', fontSize: '13px' }}>
            <input type="checkbox" checked={dialog.withGroups} onChange={e => setDialog(d => ({ ...d, withGroups: e.target.checked }))} />
            {tl('mgNsDeleteGroups', 'Also remove the backups in it and below it (protected snapshots stay)')}
          </label>
          <div style={{ display: 'flex', justifyContent: 'flex-end', gap: '10px', marginTop: '14px' }}>
            <button type="button" className="btn btn-secondary" style={{ margin: 0 }} onClick={() => setDialog(null)}>{tl('cancel', 'Cancel')}</button>
            <button type="button" className="btn" style={{ margin: 0, background: 'var(--bg-c53030, #c53030)' }} onClick={() => remove(dialog.ns, dialog.withGroups)}>{tl('mgNsDeleteNext', 'Remove...')}</button>
          </div>
        </Modal>
      )}
      {dialog && dialog.kind === 'move' && (
        <MoveDialog tl={tl} title={tl('mgNsMoveTitle', 'Move namespace {ns}', { ns: dialog.ns })} from={dialog.ns} namespaces={list}
          exclude={(x) => x === dialog.ns || x.startsWith(dialog.ns + '/') || x === parentOf(dialog.ns)}
          mergeLabel={tl('mgMergeGroups', 'Merge into groups of the same name there')}
          extra={<p style={muted}>{tl('mgNsMoveHint', '{ns} goes below the namespace chosen, with everything in it, and is then removed from where it was.', { ns: dialog.ns })}</p>}
          onClose={() => setDialog(null)} onMove={async (target, merge) => {
            const leaf = dialog.ns.slice(dialog.ns.lastIndexOf('/') + 1)
            const dest = target ? `${target}/${leaf}` : leaf
            const upid = await call('AdminMoveNamespace', pbsID, dialog.ns, dest, true, merge)
            setDialog(null); reloadOverview(); openTask(upid, tl('mgTaskMoveNs', 'Move namespace'))
          }} />
      )}
    </div>
  )
}

function CreateNsDialog({ tl, list, parent, rightsOf, onClose, onCreate }) {
  const [p, setP] = useState(parent || '')
  const [name, setName] = useState('')
  const [err, setErr] = useState('')
  const full = p ? `${p}/${name.trim()}` : name.trim()
  const bad = !/^[A-Za-z0-9_][A-Za-z0-9._-]*$/.test(name.trim())
  const why = whyNoModify(rightsOf[p], tl) || (full.split('/').length > 7 ? tl('mgNsTooDeep', 'A namespace can be at most 7 levels deep.') : '')
  return (
    <Modal title={tl('mgNsNewTitle', 'New namespace')} onClose={onClose}>
      <div className="form-group">
        <label htmlFor="mgNsParent">{tl('mgNsParent', 'Inside')}</label>
        <select id="mgNsParent" value={p} onChange={e => setP(e.target.value)}>
          {list.map(n => <option key={n.ns} value={n.ns}>{nsLabel(n.ns, tl)}</option>)}
        </select>
      </div>
      <div className="form-group">
        <label htmlFor="mgNsName">{tl('mgNsName', 'Name')}</label>
        <input id="mgNsName" type="text" value={name} onChange={e => setName(e.target.value)} autoFocus spellCheck={false} />
        <div style={muted}>{tl('mgNsNameHint', 'Letters, digits, dot, dash and underscore. It will be {full}.', { full: full || '...' })}</div>
      </div>
      {why && <div className="info-box"><Icon name="info" /> {why}</div>}
      {err && <div className="status error visible"><Icon name="cross" /> {err}</div>}
      <div style={{ display: 'flex', justifyContent: 'flex-end', gap: '10px' }}>
        <button type="button" className="btn btn-secondary" style={{ margin: 0 }} onClick={onClose}>{tl('cancel', 'Cancel')}</button>
        <button type="button" className="btn" style={{ margin: 0 }} disabled={bad || !!why}
          onClick={async () => { try { await onCreate(full) } catch (e) { setErr(String(e)) } }}>{tl('mgNsCreate', 'Create')}</button>
      </div>
    </Modal>
  )
}

function DatastorePart({ tl, pbsID, overview, fail, openTask }) {
  const [usage, setUsage] = useState(null)
  const [usageErr, setUsageErr] = useState('')
  const [rootRights, setRootRights] = useState(null)
  const load = () => {
    setUsageErr('')
    call('AdminStatus', pbsID).then(setUsage).catch(e => { setUsage(null); setUsageErr(String(e)) })
    call('AdminRights', pbsID, '').then(setRootRights).catch(() => setRootRights(null))
  }
  useEffect(load, [pbsID]) // eslint-disable-line react-hooks/exhaustive-deps
  const gc = async () => {
    const ok = await askConfirm({
      title: tl('mgGcTitle', 'Start garbage collection?'),
      message: tl('mgGcMsg', 'Garbage collection frees the space of data no snapshot uses any more (after snapshots were removed or pruned). It removes no snapshot, and the whole datastore {store} is checked; on a big datastore it can take hours. Backups can go on meanwhile.', { store: overview.datastore }),
      confirmLabel: tl('mgGcBtn', 'Start garbage collection'),
    })
    if (!ok) return
    try { openTask(await call('AdminStartGC', pbsID), tl('mgTaskGC', 'Garbage collection')) } catch (e) { fail(e) }
  }
  const pct = usage && usage.total ? Math.round((usage.used / usage.total) * 100) : 0
  return (
    <div>
      <h3 style={{ marginTop: 0 }}>{tl('mgDsUse', 'Use of {store}', { store: overview.datastore })}</h3>
      {usageErr && <div className="status error visible"><Icon name="cross" /> {usageErr}</div>}
      {usage && (
        <div style={{ maxWidth: '560px' }}>
          <div style={{ height: '14px', borderRadius: '7px', background: 'var(--bg-e2e8f0, #e2e8f0)', overflow: 'hidden' }} role="meter" aria-valuenow={pct} aria-valuemin={0} aria-valuemax={100}>
            <div style={{ width: `${pct}%`, height: '100%', background: pct > 90 ? 'var(--bg-c53030, #c53030)' : 'var(--accent)' }} />
          </div>
          <div style={{ display: 'flex', gap: '24px', marginTop: '8px', fontSize: '13px', flexWrap: 'wrap' }}>
            <span>{tl('mgDsTotal', 'Size {v}', { v: formatBytes(usage.total) })}</span>
            <span>{tl('mgDsUsed', 'Used {v} ({p} %)', { v: formatBytes(usage.used), p: pct })}</span>
            <span>{tl('mgDsAvail', 'Free {v}', { v: formatBytes(usage.avail) })}</span>
          </div>
        </div>
      )}
      <div style={{ display: 'flex', gap: '8px', marginTop: '14px', flexWrap: 'wrap', alignItems: 'center' }}>
        <button type="button" className="btn btn-secondary" style={{ margin: 0 }} onClick={load}>{tl('mgRefresh', 'Refresh')}</button>
        <Act primary why={whyNoModify(rootRights, tl)} onClick={gc} style={{ padding: undefined, fontSize: undefined }}>{tl('mgGcStart', 'Start garbage collection...')}</Act>
      </div>
    </div>
  )
}

function TasksPart({ tl, pbsID, fail, openTask }) {
  const [all, setAll] = useState(false)
  const [tasks, setTasks] = useState(null)
  const load = () => call('AdminListTasks', pbsID, all).then(t => setTasks(t || [])).catch(e => { setTasks([]); fail(e) })
  useEffect(() => { load() }, [pbsID, all]) // eslint-disable-line react-hooks/exhaustive-deps
  const stop = async (task) => {
    const ok = await askConfirm({ title: tl('mgTaskStopTitle', 'Stop this task?'), message: taskTitle(task, tl), confirmLabel: tl('mgTaskStop', 'Stop task'), danger: true })
    if (!ok) return
    try { await call('AdminStopTask', pbsID, task.upid); load() } catch (e) { fail(e) }
  }
  return (
    <div>
      <div style={{ display: 'flex', gap: '12px', alignItems: 'center', marginBottom: '10px', flexWrap: 'wrap' }}>
        <label style={{ display: 'flex', gap: '6px', alignItems: 'center', fontSize: '13px' }}>
          <input type="checkbox" checked={all} onChange={e => setAll(e.target.checked)} /> {tl('mgTasksAll', 'Also tasks that have ended')}
        </label>
        <button type="button" className="btn btn-secondary" style={{ margin: 0 }} onClick={load}>{tl('mgRefresh', 'Refresh')}</button>
        <span style={muted}>{tl('mgTasksHint', 'The tasks of this login on this datastore.')}</span>
      </div>
      <div style={{ border, borderRadius: '8px', overflowX: 'auto' }}>
        <table style={{ width: '100%', borderCollapse: 'collapse', fontSize: '13px' }}>
          <thead><tr style={{ textAlign: 'left', background: 'var(--bg-f7fafc, #f7fafc)' }}>
            <th style={{ padding: '7px 10px' }}>{tl('mgTaskStarted', 'Started')}</th><th style={{ padding: '7px 10px' }}>{tl('mgTaskEnded', 'Ended')}</th>
            <th style={{ padding: '7px 10px' }}>{tl('mgTaskWhat', 'Task')}</th><th style={{ padding: '7px 10px' }}>{tl('mgColState', 'State')}</th><th />
          </tr></thead>
          <tbody>
            {tasks === null && <tr><td colSpan={5} style={{ padding: '10px', ...muted }}>{tl('mgLoading', 'Reading the server...')}</td></tr>}
            {tasks && tasks.length === 0 && <tr><td colSpan={5} style={{ padding: '10px', ...muted }}>{all ? tl('mgNoTasks', 'No tasks.') : tl('mgNoRunning', 'No task is running.')}</td></tr>}
            {(tasks || []).map(task => {
              const st = taskState(task)
              const bad = st !== 'running' && st !== 'OK' && !st.startsWith('WARNINGS')
              return (
                <tr key={task.upid} style={{ borderTop: border }}>
                  <td style={{ padding: '7px 10px', whiteSpace: 'nowrap' }}>{when(task.starttime)}</td>
                  <td style={{ padding: '7px 10px', whiteSpace: 'nowrap' }}>{when(task.endtime)}</td>
                  <td style={{ padding: '7px 10px' }}>{taskTitle(task, tl)}</td>
                  <td style={{ padding: '7px 10px', color: bad ? 'var(--fg-c53030, #c53030)' : undefined }}>{st === 'running' ? tl('mgRunning', 'running') : st}</td>
                  <td style={{ padding: '7px 10px' }}>
                    <div style={{ display: 'flex', gap: '4px', justifyContent: 'flex-end' }}>
                      <Act onClick={() => openTask(task.upid, taskTitle(task, tl))}>{tl('mgTaskLog', 'Log')}</Act>
                      <Act danger why={st === 'running' ? '' : tl('mgWhyEnded', 'The task has ended.')} onClick={() => stop(task)}>{tl('mgTaskStop', 'Stop task')}</Act>
                    </div>
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
    </div>
  )
}

// The log of a server task, followed while it runs (every second).
function TaskLogDialog({ tl, pbsID, upid, title, onClose }) {
  const [lines, setLines] = useState([])
  const [state, setState] = useState({ running: true })
  const [err, setErr] = useState('')
  const box = useRef(null)
  useEffect(() => {
    let live = true
    let next = 0
    let timer = null
    const poll = async () => {
      try {
        const part = await call('AdminTaskLog', pbsID, upid, next)
        if (!live) return
        next = part.next
        if (part.lines && part.lines.length) setLines(l => l.concat(part.lines))
        setState(part)
        if (part.running) timer = setTimeout(poll, 1000)
      } catch (e) { if (live) setErr(String(e)) }
    }
    poll()
    return () => { live = false; if (timer) clearTimeout(timer) }
  }, [pbsID, upid])
  useEffect(() => { if (box.current) box.current.scrollTop = box.current.scrollHeight }, [lines])
  const stop = async () => {
    try { await call('AdminStopTask', pbsID, upid) } catch (e) { setErr(String(e)) }
  }
  return (
    <Modal wide title={title || tl('mgTaskLogTitle', 'Task log')} onClose={onClose}>
      <div style={{ ...muted, marginBottom: '6px', wordBreak: 'break-all' }}>{upid}</div>
      <div style={{ marginBottom: '6px', fontWeight: 600, color: state.failed ? 'var(--fg-c53030, #c53030)' : undefined }}>
        {state.running ? tl('mgTaskRunning', 'Running...') : state.failed ? tl('mgTaskFailed', 'Failed: {s}', { s: state.exitStatus }) : tl('mgTaskEndedOK', 'Ended: {s}', { s: state.exitStatus || 'OK' })}
      </div>
      {err && <div className="status error visible"><Icon name="cross" /> {err}</div>}
      <div ref={box} style={{ height: '380px', overflow: 'auto', border, borderRadius: '6px', background: 'var(--bg-fbfbfc, #fbfbfc)', padding: '8px', fontFamily: 'Consolas, "DejaVu Sans Mono", monospace', fontSize: '12px', lineHeight: 1.45 }}>
        {lines.map((l, i) => <div key={i} style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-all' }}>{l}</div>)}
      </div>
      <div style={{ display: 'flex', justifyContent: 'flex-end', gap: '10px', marginTop: '12px' }}>
        <Act danger why={state.running ? '' : tl('mgWhyEnded', 'The task has ended.')} onClick={stop} style={{ padding: undefined, fontSize: undefined }}>{tl('mgTaskStop', 'Stop task')}</Act>
        <button type="button" className="btn" style={{ margin: 0 }} onClick={onClose}>{tl('mgClose', 'Close')}</button>
      </div>
    </Modal>
  )
}
