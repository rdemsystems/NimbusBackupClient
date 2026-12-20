import { useEffect, useRef, useState } from 'react'
import { useTranslation } from '../i18n/i18nContext'
import Icon from './Icon'
import { WEB_NEEDS_ADMIN } from '../webAccess'

// The web page's folder browser: what the app's system folder dialog is in
// the window, for the computer the service runs on. Mount <FolderPickerHost />
// once; anywhere else call
//
//   const dir = await pickFolder({ title, start })   // the folder, or null
//
// It lists the places (drives, or / with the mounted disks and shares), the
// folders in the one open, goes up, opens a path typed in, and makes a new
// folder (CreateFolder, written to the access log). Keyboard: the arrow keys
// move in the list, Enter opens the folder marked, Backspace goes up, Escape
// cancels; Tab stays inside the box.
//
// Network shares (Windows): the service uses a share only with its server's
// saved network share login. A place whose server has none (the account's
// own mapped drive, say), or a share path refused for want of one, opens a
// small form to save a login there and then (SetShareLogin, which asks the
// password again and tries the login on that share before saving it).

let open = null

// sentence is an error from the service as a sentence: its first letter in
// capitals (Go's errors start in lower case).
const sentence = (err) => {
  const s = String(err || '')
  return s.charAt(0).toUpperCase() + s.slice(1)
}

// needLoginServer is the server named by the service's refusal of a share
// whose server has no saved login, or ''.
export function needLoginServer(err) {
  const m = /no network share login is saved for \\\\([^\s:\\/]+)/.exec(String(err || ''))
  return m ? m[1] : ''
}

export function pickFolder(opts = {}) {
  return new Promise((resolve) => {
    if (!open) { resolve(null); return }
    open({ ...opts, resolve })
  })
}

// parentOf is the folder above path, or '' at a drive's or the system's root
// (the places are shown there).
export function parentOf(path) {
  if (!path) return ''
  const win = /^[A-Za-z]:[\\/]?$/.test(path) || path.includes('\\')
  const sep = win ? '\\' : '/'
  let p = path
  while (p.length > 1 && (p.endsWith('/') || p.endsWith('\\')) && !/^[A-Za-z]:[\\/]$/.test(p)) p = p.slice(0, -1)
  if (p === '/' || /^[A-Za-z]:[\\/]?$/.test(p)) return ''
  if (/^\\\\[^\\]+\\[^\\]+$/.test(p)) return '' // \\server\share
  const i = Math.max(p.lastIndexOf('/'), p.lastIndexOf('\\'))
  if (i < 0) return ''
  if (i === 0) return '/'
  const up = p.slice(0, i)
  if (/^[A-Za-z]:$/.test(up)) return up + sep
  return up
}

