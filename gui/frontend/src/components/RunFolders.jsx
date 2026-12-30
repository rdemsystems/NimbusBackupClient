import { useEffect, useRef, useState } from 'react'
import RadioGroup from './RadioGroup'
import Icon from './Icon'
import { addFolderLine, folderLine, folderLines, runGuards, typedAgain } from './runFolders.mjs'
import { WEB_NEEDS_ADMIN } from '../webAccess'

// Step 1 of Undelete and Roll back: the folders of the Backup Set, or only
// the folders typed or picked here, for this run only (the set is not
// changed). Machine sets only; a folder set shows the choice disabled and
// why. The guard dialog asks what a system folder or a drive's root needs
// before the run starts (runFolders.mjs); the backend checks it all again.

// onWindows: the folders are Windows paths (capitals aside when compared).
export const onWindows = (ui) => ui.os ? ui.os === 'windows' : (typeof navigator !== 'undefined' && /Windows/i.test(navigator.userAgent || ''))

export function RunFoldersChoice({ ui, idSuffix, job, mode, onMode, text, onText, disabled }) {
  const { t, tl } = ui
  const machine = !!job && job.backupType === 'machine'
  const why = !job ? '' : !machine
    ? tl('runFoldersMachineOnly', 'Only these folders is for machine Backup Sets: a folder Backup Set works on its own folders.')
    : (WEB_NEEDS_ADMIN || '')
  const off = disabled || !machine || !!WEB_NEEDS_ADMIN
  const win = onWindows(ui)
  const labelId = `runfolders-label-${idSuffix}`
  const browse = async () => {
    try {
      const last = folderLines(text).slice(-1)[0] || ''
      const d = ui.pickRunFolder ? await ui.pickRunFolder(last) : await ui.OpenRestoreDestDialog()
      if (d) onText(addFolderLine(text, d, win))
    } catch (e) { ui.showStatus?.('❌ ' + e, 'error') }
  }
  if (!job) return null
  return (
    <div className="form-group">
      <label id={labelId}>{tl('runFoldersLabel', 'Folders for this run')}</label>
      <RadioGroup name={`runfolders-${idSuffix}`} labelId={labelId} value={machine ? mode : 'set'} onChange={onMode} disabled={off}
        options={[
          { value: 'set', label: tl('runFoldersSet', 'Folders of the Backup Set') },
          { value: 'only', label: tl('runFoldersOnly', 'Only these folders') },
        ]} />
      {why && <div style={{fontSize: '12px', color: 'var(--fg-718096, #718096)', marginTop: '4px'}}>{why}</div>}
      {machine && mode === 'only' && (
        <div style={{marginTop: '8px'}}>
          <label htmlFor={`runfolders-text-${idSuffix}`} style={{fontWeight: 'normal', fontSize: '13px'}}>
            {tl('runFoldersHint', 'One folder per line. For this run only: the Backup Set is not changed. Only these folders and their subfolders are looked at and changed.')}
          </label>
          <div style={{display: 'flex', gap: '8px', alignItems: 'flex-start'}}>
            <textarea id={`runfolders-text-${idSuffix}`} rows={4} value={text} onChange={(e) => onText(e.target.value)} disabled={disabled}
              placeholder={win ? 'C:\\Users\\Name\\Documents' : '/home/name/Documents'} style={{flex: 1, fontFamily: 'Consolas, monospace', fontSize: '13px'}} />
            <button type="button" className="btn btn-secondary" style={{margin: 0}} onClick={browse} disabled={disabled}>{t('browse') !== 'browse' ? t('browse') : 'Browse...'}</button>
          </div>
        </div>
      )}
    </div>
  )
}

// classText names what a folder is, for the warning.
function classText(tl, cls) {
  return cls === 'driveRoot' ? tl('runFoldersDriveRoot', 'the root of a drive') : tl('runFoldersSystem', 'a system folder')
}

// useRunFolderGuard is the guard dialog of a page: ask shows it for a run
// of kind on the checked folders (check: CheckRunFolders' answer) and gives
// { confirm, password }, or null when cancelled; dialog is to be rendered.
export function useRunFolderGuard() {
  const [req, setReq] = useState(null)
  const ask = (opts) => new Promise((resolve) => setReq({ ...opts, resolve }))
  const dialog = req && <RunFolderGuardDialog req={req} done={(v) => { const r = req; setReq(null); r.resolve(v) }} />
  return [ask, dialog]
}

