import { useTranslation } from '../i18n/i18nContext'
import Icon from './Icon'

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
        style={{ maxWidth: '480px', width: '90%', margin: 0 }}
        onClick={(e) => e.stopPropagation()}
      >
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '12px' }}>
          <h3 style={{ margin: 0 }}>{t('knownLimitations')}</h3>
          <button className="btn btn-secondary" onClick={onClose} style={{ padding: '4px 10px' }} aria-label={t('paperKeyClose')}><Icon name="cross" /></button>
        </div>
        <p style={{ marginBottom: '10px' }}>{t('knownLimitationsNone')}</p>
        <p style={{ marginTop: 0, marginBottom: 0, fontSize: '13px', color: 'var(--fg-4a5568, #4a5568)' }}>
          {t('knownLimitationsOlderBackups')}
        </p>
        <p style={{ marginTop: '8px', marginBottom: 0, fontSize: '13px', color: 'var(--fg-4a5568, #4a5568)' }}>
          {t('knownLimitationsWebLinux')}
        </p>
        <p style={{ marginTop: '8px', marginBottom: 0, fontSize: '13px', color: 'var(--fg-4a5568, #4a5568)' }}>
          {t('knownLimitationsWebDirectory')}
        </p>
        <p style={{ marginTop: '8px', marginBottom: 0, fontSize: '13px', color: 'var(--fg-4a5568, #4a5568)' }}>
          {t('knownLimitationsWebContainer')}
        </p>
      </div>
    </div>
  )
}