export default function FolderPickerHost() {
  const { t } = useTranslation()
  const tl = (key, fallback) => { const v = t(key); return v && v !== key ? v : fallback }
  const [req, setReq] = useState(null)
  const [path, setPath] = useState('') // '' shows the places
  const [typed, setTyped] = useState('')
  const [items, setItems] = useState([])
  const [mark, setMark] = useState(-1) // the highlighted row, -1 for none
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [naming, setNaming] = useState(false)
  const [newName, setNewName] = useState('')
  const [notes, setNotes] = useState([]) // remarks on the places that cannot be used
  const [login, setLogin] = useState(null) // { server, path, user, pass } while saving a share login
  const boxRef = useRef(null)
  const listRef = useRef(null)
  const returnFocus = useRef(null)
  const loadGen = useRef(0)

  useEffect(() => {
    open = (r) => {
      returnFocus.current = document.activeElement
      setReq(r)
      setError('')
      setNaming(false)
      setNewName('')
      setLogin(null)
      go(r.start || '', undefined, true)
    }
    return () => { open = null }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const app = () => window.go?.main?.App || {}

  // go opens dir ('' for the places). When it cannot be opened, the folder
  // above it is tried, so a start folder that is gone still opens near it.
  const go = async (dir, selectName, fallBack) => {
    const gen = ++loadGen.current
    setBusy(true)
    setError('')
    try {
      let list
      if (dir === '') {
        list = app().ListFolderPlaces ? await app().ListFolderPlaces() : await app().ListDirectory('')
      } else {
        // Folders, and the notes (a long folder shown in part).
        list = (await app().ListDirectory(dir)).filter((e) => e.is_dir || (!e.path && e.note))
      }
      if (gen !== loadGen.current) return
      setPath(dir)
      setTyped(dir)
      setLogin(null)
      setNotes((list || []).filter((e) => !e.path && e.note).map((e) => e.note))
      list = (list || []).filter((e) => e.path)
      setItems(list)
      // Nothing is highlighted in a folder just opened, so Choose takes the
      // folder itself; going up highlights the folder come from, and a new
      // folder is highlighted once made.
      const i = selectName ? (list || []).findIndex((e) => e.name === selectName) : -1
      setMark(i)
    } catch (err) {
      if (gen !== loadGen.current) return
      const server = needLoginServer(err)
      if (server && dir !== '') {
        // A share whose server has no saved login: offer to save one.
        setError(sentence(err))
        setTyped(dir)
        setLogin({ server, path: dir, user: '', pass: '' })
        return
      }
      if (fallBack && dir !== '') {
        go(parentOf(dir), undefined, true)
        return
      }
      setError(sentence(err))
      setTyped(dir)
    } finally {
      if (gen === loadGen.current) setBusy(false)
    }
  }

  useEffect(() => {
    // Keep the marked row in view.
    const row = listRef.current?.querySelector(`[data-row="${mark}"]`)
    if (row && row.scrollIntoView) row.scrollIntoView({ block: 'nearest' })
  }, [mark, items])

  useEffect(() => {
    if (req && listRef.current && !naming) listRef.current.focus()
  }, [req, naming])

  const close = (value) => {
    if (!req) return
    req.resolve(value)
    setReq(null)
    const el = returnFocus.current
    returnFocus.current = null
    setTimeout(() => { if (el && document.contains(el)) el.focus() }, 0)
  }

  const goUp = () => {
    if (path === '') return
    const parts = path.replace(/[\\/]+$/, '').split(/[\\/]/)
    go(parentOf(path), parts[parts.length - 1])
  }

  const makeFolder = async () => {
    const name = newName.trim()
    if (!name || !path) return
    setBusy(true)
    setError('')
    try {
      const made = await app().CreateFolder(path, name)
      setNaming(false)
      setNewName('')
      await go(path, made?.name || name)
    } catch (err) {
      setError(sentence(err))
      setBusy(false)
    }
  }

  // open is go for a row: a share whose server has no saved login asks for
  // one first.
  const openRow = (e) => {
    if (e.need_login) {
      setError('')
      setLogin({ server: e.need_login, path: e.path, user: '', pass: '' })
      return
    }
    go(e.path)
  }

  // saveLogin saves the network share login typed (the service tries it on
  // the share first, after the password typed again), then opens the share.
  const saveLogin = async () => {
    if (!login || !login.user.trim() || !login.pass) return
    setBusy(true)
    setError('')
    try {
      await app().SetShareLogin(login.server, login.user.trim(), login.pass, login.path)
      const to = login.path
      setLogin(null)
      await go(to)
    } catch (err) {
      setError(sentence(err))
      setBusy(false)
    }
  }

  // Picking in the list drops a path typed but not opened (one that could
  // not be opened, say), so Choose takes the list's folder again.
  const dropTyped = () => {
    if (typed.trim() !== path) { setTyped(path); setError('') }
  }

  const onListKey = (e) => {
    if (busy) return
    if (items.length === 0 && e.key !== 'Backspace' && e.key !== 'ArrowLeft') return
    if (['ArrowDown', 'ArrowUp', 'Home', 'End', 'PageDown', 'PageUp', ' '].includes(e.key)) dropTyped()
    if (e.key === 'ArrowDown') { e.preventDefault(); setMark((m) => Math.min(items.length - 1, m + 1)) }
    else if (e.key === 'ArrowUp') { e.preventDefault(); setMark((m) => Math.max(0, m - 1)) }
    else if (e.key === 'Home') { e.preventDefault(); setMark(0) }
    else if (e.key === 'End') { e.preventDefault(); setMark(Math.max(0, items.length - 1)) }
    else if (e.key === 'PageDown') { e.preventDefault(); setMark((m) => Math.min(items.length - 1, m + 10)) }
    else if (e.key === 'PageUp') { e.preventDefault(); setMark((m) => Math.max(0, m - 10)) }
    else if (e.key === ' ' && mark >= 0) { e.preventDefault(); setMark(-1) } // Space: back to the open folder itself
    else if (e.key === 'Enter' || e.key === 'ArrowRight') { e.preventDefault(); if (items[mark]) openRow(items[mark]) }
    else if (e.key === 'Backspace' || e.key === 'ArrowLeft') { e.preventDefault(); goUp() }
  }

  const onBoxKey = (e) => {
    if (e.key === 'Escape') {
      e.preventDefault()
      if (naming) { setNaming(false); setNewName(''); return }
      if (login) { setLogin(null); return }
      close(null)
      return
    }
    if (e.key !== 'Tab') return
    const all = [...boxRef.current.querySelectorAll('button:not([disabled]), input, [tabindex="0"]')]
    if (all.length === 0) return
    const i = all.indexOf(document.activeElement)
    const next = e.shiftKey ? (i <= 0 ? all.length - 1 : i - 1) : (i === all.length - 1 ? 0 : i + 1)
    e.preventDefault()
    all[next].focus()
  }

  if (!req) return null

  const title = req.title || tl('fpTitle', 'Choose a folder')
  const where = path === '' ? tl('fpPlaces', 'Drives and mounted folders') : path
  // What Choose returns: the highlighted folder, or else the one open. Not
  // while the path box holds a path not opened yet (it may not exist; Choose
  // would return the folder still open).
  const target = mark >= 0 && items[mark] ? items[mark].path : path
  const typedPending = typed.trim() !== path
  // A share whose server has no saved login cannot be chosen until one is.
  const markNeedsLogin = mark >= 0 && items[mark] && items[mark].need_login
  const canChoose = target !== '' && !busy && !typedPending && !markNeedsLogin && !login

  return (
    <div
      style={{
        position: 'fixed', inset: 0, background: 'var(--bg-000000-a50, rgba(0,0,0,0.5))',
        // Held near the top, so the box does not jump as a message comes and goes.
        display: 'flex', alignItems: 'flex-start', justifyContent: 'center', zIndex: 1250, padding: '8vh 16px 16px',
      }}
      onMouseDown={(e) => { if (e.target === e.currentTarget) close(null) }}
      onKeyDown={onBoxKey}
    >
      <div
        ref={boxRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby="folder-picker-title"
        style={{
          maxWidth: '640px', width: '100%', background: 'var(--bg-ffffff, #fff)', borderRadius: '8px',
          overflow: 'hidden', boxShadow: '0 12px 44px var(--sh-000000-a35, rgba(0,0,0,.35))',
          display: 'flex', flexDirection: 'column', maxHeight: '86vh',
        }}
      >
        <div
          id="folder-picker-title"
          style={{
            background: 'var(--accent)', color: 'var(--fg-ffffff, #fff)', padding: '12px 18px',
            fontSize: '16px', fontWeight: 600, display: 'flex', alignItems: 'center', gap: '10px',
          }}
        >
          <Icon name="folder" size="20px" />
          <span>{title}</span>
        </div>
        <div style={{ padding: '14px 18px 0', display: 'flex', gap: '8px', alignItems: 'center', flexWrap: 'wrap' }}>
          <button className="btn btn-secondary" style={{ margin: 0 }} onClick={() => go('')} disabled={busy || path === ''}>
            {tl('fpPlacesBtn', 'Places')}
          </button>
          <button className="btn btn-secondary" style={{ margin: 0 }} onClick={goUp} disabled={busy || path === ''} aria-label={tl('fpUp', 'Up one folder')}>
            {tl('fpUpBtn', 'Up')}
          </button>
          <form style={{ display: 'flex', gap: '6px', flex: '1 1 240px', margin: 0 }} onSubmit={(e) => { e.preventDefault(); go(typed.trim()) }}>
            <input
              type="text"
              value={typed}
              onChange={(e) => setTyped(e.target.value)}
              aria-label={tl('fpPathLabel', 'Folder path')}
              placeholder={tl('fpPathPlaceholder', 'Type a folder path and press Enter')}
              spellCheck={false}
              style={{ flex: 1, minWidth: 0 }}
            />
            <button type="submit" className="btn btn-secondary" style={{ margin: 0 }} disabled={busy}>
              {tl('fpGo', 'Open')}
            </button>
          </form>
        </div>
        <div style={{ padding: '8px 18px 0', fontSize: '13px', color: 'var(--fg-64748b, #64748b)', overflowWrap: 'anywhere' }} aria-live="polite">
          {busy ? tl('fpLoading', 'Loading...') : where}
        </div>
        {notes.length > 0 && path === '' && (
          <div data-testid="fp-notes" style={{ margin: '8px 18px 0', padding: '8px 10px', borderRadius: '6px', background: 'var(--bg-fffbeb, #fffbeb)', color: 'var(--fg-92400e, #92400e)', fontSize: '13px', overflowWrap: 'anywhere' }}>
            {notes.map((n) => <div key={n}>{n}</div>)}
          </div>
        )}
        {error && (
          <div role="alert" style={{ margin: '8px 18px 0', padding: '8px 10px', borderRadius: '6px', background: 'var(--bg-fff5f5, #fff5f5)', color: 'var(--fg-c53030, #c53030)', fontSize: '13px', overflowWrap: 'anywhere' }}>
            {error}
          </div>
        )}
        <div
          ref={listRef}
          role="listbox"
          tabIndex={0}
          aria-label={where}
          aria-activedescendant={mark >= 0 && items[mark] ? `fp-row-${mark}` : undefined}
          onKeyDown={onListKey}
          style={{
            margin: '10px 18px 0', border: '1px solid var(--bd-e2e8f0, #e2e8f0)', borderRadius: '6px',
            minHeight: '220px', maxHeight: '44vh', overflowY: 'auto', outlineOffset: '2px',
          }}
        >
          {items.length === 0 && !busy && (
            <div style={{ padding: '12px', color: 'var(--fg-64748b, #64748b)', fontSize: '14px' }}>
              {tl('fpEmpty', 'No folders here.')}
            </div>
          )}
          {items.map((e, i) => (
            <div
              key={e.path}
              id={`fp-row-${i}`}
              data-row={i}
              role="option"
              aria-selected={i === mark}
              onClick={() => { dropTyped(); setMark(i) }}
              onDoubleClick={() => openRow(e)}
              style={{
                padding: '6px 10px', cursor: 'pointer', display: 'flex', alignItems: 'center', gap: '8px', fontSize: '14px',
                background: i === mark ? 'var(--bg-ebf4ff, #ebf4ff)' : 'transparent',
              }}
            >
              <Icon name="folder" size="16px" />
              <span style={{ overflowWrap: 'anywhere' }}>{path === '' && !e.name.includes(' (') ? e.path : e.name}</span>
              {e.need_login && (
                <span style={{ fontSize: '12px', color: 'var(--fg-64748b, #64748b)' }}>{tl('fpNeedsLogin', 'needs a network share login')}</span>
              )}
            </div>
          ))}
        </div>
        <div style={{ padding: '8px 18px 0', fontSize: '12px', color: 'var(--fg-64748b, #64748b)' }}>
          {tl('fpKeysHint', 'Enter or a double click opens a folder; Backspace goes up.')}
        </div>
        <div style={{ padding: '6px 18px 0', fontSize: '13px', overflowWrap: 'anywhere' }} aria-live="polite" data-testid="fp-target">
          {typedPending
            ? tl('fpOpenTypedFirst', 'Open the path typed first (Enter or Open), or pick a folder in the list.')
            : target
              ? <>{tl('fpTarget', 'Folder to use:')} <span style={{ fontFamily: 'var(--mono, monospace)' }}>{target}</span></>
              : null}
        </div>
        {login && (
          <form
            data-testid="fp-login"
            style={{ display: 'flex', flexDirection: 'column', gap: '8px', margin: '10px 18px 0', padding: '10px', border: '1px solid var(--bd-e2e8f0, #e2e8f0)', borderRadius: '6px' }}
            onSubmit={(ev) => { ev.preventDefault(); saveLogin() }}
          >
            <div style={{ fontSize: '13px', overflowWrap: 'anywhere' }}>
              {tl('fpLoginIntro', 'No network share login is saved for this server. The service uses a share only with its server\'s saved login: save one to use it. It is tried on the share before it is saved.')}
              {' '}<span style={{ fontFamily: 'var(--mono, monospace)' }}>{'\\\\' + login.server}</span>
            </div>
            <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap' }}>
              <input
                type="text"
                autoFocus
                value={login.user}
                onChange={(ev) => setLogin({ ...login, user: ev.target.value })}
                aria-label={tl('fpLoginUser', 'User name on the server')}
                placeholder={tl('fpLoginUser', 'User name on the server')}
                autoComplete="off"
                spellCheck={false}
                style={{ flex: '1 1 160px', minWidth: 0 }}
              />
              <input
                type="password"
                value={login.pass}
                onChange={(ev) => setLogin({ ...login, pass: ev.target.value })}
                aria-label={tl('fpLoginPassword', 'Its password')}
                placeholder={tl('fpLoginPassword', 'Its password')}
                autoComplete="new-password"
                style={{ flex: '1 1 160px', minWidth: 0 }}
              />
            </div>
            <div style={{ display: 'flex', gap: '8px' }}>
              <button type="submit" className="btn" style={{ margin: 0 }} disabled={busy || !login.user.trim() || !login.pass || !app().SetShareLogin || !!WEB_NEEDS_ADMIN} title={WEB_NEEDS_ADMIN || undefined}>
                {tl('fpLoginSave', 'Save the login and open the share')}
              </button>
              <button type="button" className="btn btn-secondary" style={{ margin: 0 }} onClick={() => setLogin(null)}>
                {tl('cancel', 'Cancel')}
              </button>
            </div>
          </form>
        )}
        {naming ? (
          <form
            style={{ display: 'flex', gap: '8px', padding: '10px 18px 0', flexWrap: 'wrap' }}
            onSubmit={(e) => { e.preventDefault(); makeFolder() }}
          >
            <input
              type="text"
              autoFocus
              value={newName}
              onChange={(e) => setNewName(e.target.value)}
              aria-label={tl('fpNewName', 'Name of the new folder')}
              placeholder={tl('fpNewName', 'Name of the new folder')}
              maxLength={255}
              spellCheck={false}
              style={{ flex: '1 1 200px', minWidth: 0 }}
            />
            <button type="submit" className="btn" style={{ margin: 0 }} disabled={busy || !newName.trim()}>
              {tl('fpMake', 'Make folder')}
            </button>
            <button type="button" className="btn btn-secondary" style={{ margin: 0 }} onClick={() => { setNaming(false); setNewName('') }}>
              {tl('cancel', 'Cancel')}
            </button>
          </form>
        ) : null}
        <div style={{ display: 'flex', justifyContent: 'space-between', gap: '10px', padding: '14px 18px 18px', flexWrap: 'wrap' }}>
          <button
            className="btn btn-secondary"
            style={{ margin: 0 }}
            onClick={() => { setNaming(true); setError('') }}
            disabled={busy || path === '' || naming || !app().CreateFolder || !!WEB_NEEDS_ADMIN}
            title={WEB_NEEDS_ADMIN || undefined}
          >
            {tl('fpNewFolder', 'New folder')}
          </button>
          <div style={{ display: 'flex', gap: '10px' }}>
            <button className="btn btn-secondary" style={{ margin: 0 }} onClick={() => close(null)}>
              {tl('cancel', 'Cancel')}
            </button>
            <button className="btn" style={{ margin: 0 }} onClick={() => close(target)} disabled={!canChoose}>
              {tl('fpChoose', 'Choose this folder')}
            </button>
          </div>
        </div>
      </div>
    </div>
  )
}