function RunFolderGuardDialog({ req, done }) {
  const { ui, kind, check, message, title, confirmLabel } = req
  const { tl } = ui
  const win = onWindows(ui)
  const g = runGuards(kind, check.folders)
  const [typed, setTyped] = useState(g.typed.map(() => ''))
  const [password, setPassword] = useState('')
  const boxRef = useRef(null)
  useEffect(() => { boxRef.current?.querySelector('input,button')?.focus() }, [])
  const askPassword = g.password && check.password === 'app'
  const ok = typedAgain(g.typed, typed, win) && (!askPassword || password !== '')
  const what = kind === 'rollback'
    ? tl('runFoldersWarnRollback', 'Roll back replaces the files there that have changed since the backup with the backup\'s versions, and restores the missing ones. Replacing system files can stop the system or its programs from working.')
    : tl('runFoldersWarnUndelete', 'Undelete puts back the files the backup has there and that are gone now, anywhere on the drive, with the owners and permissions the backup recorded.')
  const submit = () => { if (ok) done({ confirm: typed.map(folderLine), password: askPassword ? password : '' }) }
  return (
    <div style={{position: 'fixed', inset: 0, background: 'var(--bg-000000-a50, rgba(0,0,0,0.5))', display: 'flex', alignItems: 'center', justifyContent: 'center', zIndex: 1300, padding: '16px'}}
      onKeyDown={(e) => { if (e.key === 'Escape') { e.preventDefault(); done(null) } }}>
      <div ref={boxRef} role="alertdialog" aria-modal="true" aria-labelledby="runfolders-guard-title"
        style={{maxWidth: '560px', width: '100%', background: 'var(--bg-ffffff, #fff)', borderRadius: '8px', overflow: 'hidden', boxShadow: '0 12px 44px var(--sh-000000-a35, rgba(0,0,0,.35))'}}>
        <div id="runfolders-guard-title" style={{background: 'var(--bg-c53030, #c53030)', color: 'var(--fg-ffffff, #fff)', padding: '12px 18px', fontSize: '16px', fontWeight: 600, display: 'flex', alignItems: 'center', gap: '10px'}}>
          <Icon name="warning" size="20px" /><span>{title}</span>
        </div>
        <form onSubmit={(e) => { e.preventDefault(); submit() }} style={{padding: '18px', fontSize: '14px', lineHeight: 1.55, maxHeight: '70vh', overflowY: 'auto', overflowWrap: 'anywhere'}}>
          <p style={{marginTop: 0}}>{message}</p>
          {g.warn.length > 0 && (
            <div className="info-box" style={{borderColor: 'var(--bd-e53e3e, #e53e3e)'}}>
              <ul style={{margin: '0 0 6px', paddingLeft: '18px'}}>
                {g.warn.map((f) => <li key={f.path}><code>{f.path}</code>: {classText(tl, f.class)}</li>)}
              </ul>
              {what}
            </div>
          )}
          {g.typed.map((p, i) => (
            <div className="form-group" key={p}>
              <label htmlFor={`runfolders-typed-${i}`}>{tl('runFoldersTypeAgain', 'Type {path} again to confirm, exactly as it is').replace('{path}', p)}</label>
              <input id={`runfolders-typed-${i}`} type="text" autoComplete="off" spellCheck={false} value={typed[i]}
                onChange={(e) => { const next = [...typed]; next[i] = e.target.value; setTyped(next) }} />
            </div>
          ))}
          {askPassword && (
            <div className="form-group">
              <label htmlFor="runfolders-password">{tl('runFoldersPassword', 'The password of {account}, to confirm').replace('{account}', check.account || '')}</label>
              <input id="runfolders-password" type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
            </div>
          )}
          {g.password && check.password === 'page' && (
            <p style={{fontSize: '13px', color: 'var(--fg-718096, #718096)'}}>{tl('runFoldersPagePassword', 'The page asks for your password again when the run starts.')}</p>
          )}
          <div style={{display: 'flex', justifyContent: 'flex-end', gap: '10px', flexWrap: 'wrap'}}>
            <button type="button" className="btn btn-secondary" style={{margin: 0}} onClick={() => done(null)}>{tl('cancel', 'Cancel')}</button>
            <button type="submit" className="btn" style={{margin: 0, background: 'var(--bg-c53030, #c53030)'}} disabled={!ok}>{confirmLabel}</button>
          </div>
        </form>
      </div>
    </div>
  )
}

