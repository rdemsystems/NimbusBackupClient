// What the account signed in to the web page may do. From the web page only
// an administrator changes files on this computer (restore, undelete, roll
// back, undo, deleting kept versions, New folder): for anyone else those
// buttons are greyed out with this reason, and the service refuses the calls
// too (gui/actor.go mayChange). In the app it is always "".
const web = typeof window !== 'undefined' ? window.__SALVANZA_WEB__ : undefined

export const WEB_NEEDS_ADMIN = web && web.admin === false
  ? 'Restoring from the web page needs an administrator sign-in.'
  : ''
