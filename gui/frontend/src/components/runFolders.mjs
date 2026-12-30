// "Only these folders" for one Undelete or Roll back run (issue #188): the
// folders typed or picked in step 1, and what a run needs for each before it
// starts, as the backend has it (gui/run_folders.go, runFolderGuardOf). The
// backend checks all of it again; this only lets the page ask first.

// folderLine is a folder as typed on a line of its own, as the backend takes
// it (folderLine in gui/run_folders.go): the line's end and the spaces or
// tabs before the path left out. Spaces at its end stay: on Linux they are
// part of the name (on Windows the backend refuses such a name).
export function folderLine(l) {
  return String(l || '').replace(/[\r\n]+$/, '').replace(/^[ \t]+/, '')
}

// folderLines are the folders of a text, one per line, blank lines left out.
export function folderLines(text) {
  return String(text || '')
    .split('\n')
    .map(folderLine)
    .filter((l) => l.trim() !== '')
}

// addFolderLine adds a picked folder to the text as a line of its own, unless
// it is there already.
export function addFolderLine(text, folder, windows) {
  const lines = folderLines(text)
  if (!folder || lines.some((l) => samePath(l, folder, windows))) return lines.join('\n')
  return [...lines, folder].join('\n')
}

// cleanPath is a path as the backend cleans it, enough to compare: as a line
// typed (folderLine), one separator at a time, no "." parts, no separator at
// the end except at a root ("/", "C:\").
export function cleanPath(p, windows) {
  let s = folderLine(p)
  if (windows) s = s.replace(/\//g, '\\')
  const sep = windows ? '\\' : '/'
  const head = windows && s.startsWith('\\\\') ? '\\\\' : (s.startsWith(sep) ? sep : '')
  let out = head + s.split(sep).filter((x) => x !== '' && x !== '.').join(sep)
  if (windows && /^[A-Za-z]:$/.test(out)) out += '\\'
  return out
}

// samePath compares two paths as the backend does: cleaned, capitals aside on
// Windows.
export function samePath(a, b, windows) {
  const x = cleanPath(a, windows)
  const y = cleanPath(b, windows)
  return windows ? x.toLowerCase() === y.toLowerCase() : x === y
}

// guardFor is what a run of kind ('undelete' or 'rollback') needs for a
// folder of cls ('ordinary', 'system', 'driveRoot'): warn, the folder typed
// again, the password again (the window asks in the app or on the page).
export function guardFor(kind, cls) {
  if (kind === 'rollback' && cls === 'driveRoot') return { warn: true, typed: true, password: true }
  if (kind === 'rollback' && cls === 'system') return { warn: true, typed: false, password: true }
  if (kind === 'undelete' && cls === 'driveRoot') return { warn: true, typed: false, password: true }
  return { warn: false, typed: false, password: false }
}

// runGuards are what a run of kind on the checked folders needs, together:
// the folders to warn about (with what they are), the folders to type again,
// and whether the password is asked again. (An app that works through the
// background service gives the password in step 1 as well: the check's
// unlock, RunFolders.jsx.)
export function runGuards(kind, folders) {
  const out = { warn: [], typed: [], password: false }
  for (const f of folders || []) {
    const g = guardFor(kind, f.class)
    if (g.warn) out.warn.push(f)
    if (g.typed) out.typed.push(f.path)
    if (g.password) out.password = true
  }
  return out
}

// sameTyped reports whether t, typed again, is the folder p exactly, as the
// backend takes it (typedAgain in gui/run_folders.go): as a line typed
// (folderLine), capitals aside on Windows, and one separator after it (not
// after a root, which has its own). Nothing is cleaned: C:\. or /etc/./ is
// not it, nor is /data with a space after it /data.
export function sameTyped(p, t, windows) {
  const path = String(p || '')
  let s = folderLine(t)
  if (s === '') return false
  const isSep = (c) => c === '/' || (windows && c === '\\')
  if (s.length === path.length + 1 && isSep(s[s.length - 1]) && (path === '' || !isSep(path[path.length - 1]))) {
    s = s.slice(0, -1)
  }
  return windows ? s.toLowerCase() === path.toLowerCase() : s === path
}

// typedAgain reports whether every folder to type again is among typed, each
// exactly (sameTyped).
export function typedAgain(need, typed, windows) {
  return (need || []).every((p) => (typed || []).some((t) => sameTyped(p, t, windows)))
}
