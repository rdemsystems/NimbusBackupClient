import { useEffect, useRef, useState } from 'react'
import { useTranslation } from '../i18n/i18nContext'
import Icon from './Icon'
import RadioGroup from './RadioGroup'

// MasterKeyDialog does the master key jobs of salvanza-cli key (gui/master_key.go):
//   mode "create":  make a master key pair in a folder the user picks; its
//                   public half becomes the server's master public key, so
//                   every backup stores a copy of the encryption key locked
//                   with it.
//   mode "recover": open such a copy (from a snapshot on the server, or a
//                   saved rsa-encrypted.key file) with the private half, and
//                   store the recovered key in the keys folder.
// Passphrases are only sent to the backend, never shown or kept.

function api(name) {
  if (window.go && window.go.main && window.go.main.App) return window.go.main.App[name]
  return undefined
}

// KeyDialogShell is the frame the key dialogs share: Escape closes it, Tab
// stays inside, focus goes back on close.
export function KeyDialogShell({ title, busy, onClose, children, width = '600px' }) {
  const boxRef = useRef(null)
  useEffect(() => {
    const was = document.activeElement
    if (boxRef.current) {
      const first = boxRef.current.querySelector('input:not([disabled]), button:not([disabled])')
      if (first) first.focus()
      else boxRef.current.focus()
    }
    return () => { if (was && document.contains(was)) was.focus() }
  }, [])
  const onKeyDown = (e) => {
    if (e.key === 'Escape') {
      e.preventDefault()
      if (!busy) onClose()
      return
    }
    if (e.key !== 'Tab' || !boxRef.current) return
    const items = [...boxRef.current.querySelectorAll('button:not([disabled]), input:not([disabled]), select:not([disabled])')]
    if (items.length === 0) { e.preventDefault(); return }
    const i = items.indexOf(document.activeElement)
    const next = e.shiftKey ? (i <= 0 ? items.length - 1 : i - 1) : (i === items.length - 1 ? 0 : i + 1)
    e.preventDefault()
    items[next].focus()
  }
  return (
    <div
      style={{ position: 'fixed', inset: 0, background: 'var(--bg-000000-a50, rgba(0,0,0,0.5))', display: 'flex', alignItems: 'center', justifyContent: 'center', zIndex: 1250, padding: '16px' }}
      onKeyDown={onKeyDown}
    >
      <div ref={boxRef} tabIndex={-1} role="dialog" aria-modal="true" aria-label={title}
        style={{ maxWidth: width, width: '100%', background: 'var(--bg-ffffff, #fff)', borderRadius: '8px', overflow: 'hidden', boxShadow: '0 12px 44px var(--sh-000000-a35, rgba(0,0,0,.35))', outline: 'none' }}>
        <div style={{ background: 'var(--accent)', color: 'var(--fg-ffffff, #fff)', padding: '12px 18px', fontSize: '16px', fontWeight: 600, display: 'flex', gap: '10px' }}>
          <Icon name="key" size="20px" /><span>{title}</span>
        </div>
        <div style={{ padding: '18px', color: 'var(--fg-2d3748, #2d3748)', fontSize: '14px', lineHeight: 1.5, maxHeight: '75vh', overflowY: 'auto' }}>
          {children}
        </div>
      </div>
    </div>
  )
}

export const note = (color) => ({ fontSize: '13px', color, marginTop: '6px', wordBreak: 'break-word' })
export const warnBox = {
  backgroundColor: 'var(--bg-fff3cd, #fff3cd)', borderLeft: '4px solid var(--bd-ffc107, #ffc107)',
  borderRadius: '4px', padding: '10px 12px', fontSize: '13px', margin: '10px 0',
}
const row = { display: 'flex', gap: '8px', alignItems: 'stretch' }
const btn = { margin: 0, whiteSpace: 'nowrap', padding: '8px 12px' }

