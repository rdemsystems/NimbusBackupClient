import { useState } from 'react'
import { useTranslation } from '../i18n/i18nContext'
import Icon from './Icon'
import { KeyDialogShell, note, warnBox } from './MasterKeyDialog'

// ChangePassphraseDialog gives a key that has a passphrase a new one
// (ChangeEncryptionKeyPassphrase, as salvanza-cli key change-passphrase). The
// key itself stays the same, so every backup made with it still restores.
// Only for a key that already has a passphrase: whether the app may add one
// to a key without is a separate decision.
export default function ChangePassphraseDialog({ path, fingerprint, onClose, onChanged }) {
  const { t } = useTranslation()
  const tl = (key, fallback) => { const v = t(key); return v === key ? fallback : v }
  const [oldPass, setOldPass] = useState('')
  const [new1, setNew1] = useState('')
  const [new2, setNew2] = useState('')
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState(null)
  const [done, setDone] = useState(false)

  const change = async (e) => {
    if (e) e.preventDefault()
    setMsg(null)
    if (new1.length < 5) { setMsg(tl('passChangeShort', 'The new passphrase needs at least 5 characters.')); return }
    if (new1 !== new2) { setMsg(tl('passChangeMismatch', 'The two new passphrases are not the same.')); return }
    const fn = window.go?.main?.App?.ChangeEncryptionKeyPassphrase
    if (!fn) return
    setBusy(true)
    try {
      const info = await fn(path, oldPass, new1)
      setOldPass(''); setNew1(''); setNew2('')
      setDone(true)
      if (onChanged) onChanged(info)
    } catch (err) {
      const text = String(err)
      setMsg(/does not unlock|wrong password|incorrect password/i.test(text) ? tl('passChangeWrong', 'The current passphrase is incorrect.') : text)
    } finally {
      setBusy(false)
    }
  }

  return (
    <KeyDialogShell title={tl('passChangeTitle', 'Change the key\'s passphrase')} busy={busy} onClose={onClose} width="520px">
      <form onSubmit={change}>
        <div style={{ fontSize: '12px', color: 'var(--fg-666666, #666)', wordBreak: 'break-all', marginBottom: '10px' }}>
          <div>{path}</div>
          {fingerprint && <div>{t('encryptionPromptFingerprint').replace('{fp}', fingerprint)}</div>}
        </div>
        {!done && (
          <>
            <p style={{ marginTop: 0 }}>{tl('passChangeIntro', 'The key stays the same, so every backup made with it still restores. Copies of the key file you made earlier keep the old passphrase.')}</p>
            <div className="form-group">
              <label>{tl('passChangeOld', 'Current passphrase')}</label>
              <input type="password" value={oldPass} onChange={(e) => setOldPass(e.target.value)} autoComplete="off" spellCheck={false} disabled={busy} />
            </div>
            <div className="form-group">
              <label>{tl('passChangeNew', 'New passphrase')}</label>
              <input type="password" value={new1} onChange={(e) => setNew1(e.target.value)} autoComplete="new-password" spellCheck={false} disabled={busy} />
            </div>
            <div className="form-group no-bottom-margin">
              <label>{tl('passChangeNewAgain', 'New passphrase again')}</label>
              <input type="password" value={new2} onChange={(e) => setNew2(e.target.value)} autoComplete="new-password" spellCheck={false} disabled={busy} />
            </div>
          </>
        )}
        {done && (
          <>
            <p style={{ marginTop: 0 }}><Icon name="check" /> {tl('passChangeDone', 'The passphrase was changed.')}</p>
            <div style={warnBox}>{tl('passChangeDoneNote', 'Where this computer remembered the old passphrase, it now remembers the new one. Make a new copy of the key file or a new paper key: older copies need the old passphrase.')}</div>
          </>
        )}
        {msg && <div role="alert" style={{ ...note('var(--fg-c62828, #c62828)'), fontWeight: 600 }}>{msg}</div>}
        <div style={{ display: 'flex', justifyContent: 'flex-end', gap: '10px', marginTop: '16px' }}>
          <button type="button" className="btn btn-secondary" style={{ margin: 0 }} onClick={onClose} disabled={busy}>
            {done ? tl('close', 'Close') : tl('cancel', 'Cancel')}
          </button>
          {!done && (
            <button type="submit" className="btn" style={{ margin: 0 }} disabled={busy || !oldPass || !new1 || !new2}>
              {tl('passChangeBtn', 'Change passphrase')}
            </button>
          )}
        </div>
      </form>
    </KeyDialogShell>
  )
}
