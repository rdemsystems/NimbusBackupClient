import test from 'node:test'
import assert from 'node:assert/strict'
import {
  ownsGroup, whyNoForget, whyNoEdit, whyNoUploadLog, whyNoRead, whyNoModify, whyNoParentModify, rightsNote,
  keepRulesEmpty, keepRulesFrom, pruneSummary, namespacesBelow, nsLabel, isBlob, snapshotLabel,
  taskTitle, decodeWorkerId, taskState, formatBytes,
} from './serverAdmin.mjs'

const tl = (_k, en) => en

test('the rights note says what a login cannot manage', () => {
  assert.equal(rightsNote(null, tl), '')
  assert.equal(rightsNote({ known: false }, tl), '')
  assert.equal(rightsNote({ known: true, modify: true, prune: true }, tl), '')
  assert.match(rightsNote({ known: true, prune: true, backup: true }, tl), /only the groups it owns/)
  assert.match(rightsNote({ known: true, backup: true }, tl), /cannot prune or remove/)
  assert.match(rightsNote({ known: true, audit: true }, tl), /cannot prune or remove/)
  assert.match(rightsNote({ known: true }, tl), /no rights/)
})

test('a user acts for its tokens\' groups, a token not for its user\'s', () => {
  assert.equal(ownsGroup('a@pbs', 'a@pbs'), true)
  assert.equal(ownsGroup('a@pbs!t', 'a@pbs'), true)
  assert.equal(ownsGroup('a@pbs', 'a@pbs!t'), false)
  assert.equal(ownsGroup('ab@pbs!t', 'a@pbs'), false)
  assert.equal(ownsGroup('', 'a@pbs'), false)
})

test('forget: protected never, Modify always, Prune only for the owner', () => {
  const prune = { known: true, login: 'a@pbs!t', prune: true }
  assert.match(whyNoForget(prune, 'a@pbs!t', tl, true), /protected/)
  assert.equal(whyNoForget(prune, 'a@pbs!t', tl, false), '')
  assert.match(whyNoForget(prune, 'b@pbs', tl, false), /Only the owner/)
  assert.equal(whyNoForget({ known: true, modify: true }, 'b@pbs', tl, false), '')
  assert.match(whyNoForget({ known: true }, 'x', tl, false), /neither/)
  // PBS could not say: the server decides.
  assert.equal(whyNoForget({ known: false }, 'x', tl, false), '')
  assert.equal(whyNoForget(null, 'x', tl, false), '')
})

test('notes, protection and logs need Backup and owning the group, or Modify', () => {
  const backup = { known: true, login: 'a@pbs', backup: true }
  assert.equal(whyNoEdit(backup, 'a@pbs!x', tl), '')
  assert.match(whyNoEdit(backup, 'c@pbs', tl), /Only the owner/)
  assert.equal(whyNoEdit({ known: true, modify: true }, 'c@pbs', tl), '')
  assert.equal(whyNoUploadLog(backup, 'a@pbs', tl), '')
  assert.match(whyNoUploadLog({ known: true, modify: true, login: 'a@pbs' }, 'b@pbs', tl), /Backup right/)
  assert.equal(whyNoRead({ known: true, read: true }, 'z', tl), '')
  assert.match(whyNoRead({ known: true, login: 'a@pbs' }, 'z', tl), /Read right/)
  assert.match(whyNoModify({ known: true, prune: true }, tl), /Modify/)
  assert.equal(whyNoModify({ known: true, modify: true }, tl), '')
  assert.match(whyNoParentModify({ known: true, modify: true }, tl), /above/)
  assert.equal(whyNoParentModify({ known: true, parentModify: true }, tl), '')
})

test('keep rules', () => {
  assert.equal(keepRulesEmpty({}), true)
  assert.equal(keepRulesEmpty({ Last: 0, Daily: 0 }), true)
  assert.equal(keepRulesEmpty({ Weekly: 2 }), false)
  assert.deepEqual(keepRulesFrom({ Last: ' 3 ', Daily: '', Weekly: 'x', Monthly: '-2', Yearly: '1' }),
    { Last: 3, Hourly: 0, Daily: 0, Weekly: 0, Monthly: 0, Yearly: 1 })
})

test('a prune preview counts what goes and the protected snapshots that stay', () => {
  const s = pruneSummary([{ keep: true, protected: true }, { keep: false }, { keep: false }, { keep: true }])
  assert.equal(s.remove, 2)
  assert.equal(s.keep, 2)
  assert.equal(s.protectedKept, 1)
  assert.equal(pruneSummary(null).remove, 0)
})

test('namespaces below one, and names', () => {
  const all = [{ ns: '' }, { ns: 'a' }, { ns: 'a/b' }, { ns: 'ab' }, { ns: 'a/b/c' }]
  assert.deepEqual(namespacesBelow(all, 'a'), ['a', 'a/b', 'a/b/c'])
  assert.deepEqual(namespacesBelow(all, 'a/b/c'), ['a/b/c'])
  assert.equal(nsLabel('', tl), 'Root (no namespace)')
  assert.equal(nsLabel('x/y', tl), 'x/y')
})

test('files and snapshots', () => {
  assert.equal(isBlob('client.log.blob'), true)
  assert.equal(isBlob('root.pxar.didx'), false)
  assert.equal(snapshotLabel({ 'backup-type': 'host', 'backup-id': 'pc', 'backup-time': 1764928800 }), 'host/pc/2025-12-05T10:00:00Z')
})

test('tasks', () => {
  assert.equal(taskTitle({ worker_type: 'garbage_collection', worker_id: 'teststore' }, tl), 'Garbage collection: teststore')
  assert.equal(taskTitle({ worker_type: 'prune', worker_id: 'store\\x3ahost\\x2fpc' }, tl), 'Prune: store:host/pc')
  assert.equal(taskTitle({ worker_type: 'odd' }, tl), 'odd')
  assert.equal(decodeWorkerId('a\\x2db'), 'a-b')
  assert.equal(taskState({ starttime: 1 }), 'running')
  assert.equal(taskState({ starttime: 1, endtime: 2, status: 'OK' }), 'OK')
  assert.equal(taskState({ starttime: 1, endtime: 2, status: 'some error' }), 'some error')
})

test('sizes', () => {
  assert.equal(formatBytes(512), '512 B')
  assert.equal(formatBytes(1536), '1.50 KiB')
  assert.equal(formatBytes(200 * 1024 * 1024 * 1024), '200.0 GiB')
})
