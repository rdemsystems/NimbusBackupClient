// Salvanza web interface: the sign-in page.
(() => {
  const $ = (id) => document.getElementById(id)
  const when = (iso) => {
    const d = new Date(iso)
    return isNaN(d) ? '' : d.toLocaleString()
  }
  let idleMinutes = 30
  // passwordOnly: the web password, no account name (no account field).
  let passwordOnly = false
  const endedText = (n) => {
    switch (n.reason) {
      case 'force': return 'This session was closed at ' + when(n.at) + ' by a sign-in from ' + n.ip + ' (as ' + n.account + ').'
      case 'idle': return 'You were signed out at ' + when(n.at) + ' after ' + idleMinutes + ' minutes without activity.'
      case 'signout': return 'You signed out at ' + when(n.at) + '.'
      case 'stopped': return 'The web interface stopped at ' + when(n.at) + '.'
      default: return ''
    }
  }
  // The answer's error, and under it its warning (what one more incorrect
  // password will do, or that the account is now locked).
  const say = (text, warning) => {
    $('msg').textContent = text || ''
    $('warning').textContent = warning || ''
    $('warning').hidden = !warning
  }

  fetch('/web/session', { credentials: 'same-origin' }).then((r) => r.json()).then((st) => {
    if (st.signedIn) {
      location.replace('/')
      return
    }
    idleMinutes = st.idleMinutes || idleMinutes
    if (st.title) {
      $('title').textContent = 'Sign in to ' + st.title
      document.title = st.title
    }
    if (st.mode === 'password') {
      passwordOnly = true
      $('account-row').hidden = true
      $('intro').textContent = 'Sign in with the web password.'
    }
    if (st.closed) {
      const t = endedText(st.closed)
      if (t) {
        $('notice').textContent = t
        $('notice').hidden = false
      }
    }
    ;(st.mode === 'password' ? $('password') : $('account')).focus()
  }).catch(() => say('The service cannot be reached.'))

  const buttons = ['go', 'force']
  // Shows one of the page's steps: the sign-in form or the open session
  // question.
  const step = (id) => {
    for (const s of ['signin', 'conflict']) $(s).hidden = s !== id
  }

  const signIn = (password, force) => {
    say('')
    for (const b of buttons) $(b).disabled = true
    return fetch('/web/login', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-Requested-With': 'salvanza' },
      body: JSON.stringify({ account: $('account').value.trim(), password, force }),
    }).then(async (r) => {
      // A JSON answer, or a plain one (an address refused or blocked).
      const text = await r.text().catch(() => '')
      let j = {}
      try { j = JSON.parse(text) } catch { j = { error: text.replace(/^403 Forbidden\s*/, '').trim() } }
      if (r.ok) {
        location.replace('/')
        return
      }
      if (r.status === 409 && j.open) {
        step('conflict')
        $('conflict-text').textContent = 'A session is already open from ' + j.open.ip + ' (signed in ' + when(j.open.since) + ' as ' + j.open.account + '). Close it and continue?'
        $('password2').value = ''
        $('password2').focus()
        return
      }
      step('signin')
      say(j.error || ('Sign-in failed (HTTP ' + r.status + ').'), j.warning)
      if (j.field === 'account' || j.field === 'password') {
        $(j.field).setAttribute('aria-invalid', 'true')
        $(j.field).focus()
      }
    }).catch(() => say('The service cannot be reached.')).finally(() => {
      for (const b of buttons) $(b).disabled = false
    })
  }

  // An empty field is outlined and named, and nothing is sent: it is not an
  // incorrect password and counts nowhere.
  const missing = (id, text) => {
    say(text)
    $(id).setAttribute('aria-invalid', 'true')
    $(id).focus()
  }
  for (const id of ['account', 'password']) {
    $(id).addEventListener('input', () => $(id).removeAttribute('aria-invalid'))
  }

  $('signin').addEventListener('submit', (e) => {
    e.preventDefault()
    if (!passwordOnly && !$('account').value.trim()) {
      missing('account', 'The account name is empty. Enter an account name.')
      return
    }
    if (!$('password').value) {
      missing('password', 'The password is empty. Enter a password.')
      return
    }
    const pw = $('password').value
    $('password').value = ''
    signIn(pw, false)
  })
  $('force').addEventListener('click', () => {
    const pw = $('password2').value
    $('password2').value = ''
    if (!pw) {
      say('Type the password again to continue.')
      return
    }
    signIn(pw, true)
  })
  $('password2').addEventListener('keydown', (e) => {
    if (e.key === 'Enter') $('force').click()
  })
  $('cancel').addEventListener('click', () => {
    step('signin')
    say('')
  })
})()
