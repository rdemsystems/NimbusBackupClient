// "Only these folders" for one Undelete or Roll back run (issue #188): the
// folders typed or picked in step 1, and what a run needs for each before it
// starts, as the backend has it (gui/run_folders.go, runFolderGuardOf). The
// backend checks all of it again; this only lets the page ask first.

// folderLines are the folders of a text, one per line, blank lines left out.
export function folderLines(text) {
  return String(text || '')
    .split('\n')
    .map((l) => l.replace(/\r$/, '').trim())
    .filter((l) => l !== '')
}

// addFolderLine adds a picked folder to the text as a line of its own, unless
// it is there already.
export function addFolderLine(text, folder, windows) {
  const lines = folderLines(text)
  if (!folder || lines.some((l) => samePath(l, folder, windows))) return lines.join('\n')
  return [...lines, folder].join('\n')
}

// cleanPath is a path as the backend cleans it, enough to compare: trimmed,
// one separator at a time, no "." parts, no separator at the end except at a
// root ("/", "C:\").
export function cleanPath(p, windows) {
  let s = String(p || '').trim()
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
// folder of cls ('ordinary', 'system', 'driveRoot') when the run asks again
// in mode ('app', 'page', 'typed'): warn, the folder typed again, the
// password again.
export function guardFor(kind, cls, mode) {
  let g = { warn: false, typed: false, password: false }
  if (kind === 'rollback' && cls === 'driveRoot') g = { warn: true, typed: true, password: true }
  else if (kind === 'rollback' && cls === 'system') g = { warn: true, typed: false, password: true }
  else if (kind === 'undelete' && cls === 'driveRoot') g = { warn: true, typed: false, password: true }
  if (mode === 'typed' && g.password) g = { ...g, password: false, typed: true }
  return g
}

// runGuards are what a run of kind on the checked folders needs, together:
// the folders to warn about (with what they are), the folders to type again,
// and whether the password is asked again.
export function runGuards(kind, folders, mode) {
  const out = { warn: [], typed: [], password: false }
  for (const f of folders || []) {
    const g = guardFor(kind, f.class, mode)
    if (g.warn) out.warn.push(f)
    if (g.typed) out.typed.push(f.path)
    if (g.password) out.password = true
  }
  return out
}

// typedAgain reports whether every folder to type again is among typed, each
// exactly (cleaned, capitals aside on Windows).
export function typedAgain(need, typed, windows) {
  return (need || []).every((p) => (typed || []).some((t) => String(t || '').trim() !== '' && samePath(p, t, windows)))
}