// useRunFolderUnlock is step 1's password, for an app that works through the
// background service (the check's unlock): unlock shows it for the checked
// folders of set jobId and gives true once the service took the password
// (UnlockRunFolders), false when cancelled; nothing to ask otherwise.
export function useRunFolderUnlock() {
  const [req, setReq] = useState(null)
  const unlock = (opts) => {
    if (!opts.check || !opts.check.unlock || opts.check.unlocked) return Promise.resolve(true)
    return new Promise((resolve) => setReq({ ...opts, resolve }))
  }
  const dialog = req && <RunFolderUnlockDialog req={req} done={(v) => { const r = req; setReq(null); r.resolve(v) }} />
  return [unlock, dialog]
}

function RunFolderUnlockDialog({ req, done }) {
  const { ui, check, jobId, folders } = req
  const { tl } = ui
  const [password, setPassword] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const inputRef = useRef(null)
  useEffect(() => { inputRef.current?.focus() }, [])
  const submit = async () => {
    if (password === '' || busy) return
    setBusy(true); setError('')
    try {
      await ui.UnlockRunFolders(jobId, folders, password)
      done(true)
    } catch (e) {
      setError(String(e)); setPassword(''); setBusy(false)
      inputRef.current?.focus()
    }
  }
  return (
    <div style={{position: 'fixed', inset: 0, background: 'var(--bg-000000-a50, rgba(0,0,0,0.5))', display: 'flex', alignItems: 'center', justifyContent: 'center', zIndex: 1300, padding: '16px'}}
      onKeyDown={(e) => { if (e.key === 'Escape') { e.preventDefault(); done(false) } }}>
      <div role="dialog" aria-modal="true" aria-labelledby="runfolders-unlock-title"
        style={{maxWidth: '520px', width: '100%', background: 'var(--bg-ffffff, #fff)', borderRadius: '8px', overflow: 'hidden', boxShadow: '0 12px 44px var(--sh-000000-a35, rgba(0,0,0,.35))'}}>
        <div id="runfolders-unlock-title" style={{background: 'var(--bg-2b6cb0, #2b6cb0)', color: 'var(--fg-ffffff, #fff)', padding: '12px 18px', fontSize: '16px', fontWeight: 600}}>
          {tl('runFoldersUnlockTitle', 'Confirm with your password')}
        </div>
        <form onSubmit={(e) => { e.preventDefault(); submit() }} style={{padding: '18px', fontSize: '14px', lineHeight: 1.55, overflowWrap: 'anywhere'}}>
          <p style={{marginTop: 0}}>{tl('runFoldersUnlockText', 'Through the background service, folders other than the Backup Set\'s are looked at and changed only with an administrator\'s password. It is asked once for these folders, for 10 minutes.')}</p>
          <ul style={{margin: '0 0 12px', paddingLeft: '18px'}}>
            {(check.folders || []).map((f) => <li key={f.path}><code>{f.path}</code></li>)}
          </ul>
          <div className="form-group">
            <label htmlFor="runfolders-unlock-password">{tl('runFoldersPassword', 'The password of {account}, to confirm').replace('{account}', check.account || '')}</label>
            <input id="runfolders-unlock-password" ref={inputRef} type="password" autoComplete="current-password" value={password}
              onChange={(e) => setPassword(e.target.value)} disabled={busy} />
          </div>
          {error && <div className="info-box" role="alert" style={{borderColor: 'var(--bd-e53e3e, #e53e3e)', color: 'var(--fg-c53030, #c53030)', margin: '0 0 12px'}}>{error}</div>}
          <div style={{display: 'flex', justifyContent: 'flex-end', gap: '10px', flexWrap: 'wrap'}}>
            <button type="button" className="btn btn-secondary" style={{margin: 0}} onClick={() => done(false)} disabled={busy}>{tl('cancel', 'Cancel')}</button>
            <button type="submit" className="btn" style={{margin: 0}} disabled={password === '' || busy}>{tl('runFoldersUnlockBtn', 'Confirm')}</button>
          </div>
        </form>
      </div>
    </div>
  )
}

// runFoldersAsk asks before a run of kind on the run folders of check: the
// guard dialog when a folder needs it, else the plain question (askConfirm).
// It gives the start call's run folders, or null when cancelled.
export async function runFoldersAsk({ ui, ask, askConfirm, kind, check, folders, title, message, confirmLabel, danger }) {
  const g = runGuards(kind, check.folders)
  if (g.warn.length === 0 && g.typed.length === 0 && !(g.password && check.password === 'app')) {
    if (!(await askConfirm({ title, message, confirmLabel, danger }))) return null
    return { folders, confirm: [], password: '' }
  }
  const got = await ask({ ui, kind, check, title, message, confirmLabel })
  if (!got) return null
  return { folders, confirm: got.confirm, password: got.password }
}
