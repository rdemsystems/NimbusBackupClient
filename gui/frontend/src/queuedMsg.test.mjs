// node src/queuedMsg.test.mjs
import assert from 'node:assert/strict'
import { OLD_QUEUED_DASH, QUEUED_MSG_RE, queuedName } from './queuedMsg.js'

assert.equal(queuedName('Queued: Data, waiting for Music and Full Machine to finish...'), 'Data')
// From an older service, with a dash.
assert.equal(queuedName(`Queued: Data ${OLD_QUEUED_DASH} waiting for Music to finish...`), 'Data')
// A name with a comma of its own.
assert.equal(queuedName('Queued: Photos, 2026, waiting for Music to finish...'), 'Photos, 2026')
assert.equal(queuedName('Restoring Data: 1 MB of 2 MB written'), '')
assert.equal(queuedName(undefined), '')
assert.ok(QUEUED_MSG_RE.test('Queued: Undelete: Docs (3 files), waiting for another backup to finish...'))
console.log('queuedMsg: ok')
