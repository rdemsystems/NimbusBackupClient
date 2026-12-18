import { useTranslation } from '../i18n/i18nContext'
import Icon from './Icon'

// What is known not to work yet, or not to be built out yet, one item each.
const ITEMS = [
  'knownLimitationsOlderBackups',
  'knownLimitationsWebPage',
  'knownLimitationsWebLinux',
  'knownLimitationsWebDirectory',
  'knownLimitationsWebContainer',
  'knownLimitationsSynoArm',
]

export default function KnownLimitationsModal({ onClose }) {
  const { t } = useTranslation()

  return (
    <div
      style={{
        position: 'fixed', inset: 0, background: 'var(--bg-000000-a45, rgba(0,0,0,0.45))',
        display: 'flex', alignItems: 'center', justifyContent: 'center', zIndex: 1000,
      }}
      onClick={onClose}
    >
      <div
        className="card"
        style={{ maxWidth: '560px', width: '90%', margin: 0, maxHeight: '85vh', overflowY: 'auto' }}
        onClick={(e) => e.stopPropagation()}
      >
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '12px' }}>
          <h3 style={{ margin: 0 }}>{t('knownLimitations')}</h3>
          <button className="btn btn-secondary" onClick={onClose} style={{ padding: '4px 10px' }} aria-label={t('paperKeyClose')}><Icon name="cross" /></button>
        </div>
        <ul style={{ margin: 0, paddingLeft: '20px', fontSize: '13px', color: 'var(--fg-4a5568, #4a5568)' }}>
          {ITEMS.map((k) => (
            <li key={k} style={{ marginBottom: '8px' }}>{t(k)}</li>
          ))}
        </ul>
      </div>
    </div>
  )
}
