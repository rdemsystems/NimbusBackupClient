import test from 'node:test'
import assert from 'node:assert/strict'
import { folderLine, folderLines, addFolderLine, cleanPath, samePath, guardFor, runGuards, sameTyped, typedAgain } from './runFolders.mjs'

test('one folder per line, blank lines left out', () => {
  assert.deepEqual(folderLines(' C:\\Data\r\n\n  \n\tD:\\Photos\n'), ['C:\\Data', 'D:\\Photos'])
  assert.deepEqual(folderLines(''), [])
  assert.deepEqual(folderLines(undefined), [])
})

test('a space at the end of a line is part of the name', () => {
  assert.equal(folderLine('/data \r'), '/data ')
  assert.equal(folderLine('  /data'), '/data')
  assert.equal(folderLine('/my data\r\n'), '/my data')
  assert.deepEqual(folderLines('/data \n/srv'), ['/data ', '/srv'])
})

test('a picked folder is added once, on a line of its own', () => {
  assert.equal(addFolderLine('', '/data', false), '/data')
  assert.equal(addFolderLine('/data\n', '/srv', false), '/data\n/srv')
  assert.equal(addFolderLine('C:\\Data', 'c:\\data\\', true), 'C:\\Data')
  assert.equal(addFolderLine('/data', '/Data', false), '/data\n/Data')
  assert.equal(addFolderLine('/data', '', false), '/data')
})

test('paths are compared cleaned, capitals aside on Windows only', () => {
  assert.equal(cleanPath('C:', true), 'C:\\')
  assert.equal(cleanPath('C:\\', true), 'C:\\')
  assert.equal(cleanPath(' c:/Users//mick/', true), 'c:\\Users\\mick')
  assert.equal(cleanPath('\\\\server\\share\\', true), '\\\\server\\share')
  assert.equal(cleanPath('/', false), '/')
  assert.equal(cleanPath('/etc//ssh/./', false), '/etc/ssh')
  assert.ok(samePath('C:\\', 'c:', true))
  assert.ok(samePath('C:\\Windows', 'c:/windows/', true))
  assert.ok(!samePath('/Data', '/data', false))
  assert.ok(samePath('/data/', '/data', false))
})

test('what each run needs, as the backend has it', () => {
  const none = { warn: false, typed: false, password: false }
  assert.deepEqual(guardFor('undelete', 'ordinary'), none)
  assert.deepEqual(guardFor('undelete', 'system'), none)
  assert.deepEqual(guardFor('undelete', 'driveRoot'), { warn: true, typed: false, password: true })
  assert.deepEqual(guardFor('rollback', 'ordinary'), none)
  assert.deepEqual(guardFor('rollback', 'system'), { warn: true, typed: false, password: true })
  assert.deepEqual(guardFor('rollback', 'driveRoot'), { warn: true, typed: true, password: true })
})

test('the guards of a run, together', () => {
  const folders = [
    { path: '/home/mick', class: 'ordinary' },
    { path: '/etc', class: 'system' },
    { path: '/', class: 'driveRoot' },
  ]
  const g = runGuards('rollback', folders)
  assert.deepEqual(g.warn.map((f) => f.path), ['/etc', '/'])
  assert.deepEqual(g.typed, ['/'])
  assert.equal(g.password, true)
  const u = runGuards('undelete', folders.slice(0, 2))
  assert.deepEqual(u, { warn: [], typed: [], password: false })
  assert.equal(runGuards('rollback', []).password, false)
})

test('a folder typed again is the folder exactly, nothing cleaned', () => {
  assert.ok(sameTyped('/etc', ' /etc\r\n', false))
  assert.ok(!sameTyped('/etc', '/etc ', false))
  assert.ok(sameTyped('/etc', '/etc/', false))
  assert.ok(!sameTyped('/etc', '/etc//', false))
  assert.ok(!sameTyped('/etc', '/etc/.', false))
  assert.ok(!sameTyped('/etc', '/etc/./', false))
  assert.ok(!sameTyped('/etc', '/ETC', false))
  assert.ok(!sameTyped('/', '//', false))
  assert.ok(!sameTyped('/', '/.', false))
  assert.ok(sameTyped('C:\\Windows', 'c:\\WINDOWS', true))
  assert.ok(sameTyped('C:\\Windows', 'C:\\Windows/', true))
  assert.ok(!sameTyped('C:\\', 'C:', true))
  assert.ok(!sameTyped('C:\\', 'C:\\.', true))
  assert.ok(!sameTyped('C:\\', 'C:\\\\', true))
  assert.ok(!sameTyped('C:\\Windows', 'C:/Windows', true))
})

test('the folders typed again must each be there, exactly', () => {
  assert.ok(typedAgain([], [], false))
  assert.ok(typedAgain(['/'], [' /'], false))
  assert.ok(!typedAgain(['/'], ['/etc'], false))
  assert.ok(!typedAgain(['/', '/etc'], ['/'], false))
  assert.ok(typedAgain(['C:\\'], ['c:\\'], true))
  assert.ok(!typedAgain(['D:\\'], [''], true))
})
