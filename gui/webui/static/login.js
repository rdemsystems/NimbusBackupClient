// Salvanza web interface: the sign-in page.
(() => {
  const $ = (id) => document.getElementById(id)
  const when = (iso) => {
    const d = new Date(iso)
    return isNaN(d) ? '' : d.toLocaleString()
  }
  let idleMinutes = 30
  const endedText = (n) => {
    switch (n.reason) {
      case 'force': return 'This session was closed at ' + when(n.at) + ' by a sign-in from ' + n.ip + ' (as ' + n.account + ').'
      case 'idle': return 'You were signed out at ' + when(n.at) + ' after ' + idleMinutes + ' minutes without activity.'
      case 'signout': return 'You signed out at ' + when(n.at) + '.'
      case 'stopped': return 'The web interface stopped at ' + when(n.at) + '.'
      default: return ''
    }
  }
  const say = (text) => { $('msg').textContent = text || '' }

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

  const signIn = (password, force) => {
    say('')
    $('go').disabled = true
    $('force').disabled = true
    return fetch('/web/login', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-Requested-With': 'salvanza' },
      body: JSON.stringify({ account: $('account').value.trim(), password, force }),
    }).then(async (r) => {
      let j = {}
      try { j = await r.json() } catch { /* no body */ }
      if (r.ok) {
        location.replace('/')
        return
      }
      if (r.status === 409 && j.open) {
        $('signin').hidden = true
        $('conflict').hidden = false
        $('conflict-text').textContent = 'A session is already open from ' + j.open.ip + ' (signed in ' + when(j.open.since) + ' as ' + j.open.account + '). Close it and continue?'
        $('password2').value = ''
        $('password2').focus()
        return
      }
      say(j.error || ('Sign-in failed (HTTP ' + r.status + ').'))
    }).catch(() => say('The service cannot be reached.')).finally(() => {
      $('go').disabled = false
      $('force').disabled = false
    })
  }

  $('signin').addEventListener('submit', (e) => {
    e.preventDefault()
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
    $('conflict').hidden = true
    $('signin').hidden = false
    say('')
  })
})()
