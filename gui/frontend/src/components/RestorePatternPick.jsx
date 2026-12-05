import { useState } from 'react'

// Tick files by pattern on the Restore page's file step, as salvanza-cli
// restore -pattern and the official client's --pattern: gitignore style,
// one pattern a line. Each backed-up folder of the snapshot is matched from
// its own root. onApply(patterns) resolves to the number of paths ticked.
// Backend: gui/restore_choices.go SelectSnapshotByPatterns.

export default function RestorePatternPick({ tl, onApply, disabled }) {
  const [open, setOpen] = useState(false)
  const [text, setText] = useState('')
  const [busy, setBusy] = useState(false)
  const [note, setNote] = useState('')
  const patterns = text.split('\n').map((s) => s.trim()).filter(Boolean)

  const apply = async () => {
    setBusy(true)
    setNote('')
    try {
      const n = await onApply(patterns)
      setNote(n === 0
        ? tl('patternNoMatch', 'Nothing matches these patterns.')
        : tl('patternTicked', 'Ticked: {n} (a ticked folder brings everything in it).').replace('{n}', n))
    } catch (err) {
      setNote(String(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <details open={open} onToggle={(e) => setOpen(e.target.open)} style={{ margin: '8px 0' }}>
      <summary style={{ cursor: 'pointer' }}>{tl('patternPick', 'Tick by pattern')}</summary>
      <div style={{ marginTop: '6px' }}>
        <p style={{ fontSize: '12px', color: 'var(--fg-64748b, #64748b)', margin: '0 0 6px' }}>
          {tl('patternHelp', 'One pattern a line, as the command line\'s restore -pattern: *.conf anywhere; etc/hosts from the folder\'s top; var/log/** everything below; cache/ folders only; !*.tmp leaves out again. The last pattern that matches decides. Ticking by pattern replaces the ticks you have.')}
        </p>
        <div style={{ display: 'flex', gap: '8px', alignItems: 'flex-start' }}>
          <textarea
            rows={3}
            value={text}
            onChange={(e) => setText(e.target.value)}
            placeholder={'*.docx\n!~$*'}
            spellCheck={false}
            style={{ flex: 1, fontFamily: 'monospace', fontSize: '13px' }}
            aria-label={tl('patternPick', 'Tick by pattern')}
          />
          <button className="btn btn-secondary" type="button" onClick={apply} disabled={disabled || busy || patterns.length === 0}
            title={patterns.length === 0 ? tl('patternNeedOne', 'Type at least one pattern') : undefined}>
            {busy ? tl('calculating', 'Calculating...') : tl('patternApply', 'Tick matches')}
          </button>
        </div>
        {note && <div style={{ fontSize: '12px', marginTop: '4px' }}>{note}</div>}
      </div>
    </details>
  )
}
