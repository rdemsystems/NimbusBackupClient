// The rules behind the Manage page (ServerAdmin.jsx), kept apart so they can
// be tested on their own (node src/components/serverAdmin.test.mjs).

// ownsGroup: the login may act as the group's owner: it is the owner, or a
// user whose API token owns it (as PBS checks it).
export function ownsGroup(owner, login) {
  if (!owner || !login) return false
  return owner === login || (!login.includes('!') && owner.startsWith(login + '!'))
}

// Each why* returns '' when the login may do it, else a short reason the
// page shows on the greyed out control. rights is AdminRights from the app
// (known false: PBS did not say, so nothing is greyed out and the server
// decides). The tl argument translates with an English fallback.
const unknown = (rights) => !rights || !rights.known

export function whyNoForget(rights, owner, tl, isProtected) {
  if (isProtected) return tl('mgWhyProtected', 'This snapshot is protected: remove the protection first.')
  if (unknown(rights) || rights.modify || (rights.prune && ownsGroup(owner, rights.login))) return ''
  return rights.prune
    ? tl('mgWhyNotOwnerPrune', 'Only the owner of this group may remove its snapshots with this login (it has the Prune right, not Modify).')
    : tl('mgWhyNoPrune', 'This login has neither the Modify nor the Prune right here.')
}

export function whyNoEdit(rights, owner, tl) {
  if (unknown(rights) || rights.modify || (rights.backup && ownsGroup(owner, rights.login))) return ''
  return rights.backup
    ? tl('mgWhyNotOwnerEdit', 'Only the owner of this group may change it with this login (it has the Backup right, not Modify).')
    : tl('mgWhyNoEdit', 'This login has neither the Modify nor the Backup right here.')
}

export function whyNoUploadLog(rights, owner, tl) {
  if (unknown(rights) || (rights.backup && ownsGroup(owner, rights.login))) return ''
  return rights.backup
    ? tl('mgWhyNotOwnerLog', 'Only the owner of this group may attach a log to its snapshots.')
    : tl('mgWhyNoBackup', 'This login has no Backup right here.')
}

export function whyNoRead(rights, owner, tl) {
  if (unknown(rights) || rights.read || (rights.backup && ownsGroup(owner, rights.login))) return ''
  return tl('mgWhyNoRead', 'This login may not read this group\'s files (it needs the Read right, or Backup and owning the group).')
}

export function whyNoModify(rights, tl) {
  if (unknown(rights) || rights.modify) return ''
  return tl('mgWhyNoModify', 'This login has no Modify right here.')
}

export function whyNoParentModify(rights, tl) {
  if (unknown(rights) || rights.parentModify) return ''
  return tl('mgWhyNoParentModify', 'This login has no Modify right on the namespace above this one.')
}

// rightsNote is the note above the Manage page when the login may manage
// little or nothing in this namespace: '' with Modify (or rights unknown),
// else what it can and cannot do and which PBS role would let it manage.
export function rightsNote(rights, tl) {
  if (unknown(rights) || rights.modify) return ''
  if (rights.prune) {
    return tl('mgNoteOwnOnly', 'This login can prune and remove only the groups it owns here. To manage every group from the app, give it the DatastoreAdmin role on the backup server.')
  }
  if (rights.backup || rights.read || rights.audit) {
    return tl('mgNoteNoManage', 'This login can look at the backups here but cannot prune or remove them. To manage them from the app, give it more rights on the backup server: DatastorePowerUser for its own groups, or DatastoreAdmin for every group.')
  }
  return tl('mgNoteNoRights', 'This login has no rights on this datastore or namespace. To manage it from the app, give it a role on the backup server, such as DatastorePowerUser or DatastoreAdmin.')
}

// keepRulesEmpty: prune with no keep rule would remove every snapshot.
export function keepRulesEmpty(k) {
  return !k || !['Last', 'Hourly', 'Daily', 'Weekly', 'Monthly', 'Yearly'].some(n => Number(k[n]) > 0)
}

// keepRulesFrom turns the dialog's fields (strings) into the app's KeepRules,
// blank and anything not a whole number above 0 left out.
export function keepRulesFrom(fields) {
  const out = {}
  for (const n of ['Last', 'Hourly', 'Daily', 'Weekly', 'Monthly', 'Yearly']) {
    const v = parseInt(String(fields[n] ?? '').trim(), 10)
    out[n] = Number.isFinite(v) && v > 0 ? v : 0
  }
  return out
}

// pruneSummary counts a prune preview: what goes, what stays, and the
// protected snapshots that stay whatever the rules say.
export function pruneSummary(items) {
  const list = items || []
  const remove = list.filter(i => !i.keep)
  return { remove: remove.length, keep: list.length - remove.length, protectedKept: list.filter(i => i.protected).length, removed: remove }
}

// namespacesBelow lists ns and every namespace below it.
export function namespacesBelow(all, ns) {
  return (all || []).map(n => n.ns).filter(n => n !== '' && (n === ns || n.startsWith(ns + '/')))
}

// nsLabel names a namespace for a person: the root is "Root".
export function nsLabel(ns, tl) {
  return ns ? ns : tl('mgRootNs', 'Root (no namespace)')
}

// isBlob: a snapshot file that is saved as it is (the manifest, client.log, another blob).
export function isBlob(name) {
  return typeof name === 'string' && name.endsWith('.blob')
}

// snapshotLabel writes a snapshot as the official client does.
export function snapshotLabel(s) {
  const t = new Date(s['backup-time'] * 1000).toISOString().replace(/\.\d+Z$/, 'Z')
  return `${s['backup-type']}/${s['backup-id']}/${t}`
}

// taskTitle names a server task by its kind (worker_type) and what it worked on.
export function taskTitle(task, tl) {
  const kinds = {
    garbage_collection: tl('mgTaskGC', 'Garbage collection'),
    prune: tl('mgTaskPrune', 'Prune'),
    verify: tl('mgTaskVerify', 'Verify'),
    verificationjob: tl('mgTaskVerify', 'Verify'),
    backup: tl('mgTaskBackup', 'Backup'),
    reader: tl('mgTaskReader', 'Restore or read'),
    sync: tl('mgTaskSync', 'Sync'),
    'move-group': tl('mgTaskMoveGroup', 'Move group'),
    'move-namespace': tl('mgTaskMoveNs', 'Move namespace'),
  }
  const kind = kinds[task.worker_type] || task.worker_type || tl('mgTaskOther', 'Task')
  const what = task.worker_id ? decodeWorkerId(task.worker_id) : ''
  return what ? `${kind}: ${what}` : kind
}

// PBS escapes the worker ID of a task's UPID (\x2d for -, \x3a for :).
export function decodeWorkerId(s) {
  return String(s).replace(/\\x([0-9a-fA-F]{2})/g, (_, h) => String.fromCharCode(parseInt(h, 16)))
}

// taskStateWord: running, OK, warnings or the error.
export function taskState(task) {
  if (!task.endtime && !task.status) return 'running'
  return task.status || 'OK'
}

export function formatBytes(n) {
  const v = Number(n) || 0
  if (v < 1024) return `${v} B`
  const units = ['KiB', 'MiB', 'GiB', 'TiB', 'PiB']
  let x = v / 1024
  let i = 0
  while (x >= 1024 && i < units.length - 1) { x /= 1024; i++ }
  return `${x.toFixed(x < 10 ? 2 : 1)} ${units[i]}`
}
