// What the account signed in to the web page may do. From the web page only
// an administrator changes files on this computer (restore, undelete, roll
// back, undo, deleting kept versions, New folder) or anything else (settings,
// Backup Sets, servers, keys, stopping a run): for anyone else those buttons
// are greyed out with these reasons, and the service refuses the calls too
// (gui/actor.go mayChange, the dispatcher's gate in gui/web_service.go). In
// the app both are "".
const web = typeof window !== 'undefined' ? window.__SALVANZA_WEB__ : undefined
const notAdmin = !!(web && web.admin === false)

export const WEB_NEEDS_ADMIN = notAdmin
  ? 'Restoring from the web page needs an administrator sign-in.'
  : ''

export const WEB_ADMIN_SIGN_IN = notAdmin
  ? 'This needs an administrator sign-in.'
  : ''
