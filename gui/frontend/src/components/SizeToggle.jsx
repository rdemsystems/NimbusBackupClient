import { useEffect, useState } from 'react'
import { useTranslation } from '../i18n/i18nContext'

// The size switch in the header: a small A for Compact (smaller text and
// spacing, closer to other desktop programs) and a large A for Normal,
// today's look and the default. It is each user's own choice, kept by the
// backend (gui/theme.go, ui-size.json) and also in the window's local
// storage so the next start draws the right size from its first frame.

const STORAGE_KEY = 'salvanza-ui-size'

export function applySize(size) {
  document.documentElement.classList.toggle('size-compact', size === 'compact')
  try { window.localStorage.setItem(STORAGE_KEY, size) } catch { /* storage off: the backend still has it */ }
}

// Called before the first render (main.jsx): the size the last start used.
export function applyCachedSize() {
  try {
    if (window.localStorage.getItem(STORAGE_KEY) === 'compact') {
      document.documentElement.classList.add('size-compact')
    }
  } catch { /* nothing cached */ }
}

function backend() {
  return window.go?.main?.App
}

export default function SizeToggle() {
  const { t } = useTranslation()
  const [size, setSize] = useState(() =>
    document.documentElement.classList.contains('size-compact') ? 'compact' : 'normal')

  useEffect(() => {
    const app = backend()
    if (!app?.GetUISize) return
    let cancelled = false
    Promise.resolve(app.GetUISize()).then((saved) => {
      if (cancelled) return
      const s = saved === 'compact' ? 'compact' : 'normal'
      setSize(s)
      applySize(s)
    }).catch(() => { /* keep what is shown */ })
    return () => { cancelled = true }
  }, [])

  const choose = (s) => {
    if (s === size) return
    setSize(s)
    applySize(s)
    const app = backend()
    if (app?.SaveUISize) Promise.resolve(app.SaveUISize(s)).catch(() => {})
  }

  return (
    <div className="size-toggle" role="group" aria-label={t('sizeLabel')}>
      <button type="button" className={'size-btn size-btn-small' + (size === 'compact' ? ' active' : '')}
        aria-pressed={size === 'compact'} title={t('sizeCompact')} onClick={() => choose('compact')}>A</button>
      <button type="button" className={'size-btn size-btn-large' + (size === 'normal' ? ' active' : '')}
        aria-pressed={size === 'normal'} title={t('sizeNormal')} onClick={() => choose('normal')}>A</button>
    </div>
  )
}
