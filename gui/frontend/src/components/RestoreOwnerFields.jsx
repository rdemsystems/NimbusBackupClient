import { useEffect, useState } from 'react'

// Restore as a chosen owner, or with some recorded uids and gids changed
// (GAP-1 of the restore matrix): for a restore onto a computer where the same
// people have other numbers. Shown only where it does anything, a restore
// run as root on Unix (RestoreOwnerMapAvailable). The official client has no
// such option. The values are sent with sendRestoreOwnerMap just before the
// restore starts; the Go side checks them and uses them for that restore only.

const values = { owner: '', uids: '', gids: '' }

// sendRestoreOwnerMap hands the fields to the next restore. It throws with
// the reason when a name or number is not understood.
export async function sendRestoreOwnerMap() {
  const app = window.go?.main?.App
  if (!app?.SetRestoreOwnerMap) return
  await app.SetRestoreOwnerMap(values.owner, values.uids, values.gids)
}

export default function RestoreOwnerFields({ tl }) {
  const [shown, setShown] = useState(false)
  const [v, setV] = useState({ ...values })
  useEffect(() => {
    const app = window.go?.main?.App
    if (app?.RestoreOwnerMapAvailable) {
      app.RestoreOwnerMapAvailable().then(setShown).catch(() => setShown(false))
    }
  }, [])
  if (!shown) return null
  const set = (k) => (e) => {
    values[k] = e.target.value
    setV({ ...values })
  }
  const field = (k, label, placeholder, hint) => (
    <label key={k} style={{display: 'flex', flexDirection: 'column', gap: '4px', minWidth: '180px'}} title={hint}>
      <span>{label}</span>
      <input type="text" value={v[k]} placeholder={placeholder} onChange={set(k)} spellCheck={false} />
    </label>
  )
  return (
    <div style={{marginBottom: '12px'}}>
      <h4 style={{margin: '0 0 6px'}}>{tl('restoreOwnersTitle', 'Owners')}</h4>
      <p style={{margin: '0 0 8px', opacity: 0.8}}>
        {tl('restoreOwnersHint', 'Leave empty to restore the owners the backup recorded. Use these when the same people have other user or group numbers on this computer.')}
      </p>
      <div style={{display: 'flex', flexWrap: 'wrap', gap: '12px'}}>
        {field('owner', tl('restoreOwnerAll', 'Owner of every file'), 'user:group',
          tl('restoreOwnerAllHint', 'Give every restored file this owner and group: user, user:group or :group, names or numbers on this computer.'))}
        {field('uids', tl('restoreMapUIDs', 'Restore uids as'), '1000:1512',
          tl('restoreMapUIDsHint', 'FROM:TO, several separated by commas: files recorded as uid FROM get TO (a number or a user name here). Others stay as recorded.'))}
        {field('gids', tl('restoreMapGIDs', 'Restore gids as'), '1000:1512',
          tl('restoreMapGIDsHint', 'FROM:TO, several separated by commas: files recorded as gid FROM get TO (a number or a group name here). Others stay as recorded.'))}
      </div>
    </div>
  )
}