export default function MasterKeyDialog({ mode, serverId, onClose, onCreated, onRecovered }) {
  const { t } = useTranslation()
  const tl = (key, fallback) => { const v = t(key); return v === key ? fallback : v }
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState(null) // { ok, text }
  const [done, setDone] = useState(null)

  // create
  const [folder, setFolder] = useState('')
  const [pass1, setPass1] = useState('')
  const [pass2, setPass2] = useState('')

  // recover
  const [privFile, setPrivFile] = useState('')
  const [masterPass, setMasterPass] = useState('')
  const [source, setSource] = useState(serverId ? 'snapshot' : 'file')
  const [copyFile, setCopyFile] = useState('')
  const [snaps, setSnaps] = useState(null) // null: not read yet
  const [snapPick, setSnapPick] = useState('')

  useEffect(() => {
    if (mode !== 'recover' || source !== 'snapshot' || snaps !== null) return undefined
    const list = api('ListKeyCopySnapshots')
    if (!list || !serverId) { setSnaps([]); return undefined }
    let live = true
    Promise.resolve().then(() => list(serverId))
      .then((r) => { if (!live) return; const l = r || []; setSnaps(l); if (l.length) setSnapPick(`${l[0].backup_type}/${l[0].backup_id}/${l[0].unix}`) })
      .catch((e) => { if (live) { setSnaps([]); setMsg({ ok: false, text: String(e) }) } })
    return () => { live = false }
  }, [mode, source, snaps, serverId])

  const pick = async (kind, set) => {
    const fn = kind === 'folder' ? api('ChooseMasterKeyFolder') : api('OpenMasterKeyFileDialog')
    if (!fn) return
    try {
      const p = kind === 'folder' ? await fn() : await fn(kind)
      if (p) set(p)
    } catch (e) {
      setMsg({ ok: false, text: String(e) })
    }
  }

  const create = async () => {
    setMsg(null)
    if (pass1.length < 5) { setMsg({ ok: false, text: tl('masterKeyPassShort', 'The passphrase needs at least 5 characters.') }); return }
    if (pass1 !== pass2) { setMsg({ ok: false, text: tl('masterKeyPassMismatch', 'The two passphrases are not the same.') }); return }
    const fn = api('CreateMasterKeyPair')
    if (!fn) return
    setBusy(tl('masterKeyMaking', 'Making a 4096 bit master key. This takes a few seconds...'))
    try {
      const r = await fn(folder, pass1)
      setPass1(''); setPass2('')
      setDone(r)
      if (onCreated && r && r.imported) onCreated(r.imported)
    } catch (e) {
      setMsg({ ok: false, text: String(e) })
    } finally {
      setBusy(false)
    }
  }

  const recover = async () => {
    setMsg(null)
    const fn = api('RecoverKeyWithMasterKey')
    if (!fn) return
    const req = { private_key_file: privFile, master_passphrase: masterPass }
    if (source === 'file') {
      req.key_copy_file = copyFile
    } else {
      const [bt, ...rest] = snapPick.split('/')
      const unix = Number(rest.pop())
      req.pbs_id = serverId || ''
      req.backup_type = bt
      req.backup_id = rest.join('/')
      req.unix = unix
    }
    setBusy(tl('masterKeyRecovering', 'Recovering the key...'))
    try {
      const r = await fn(req)
      setMasterPass('')
      setDone(r)
    } catch (e) {
      const text = String(e)
      setMsg({ ok: false, text: /wrong password|incorrect password|decrypt/i.test(text) ? tl('masterKeyRecoverWrong', 'The master key could not open the copy: is the passphrase correct, and is it the master key these backups were made with?') + ` (${text})` : text })
    } finally {
      setBusy(false)
    }
  }

  const title = mode === 'create' ? tl('masterKeyCreateTitle', 'Create a master key') : tl('masterKeyRecoverTitle', 'Recover a lost key with the master key')
  const footer = (main, mainLabel, disabled) => (
    <div style={{ display: 'flex', justifyContent: 'flex-end', gap: '10px', marginTop: '16px' }}>
      <button type="button" className="btn btn-secondary" style={{ margin: 0 }} onClick={onClose} disabled={!!busy}>
        {done ? tl('close', 'Close') : tl('cancel', 'Cancel')}
      </button>
      {!done && <button type="button" className="btn" style={{ margin: 0 }} onClick={main} disabled={!!busy || disabled}>{mainLabel}</button>}
    </div>
  )
  const status = (
    <>
      {typeof busy === 'string' && <div role="status" style={note('var(--fg-64748b, #64748b)')}>{busy}</div>}
      {msg && <div role="alert" style={{ ...note(msg.ok ? 'var(--fg-1a7f37, #1a7f37)' : 'var(--fg-c62828, #c62828)'), fontWeight: 600 }}>{msg.text}</div>}
    </>
  )

  if (mode === 'create') {
    return (
      <KeyDialogShell title={title} busy={!!busy} onClose={onClose}>
        {!done && (
          <>
            <p style={{ marginTop: 0 }}>{tl('masterKeyCreateIntro', 'A master key lets you recover this server\'s encryption key if it is ever lost. Each backup then stores a copy of the encryption key, locked with the master key\'s public half. Only the private half, with its passphrase, can open that copy.')}</p>
            <div style={warnBox}>
              <Icon name="warning" /> {tl('masterKeyCreateWarn', 'Keep the private half (master-private.pem) and its passphrase somewhere safe and away from this computer: a USB stick in a drawer, a password manager. They are never stored by this app. If you lose them, a lost encryption key cannot be recovered, by anyone.')}
            </div>
            <div className="form-group">
              <label>{tl('masterKeyFolder', 'Folder for the master key files')}</label>
              <div style={row}>
                <input type="text" value={folder} onChange={(e) => setFolder(e.target.value)} spellCheck={false} style={{ flex: '1 1 auto', minWidth: 0 }} />
                <button type="button" className="btn btn-secondary" style={btn} onClick={() => pick('folder', setFolder)} disabled={!!busy}>
                  <Icon name="folder" /> {tl('choose', 'Choose...')}
                </button>
              </div>
            </div>
            <div className="form-group">
              <label>{tl('masterKeyPass', 'Passphrase for the private half')}</label>
              <input type="password" value={pass1} onChange={(e) => setPass1(e.target.value)} autoComplete="new-password" spellCheck={false} />
            </div>
            <div className="form-group no-bottom-margin">
              <label>{tl('masterKeyPassAgain', 'The passphrase again')}</label>
              <input type="password" value={pass2} onChange={(e) => setPass2(e.target.value)} autoComplete="new-password" spellCheck={false} />
            </div>
          </>
        )}
        {done && (
          <>
            <p style={{ marginTop: 0 }}><Icon name="check" /> {tl('masterKeyCreated', 'The master key was made.')}</p>
            <div style={{ fontSize: '13px', wordBreak: 'break-all' }}>
              <div>{tl('masterKeyPrivateAt', 'Private half (keep it safe, away from this computer):')} {done.private_path}</div>
              <div>{tl('masterKeyPublicAt', 'Public half:')} {done.public_path}</div>
              <div>{tl('masterKeyFingerprint', 'Fingerprint:')} {done.imported && done.imported.fingerprint}</div>
            </div>
            <div style={warnBox}>{tl('masterKeyCreatedNext', 'Its public half is now set for this server. Save the server, and from the next backup on each snapshot holds a copy of the key. Move master-private.pem off this computer now.')}</div>
          </>
        )}
        {status}
        {footer(create, tl('masterKeyCreateBtn', 'Create master key'), !folder.trim() || !pass1 || !pass2)}
      </KeyDialogShell>
    )
  }

  const recovered = done && done.info
  return (
    <KeyDialogShell title={title} busy={!!busy} onClose={onClose}>
      {!done && (
        <>
          <p style={{ marginTop: 0 }}>{tl('masterKeyRecoverIntro', 'Backups made with a master public key hold a copy of their encryption key. The master key\'s private half opens it, and the key is stored in the keys folder again, without a passphrase.')}</p>
          <div className="form-group">
            <label>{tl('masterKeyPrivateFile', 'Master private key (master-private.pem)')}</label>
            <div style={row}>
              <input type="text" value={privFile} onChange={(e) => setPrivFile(e.target.value)} spellCheck={false} style={{ flex: '1 1 auto', minWidth: 0 }} />
              <button type="button" className="btn btn-secondary" style={btn} onClick={() => pick('private', setPrivFile)} disabled={!!busy}>
                <Icon name="folder" /> {tl('choose', 'Choose...')}
              </button>
            </div>
          </div>
          <div className="form-group">
            <label>{tl('masterKeyPassOf', 'Its passphrase')}</label>
            <input type="password" value={masterPass} onChange={(e) => setMasterPass(e.target.value)} autoComplete="off" spellCheck={false} />
          </div>
          <div className="form-group">
            <label id="mk-source">{tl('masterKeySource', 'Where the copy of the key is')}</label>
            <RadioGroup name="mk-source" labelId="mk-source" value={source} onChange={(v) => { setSource(v); setMsg(null) }} disabled={!!busy}
              options={[
                { value: 'snapshot', label: tl('masterKeySourceSnap', 'In a snapshot on this server') },
                { value: 'file', label: tl('masterKeySourceFile', 'In a saved file (rsa-encrypted.key)') },
              ]} />
          </div>
          {source === 'snapshot' && (
            <div className="form-group no-bottom-margin">
              <label>{tl('masterKeySnapshot', 'Snapshot')}</label>
              {snaps === null && <div style={note('var(--fg-64748b, #64748b)')}>{tl('masterKeyListing', 'Looking for snapshots with a copy of their key...')}</div>}
              {snaps !== null && snaps.length === 0 && (
                <div style={note('var(--fg-a06000, #a06000)')}>{serverId
                  ? tl('masterKeyNoSnaps', 'No snapshot on this server holds a copy of its key. Only backups made with a master public key do.')
                  : tl('masterKeySaveFirst', 'Save the server first, or use a saved file.')}</div>
              )}
              {snaps && snaps.length > 0 && (
                <select value={snapPick} onChange={(e) => setSnapPick(e.target.value)} disabled={!!busy}>
                  {snaps.map((s) => {
                    const v = `${s.backup_type}/${s.backup_id}/${s.unix}`
                    return <option key={v} value={v}>{`${s.backup_id} (${s.backup_type}), ${s.time}`}</option>
                  })}
                </select>
              )}
            </div>
          )}
          {source === 'file' && (
            <div className="form-group no-bottom-margin">
              <label>{tl('masterKeyCopyFile', 'Saved key copy')}</label>
              <div style={row}>
                <input type="text" value={copyFile} onChange={(e) => setCopyFile(e.target.value)} spellCheck={false} style={{ flex: '1 1 auto', minWidth: 0 }} />
                <button type="button" className="btn btn-secondary" style={btn} onClick={() => pick('copy', setCopyFile)} disabled={!!busy}>
                  <Icon name="folder" /> {tl('choose', 'Choose...')}
                </button>
              </div>
              <div style={note('var(--fg-666666, #666)')}>{tl('masterKeyCopyHint', 'salvanza-cli restore <snapshot> rsa-encrypted.key <file> saves one; no key is needed for that.')}</div>
            </div>
          )}
        </>
      )}
      {recovered && (
        <>
          <p style={{ marginTop: 0 }}><Icon name="check" /> {tl('masterKeyRecovered', 'The key was recovered.')}</p>
          <div style={{ fontSize: '13px', wordBreak: 'break-all' }}>
            <div>{recovered.path}</div>
            <div>{tl('masterKeyFingerprint', 'Fingerprint:')} {recovered.fingerprint}</div>
          </div>
          <div style={warnBox}>{tl('masterKeyRecoveredNext', 'Compare the fingerprint with your notes. Use this key for the server, save the server, and make a copy of the key file somewhere safe.')}</div>
        </>
      )}
      {status}
      <div style={{ display: 'flex', justifyContent: 'flex-end', gap: '10px', marginTop: '16px' }}>
        <button type="button" className="btn btn-secondary" style={{ margin: 0 }} onClick={onClose} disabled={!!busy}>
          {done ? tl('close', 'Close') : tl('cancel', 'Cancel')}
        </button>
        {!done && (
          <button type="button" className="btn" style={{ margin: 0 }} onClick={recover}
            disabled={!!busy || !privFile.trim() || !masterPass || (source === 'file' ? !copyFile.trim() : !snapPick)}>
            {tl('masterKeyRecoverBtn', 'Recover the key')}
          </button>
        )}
        {recovered && onRecovered && (
          <button type="button" className="btn" style={{ margin: 0 }} onClick={() => onRecovered(recovered)}>
            {tl('masterKeyUseKey', 'Use this key for the server')}
          </button>
        )}
      </div>
    </KeyDialogShell>
  )
}
