// Salvanza web interface: stands in for the desktop app's Wails runtime, so
// the app's own screens run in a browser unchanged. Loaded before the app's
// script. window.go.main.App.X(...) posts to /web/call/X; the runtime's
// EventsOn reads the service's event stream (/web/events).
(() => {
  const meta = document.querySelector('meta[name="salvanza-web"]')
  if (!meta) return
  const cfg = JSON.parse(atob(meta.content))
  const allowed = new Set(cfg.methods || [])
  const csrf = cfg.csrf
  // admin: the account may change files on this computer from the page; the
  // app greys out those buttons otherwise (webAccess.js), and the service
  // refuses them in any case.
  window.__SALVANZA_WEB__ = { account: cfg.account, admin: cfg.admin === true, ip: cfg.ip, since: cfg.since }

  const post = (path, body, extra) => fetch(path, {
    method: 'POST',
    credentials: 'same-origin',
    headers: Object.assign({ 'Content-Type': 'application/json', 'X-Requested-With': 'salvanza', 'X-Salvanza-CSRF': csrf }, extra || {}),
    body: JSON.stringify(body),
  })

  // The password typed again goes with that one call only, base64 (UTF-8)
  // in a header, and is not kept.
  const b64 = (s) => {
    let bin = ''
    for (const b of new TextEncoder().encode(s)) bin += String.fromCharCode(b)
    return btoa(bin)
  }

  let ended = false
  const call = async (method, args) => {
    let extra
    for (;;) {
      let r
      try {
        r = await post('/web/call/' + encodeURIComponent(method), args, extra)
      } catch {
        return Promise.reject('The service cannot be reached')
      }
      let j
      try { j = await r.json() } catch { j = { error: 'The service gave no answer (HTTP ' + r.status + ')' } }
      if (r.status === 401 && j.login) {
        showEnded(j.closed)
        return new Promise(() => {})
      }
      if (j && j.confirm) {
        // A change that needs the password again: a Backup Set's commands,
        // or (why says which) a restore that can replace files, a roll back.
        const pw = await askPassword(j.error, j.why)
        if (pw === null) return Promise.reject(j.why ? 'Not done: this needs your password.' : 'Not saved: the change needs your password.')
        extra = { 'X-Salvanza-Confirm': b64(pw) }
        continue
      }
      if (j && 'error' in j) return Promise.reject(j.error)
      return j.result
    }
  }

  // Only the methods on the service's allow list exist: the app already
  // hides what a missing binding offers (open a folder, the tray, Restart as
  // administrator, the service controls).
  window.go = {
    main: {
      App: new Proxy({}, {
        get: (_, m) => (typeof m === 'string' && allowed.has(m)) ? (...args) => call(m, args) : undefined,
        has: (_, m) => allowed.has(m),
      }),
    },
  }

  const listeners = {}
  const off1 = (name, l) => {
    const list = listeners[name]
    if (!list) return
    const i = list.indexOf(l)
    if (i >= 0) list.splice(i, 1)
  }
  const on = (name, cb, max) => {
    const l = { cb, max: max || -1 }
    ;(listeners[name] = listeners[name] || []).push(l)
    return () => off1(name, l)
  }
  const dispatch = (name, data) => {
    for (const l of (listeners[name] || []).slice()) {
      try { l.cb(...data) } catch (e) { console.error(e) }
      if (l.max > 0 && --l.max === 0) off1(name, l)
    }
  }
  const noop = () => {}
  const runtime = {
    EventsOn: (name, cb) => on(name, cb),
    EventsOnce: (name, cb) => on(name, cb, 1),
    EventsOnMultiple: (name, cb, max) => on(name, cb, max),
    EventsOff: (name, ...more) => { for (const n of [name, ...more]) delete listeners[n] },
    EventsOffAll: () => { for (const n of Object.keys(listeners)) delete listeners[n] },
    EventsEmit: (name, ...data) => dispatch(name, data),
    BrowserOpenURL: (u) => {
      try {
        const x = new URL(u, location.href)
        if (x.protocol === 'https:' || x.protocol === 'http:') window.open(x.href, '_blank', 'noopener,noreferrer')
      } catch { /* not a link */ }
    },
    Environment: () => Promise.resolve({ buildType: 'production', platform: 'web', arch: '' }),
    WindowSetTitle: (t) => { document.title = t },
    ClipboardSetText: (t) => navigator.clipboard ? navigator.clipboard.writeText(t).then(() => true, () => false) : Promise.resolve(false),
  }
  window.runtime = new Proxy(runtime, { get: (o, k) => (k in o ? o[k] : noop) })

  const es = new EventSource('/web/events')
  es.onmessage = (e) => {
    let m
    try { m = JSON.parse(e.data) } catch { return }
    if (m.name === 'web:closed') {
      es.close()
      showEnded(m.data && m.data[0])
      return
    }
    dispatch(m.name, m.data || [])
  }
  es.onerror = () => {
    if (es.readyState === EventSource.CLOSED && !ended) {
      fetch('/web/session', { credentials: 'same-origin' }).then((r) => r.json()).then((st) => {
        if (!st.signedIn) showEnded(st.closed)
      }).catch(noop)
    }
  }

  // Activity: the idle timeout counts from the last time the person used the
  // page, not the page's own background calls.
  let lastSent = 0
  const active = () => {
    const now = Date.now()
    if (ended || now - lastSent < 60000) return
    lastSent = now
    post('/web/activity', {}).catch(noop)
  }
  for (const ev of ['pointerdown', 'keydown', 'wheel', 'touchstart']) {
    window.addEventListener(ev, active, { passive: true, capture: true })
  }

  const when = (iso) => {
    const d = new Date(iso)
    return isNaN(d) ? '' : d.toLocaleString()
  }
  const endedText = (n) => {
    if (!n) return 'Your session has ended.'
    switch (n.reason) {
      case 'force': return 'This session was closed at ' + when(n.at) + ' by a sign-in from ' + n.ip + ' (as ' + n.account + ').'
      case 'idle': return 'You were signed out at ' + when(n.at) + ' after ' + (cfg.idleMinutes || 30) + ' minutes without activity.'
      case 'signout': return 'You signed out at ' + when(n.at) + '.'
      case 'stopped': return 'The web interface stopped at ' + when(n.at) + ' (the service stopped, or its web settings changed).'
      default: return 'Your session has ended.'
    }
  }
  const el = (tag, cls, text) => {
    const e = document.createElement(tag)
    if (cls) e.className = cls
    if (text) e.textContent = text
    return e
  }
  // askPassword shows a small box asking for the signed in account's
  // password; it resolves to the password, or null when cancelled. why is
  // the service's own word on what it is for (none: a Backup Set's commands).
  function askPassword (message, why) {
    return new Promise((resolve) => {
      const cover = el('div', 'salvanza-web-cover')
      const box = el('form', 'salvanza-web-box')
      box.setAttribute('role', 'dialog')
      box.setAttribute('aria-modal', 'true')
      box.appendChild(el('h2', '', 'Password needed'))
      box.appendChild(el('p', 'salvanza-web-confirm-msg', message || 'Type your password again to make this change.'))
      box.appendChild(el('p', '', why
        ? why + ' It runs with the service\'s own rights (Local System or root), so it needs the password of ' + cfg.account + '.'
        : 'Commands run before and after a backup run with the service\'s own rights (Local System or root), so changing them needs the password of ' + cfg.account + '.'))
      const input = el('input', 'salvanza-web-input')
      input.type = 'password'
      input.autocomplete = 'current-password'
      input.setAttribute('aria-label', 'Password')
      box.appendChild(input)
      const row = el('div', 'salvanza-web-row')
      const ok = el('button', 'salvanza-web-btn', why ? 'Continue' : 'Save')
      ok.type = 'submit'
      const cancel = el('button', 'salvanza-web-link', 'Cancel')
      cancel.type = 'button'
      row.appendChild(ok)
      row.appendChild(cancel)
      box.appendChild(row)
      cover.appendChild(box)
      const done = (v) => {
        input.value = ''
        cover.remove()
        resolve(v)
      }
      box.addEventListener('submit', (e) => {
        e.preventDefault()
        if (input.value) done(input.value)
      })
      cancel.addEventListener('click', () => done(null))
      cover.addEventListener('keydown', (e) => { if (e.key === 'Escape') done(null) })
      document.body.appendChild(cover)
      input.focus()
    })
  }

  function showEnded (note) {
    if (ended) return
    ended = true
    es.close()
    const show = () => {
      const cover = el('div', 'salvanza-web-cover')
      const box = el('div', 'salvanza-web-box')
      box.appendChild(el('h2', '', 'Session ended'))
      box.appendChild(el('p', 'salvanza-web-ended', endedText(note)))
      box.appendChild(el('p', '', 'Backups and restores that were running carry on in the service.'))
      const again = el('button', 'salvanza-web-btn', 'Sign in again')
      again.addEventListener('click', () => { location.href = '/web/login' })
      box.appendChild(again)
      cover.appendChild(box)
      document.body.appendChild(cover)
    }
    if (document.body) show()
    else document.addEventListener('DOMContentLoaded', show)
  }

  document.addEventListener('DOMContentLoaded', () => {
    const bar = el('div', 'salvanza-web-bar')
    bar.appendChild(el('span', '', 'Signed in as ' + cfg.account + ' from ' + cfg.ip))
    const out = el('button', 'salvanza-web-link', 'Sign out')
    out.addEventListener('click', () => {
      ended = true
      es.close()
      post('/web/logout', {}).finally(() => { location.href = '/web/login' })
    })
    bar.appendChild(out)
    document.body.appendChild(bar)
    active()
  })
})()
