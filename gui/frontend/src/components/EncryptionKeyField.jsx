import { useState, useEffect, useCallback } from 'react'
import { useTranslation } from '../i18n/i18nContext'
import { askConfirm, showNotice } from './ConfirmDialog'
import PaperKeyDialog from './PaperKeyDialog'
import KeyImportDialog from './KeyImportDialog'
import MasterKeyDialog, { warnBox } from './MasterKeyDialog'
import ChangePassphraseDialog from './ChangePassphraseDialog'
import RadioGroup from './RadioGroup'
import Icon from './Icon'

// Wails bindings are resolved by App.jsx on window.go; this component receives
// them as props so it stays testable/usable when the runtime is absent (the dev
// server, or a plain browser) — every backend call is optional here.
function resolve(name, prop) {
  if (prop) return prop
  if (window.go && window.go.main && window.go.main.App) return window.go.main.App[name]
  return undefined
}

// The service's web page (shim.js): the buttons that open a file dialog on
// the computer are greyed out there with this note.
const webNotYet = window.__SALVANZA_WEB__ ? 'Not available in the web page yet; use the app on this machine.' : undefined

/**
 * EncryptionKeyField edits the path to a PBS encryption key file.
 *
 * The GUI only ever sees the PATH (never key material). A passphrase-protected
 * key file is unlocked either by asking once per session (a modal, see
 * PassphraseModal) or by a passphrase stored in the config on this computer,
 * which is what lets scheduled jobs run unattended. The fingerprint is surfaced on every change so the user can confirm the key that
 * will actually be used, and an unusable path is reported inline instead of
 * failing later during a backup or a restore.
 */
export default function EncryptionKeyField({
  value,
  onChange,
  passphraseSet = false,
  passphrase = '',
  onPassphraseChange,
  clearStored = false,
  onClearStoredChange,
  // The server's crypt mode ('' or 'encrypt', 'sign-only') and master public
  // key file (gui/master_key.go); serverId lists its snapshots for a recovery.
  cryptMode = '',
  onCryptModeChange,
  masterPubkeyFile = '',
  onMasterPubkeyFileChange,
  serverId = '',
  className = '',
}) {
  const { t } = useTranslation()
  const tl = (key, fallback) => { const v = t(key); return v === key ? fallback : v }
  const [info, setInfo] = useState(null)
  const [busy, setBusy] = useState(false)
  const [mode, setMode] = useState(passphraseSet && !clearStored ? 'remember' : 'ask')
  const [verifyMsg, setVerifyMsg] = useState(null)

  const inspect = useCallback(resolve('InspectEncryptionKeyFile'), [])
  const generate = useCallback(resolve('GenerateEncryptionKeyFile'), [])
  const importKey = resolve('SaveImportedKey')
  const [importing, setImporting] = useState(false)
  const openNew = useCallback(resolve('OpenEncryptionKeySaveDialog'), [])
  const verify = useCallback(resolve('VerifyEncryptionKeyPassphrase'), [])
  const restrict = useCallback(resolve('RestrictEncryptionKeyFileAccess'), [])
  const saveCopy = useCallback(resolve('SaveEncryptionKeyCopy'), [])
  const paper = useCallback(resolve('EncryptionPaperKey'), [])
  const pathExample = useCallback(resolve('EncryptionKeyPathExample'), [])
  const [paperKey, setPaperKey] = useState(null)
  const [masterDialog, setMasterDialog] = useState(null) // 'create' | 'recover'
  const [changingPass, setChangingPass] = useState(false)
  const [masterInfo, setMasterInfo] = useState(null)
  const inspectMaster = useCallback(resolve('InspectMasterPublicKey'), [])
  const importMaster = useCallback(resolve('ImportMasterPublicKey'), [])
  const openMasterFile = useCallback(resolve('OpenMasterKeyFileDialog'), [])

  useEffect(() => {
    if (!inspectMaster || !masterPubkeyFile) { setMasterInfo(null); return undefined }
    let live = true
    Promise.resolve().then(() => inspectMaster(masterPubkeyFile))
      .then((r) => { if (live) setMasterInfo(r || null) })
      .catch(() => { if (live) setMasterInfo(null) })
    return () => { live = false }
  }, [masterPubkeyFile, inspectMaster])

  const handleMasterImport = async () => {
    if (!importMaster || !openMasterFile) return
    setBusy(true)
    try {
      const p = await openMasterFile('public')
      if (!p) return
      const r = await importMaster(p)
      if (r && r.path && onMasterPubkeyFileChange) {
        onMasterPubkeyFileChange(r.path)
        setMasterInfo(r)
      }
    } catch (err) {
      await showNotice({ title: tl('masterKeyImportTitle', 'Master public key'), icon: 'cross', message: String(err) })
    } finally {
      setBusy(false)
    }
  }

  const handleRecovered = (recovered) => {
    setMasterDialog(null)
    if (!recovered || !recovered.path) return
    onChange(recovered.path)
    setInfo(recovered)
  }
  // The example in the empty field: this computer's own keys folder (the
  // translated example is a Windows path).
  const [example, setExample] = useState('')
  useEffect(() => {
    if (!pathExample) return undefined
    let live = true
    Promise.resolve().then(() => pathExample()).then((p) => { if (live && p) setExample(p) }).catch(() => {})
    return () => { live = false }
  }, [pathExample])

  // Re-inspect whenever the path changes. Wails bindings always return a
  // Promise, so the result has to be awaited; a stale answer from a previous
  // path must not overwrite the current one.
  useEffect(() => {
    if (!inspect) {
      setInfo(null)
      return undefined
    }
    let live = true
    Promise.resolve()
      .then(() => inspect(value || ''))
      .then((r) => { if (live) setInfo(r || null) })
      .catch(() => { if (live) setInfo(null) })
    return () => { live = false }
  }, [value, inspect])

  // A different key file or a freshly loaded server resets the unlock choice to
  // what the backend actually holds (it drops a stored passphrase on path change).
  useEffect(() => {
    setMode(passphraseSet && !clearStored ? 'remember' : 'ask')
    setVerifyMsg(null)
  }, [value, passphraseSet]) // eslint-disable-line react-hooks/exhaustive-deps

  const chooseMode = (m) => {
    setMode(m)
    setVerifyMsg(null)
    if (m === 'ask') {
      if (onPassphraseChange) onPassphraseChange('')
      if (onClearStoredChange) onClearStoredChange(!!passphraseSet)
    } else if (onClearStoredChange) {
      onClearStoredChange(false)
    }
  }

  const handleVerify = async () => {
    if (!verify) return
    if (!passphrase) {
      setVerifyMsg({ ok: false, text: t('encryptionPassphraseEnter') })
      return
    }
    setBusy(true)
    try {
      const err = await verify(value || '', passphrase)
      const text = String(err || '')
      setVerifyMsg(text
        ? { ok: false, text: /wrong password|incorrect password/.test(text) ? t('encryptionPassphraseWrong') : text }
        : { ok: true, text: t('encryptionPassphraseVerified') })
    } catch (e) {
      setVerifyMsg({ ok: false, text: String(e) })
    } finally {
      setBusy(false)
    }
  }

  // A key brought back by Import (a copy of the key file, or a paper key) is
  // saved in the keys folder; the field then points at that file.
  const handleImported = async (result) => {
    setImporting(false)
    const saved = result && result.info
    if (!saved || !saved.path) return
    onChange(saved.path)
    setInfo(saved)
    let message = t(result.already_there ? 'keyImportAlready' : 'keyImportSaved')
      .replace('{path}', () => saved.path).replace('{fp}', () => saved.fingerprint || '?')
    if (saved.passphrase_protected) message += ' ' + t('keyImportSavedProtected')
    await showNotice({ title: t('keyImportDoneTitle'), icon: 'key', message })
  }

  const handleGenerate = async () => {
    if (!generate || !openNew) return
    setBusy(true)
    try {
      let path = await openNew()
      if (!path) return
      if (!(await askConfirm({
        title: tl('dlgKeyCreateTitle', 'Create an encryption key?'), icon: 'key',
        message: t('encryptionKeyConfirm').replace('{path}', path),
        confirmLabel: tl('dlgKeyCreateBtn', 'Create key'),
      }))) return
      const result = await generate(path)
      onChange(path)
      // Trust the backend's own view: it only returns a usable key file.
      if (result) setInfo(result)
      await showNotice({
        title: tl('dlgKeyCreatedTitle', 'Encryption key created'), icon: 'key',
        message: t('encryptionKeyCreated').replace('{path}', path).replace('{fp}', result?.fingerprint || '?'),
      })
    } catch (err) {
      await showNotice({
        title: tl('dlgKeyFailedTitle', 'The key could not be created'), icon: 'cross',
        message: t('encryptionKeyGenerateFailed').replace('{err}', () => String(err)),
      })
    } finally {
      setBusy(false)
    }
  }

  const handleRestrict = async () => {
    if (!restrict) return
    setBusy(true)
    try {
      const r = await restrict(value || '')
      if (r) setInfo(r)
      await showNotice({ title: t('encryptionKeyRestrict'), icon: 'lock', message: r && r.open_to_others ? t('encryptionKeyOpenToOthers') : t('encryptionKeyRestricted') })
    } catch (err) {
      await showNotice({ title: t('encryptionKeyRestrict'), icon: 'cross', message: t('encryptionKeyRestrictFailed').replace('{err}', () => String(err)) })
    } finally {
      setBusy(false)
    }
  }

  const handleSaveCopy = async () => {
    if (!saveCopy) return
    setBusy(true)
    try {
      const dest = await saveCopy(value || '')
      if (dest) await showNotice({ title: t('encryptionKeySaveCopy'), icon: 'key', message: t('encryptionKeyCopySaved').replace('{path}', dest) })
    } catch (err) {
      await showNotice({ title: t('encryptionKeySaveCopy'), icon: 'cross', message: t('encryptionKeyCopyFailed').replace('{err}', () => String(err)) })
    } finally {
      setBusy(false)
    }
  }

  const handlePaper = async () => {
    if (!paper) return
    setBusy(true)
    try {
      setPaperKey(await paper(value || ''))
    } catch (err) {
      await showNotice({ title: t('paperKeyTitle'), icon: 'cross', message: String(err) })
    } finally {
      setBusy(false)
    }
  }

  const reason = info && !info.usable ? info.reason : ''
  const haveKey = !!(info && info.usable && info.exists && info.fingerprint)

  return (
    <div className={`form-group ${className}`.trim()}>
      <label>{t('encryptionKey')}</label>
      <div style={{ display: 'flex', gap: '8px', alignItems: 'stretch' }}>
        <input
          type="text"
          value={value || ''}
          onChange={(e) => onChange(e.target.value)}
          placeholder={example || t('phEncryptionKey')}
          spellCheck={false}
          style={{ flex: '1 1 auto', minWidth: 0, width: 'auto' }}
        />
        <button type="button" className="btn btn-secondary" style={{ whiteSpace: 'nowrap', padding: '8px 12px' }} onClick={() => setImporting(true)} disabled={!importKey || busy} title={webNotYet}>
          {t('encryptionKeyImport')}
        </button>
        <button type="button" className="btn btn-secondary" style={{ whiteSpace: 'nowrap', padding: '8px 12px' }} onClick={handleGenerate} disabled={!generate || !openNew || busy} title={webNotYet}>
          {t('encryptionKeyGenerate')}
        </button>
        <button
          type="button"
          className="btn btn-secondary"
          style={{ whiteSpace: 'nowrap', padding: '8px 12px' }}
          onClick={() => {
            // Without a key there is nothing to sign with or copy for a master key.
            onChange('')
            if (onCryptModeChange && cryptMode) onCryptModeChange('')
            if (onMasterPubkeyFileChange && masterPubkeyFile) onMasterPubkeyFileChange('')
          }}
          disabled={busy || !(value || '')}
        >
          {t('encryptionKeyClear')}
        </button>
      </div>

      <div style={{ marginTop: '6px', fontSize: '12px', lineHeight: '1.4' }}>
        <div style={{ color: 'var(--fg-666666, #666)' }}>{t('encryptionKeyHint')}</div>
        {!(value || '') && <div style={{ color: 'var(--fg-a06000, #a06000)' }}>{t('encryptionKeyUnset')}</div>}
        {info && info.usable && info.fingerprint && (
          <div style={{ color: 'var(--fg-1a7f37, #1a7f37)', wordBreak: 'break-all' }}>
            {t('encryptionKeyOk').replace('{fp}', info.fingerprint)}
          </div>
        )}
        {reason && (
          <div style={{ color: 'var(--fg-c62828, #c62828)', wordBreak: 'break-word' }}>{reason}</div>
        )}
        <div style={{ marginTop: '4px' }}>
          <button type="button" className="btn btn-secondary" style={{ margin: 0, padding: '4px 10px', fontSize: '12px' }}
            onClick={() => setMasterDialog('recover')} disabled={busy}>
            <Icon name="key" /> {tl('masterKeyRecoverOpen', 'Recover a lost key with the master key...')}
          </button>
        </div>
        {info && info.open_to_others && (
          <div style={{ color: 'var(--fg-c62828, #c62828)', marginTop: '4px', display: 'flex', gap: '8px', alignItems: 'center', flexWrap: 'wrap' }}>
            <span><Icon name="warning" /> {t('encryptionKeyOpenToOthers')}</span>
            <button type="button" className="btn btn-secondary" style={{ margin: 0, padding: '4px 10px', fontSize: '12px' }} onClick={handleRestrict} disabled={!restrict || busy}>
              <Icon name="lock" /> {t('encryptionKeyRestrict')}
            </button>
          </div>
        )}
      </div>

      {haveKey && (
        <div style={{ marginTop: '10px', fontSize: '13px' }}>
          <div style={{ fontWeight: 600, marginBottom: '4px' }}>{t('encryptionKeyBackupTitle')}</div>
          <div style={{ color: 'var(--fg-666666, #666)', fontSize: '12px', marginBottom: '6px' }}>{t('encryptionKeyBackupIntro')}</div>
          <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap' }}>
            <button type="button" className="btn btn-secondary" style={{ margin: 0, padding: '6px 12px' }} onClick={handleSaveCopy} disabled={!saveCopy || busy} title={webNotYet}>
              <Icon name="save" /> {t('encryptionKeySaveCopy')}
            </button>
            <button type="button" className="btn btn-secondary" style={{ margin: 0, padding: '6px 12px' }} onClick={handlePaper} disabled={!paper || busy}>
              <Icon name="print" /> {t('encryptionKeyPaper')}
            </button>
          </div>
        </div>
      )}
      {haveKey && onCryptModeChange && (
        <div style={{ marginTop: '14px', fontSize: '13px' }}>
          <div id="crypt-mode-label" style={{ fontWeight: 600, marginBottom: '6px' }}>{tl('cryptModeTitle', 'What backups do with the key')}</div>
          <RadioGroup name="crypt-mode" labelId="crypt-mode-label" vertical value={cryptMode === 'sign-only' ? 'sign-only' : 'encrypt'}
            onChange={(v) => onCryptModeChange(v === 'encrypt' ? '' : v)} disabled={busy}
            options={[
              { value: 'encrypt', label: tl('cryptModeEncrypt', 'Encrypt the backups (recommended)') },
              { value: 'sign-only', label: tl('cryptModeSignOnly', 'Only sign the backups: the data is stored unencrypted, and the key proves each snapshot is the one this computer made') },
            ]} />
          {cryptMode === 'sign-only' && (
            <div style={warnBox}><Icon name="warning" /> {tl('cryptModeSignOnlyNote', 'Anyone who can read the datastore can read these backups. Backups made before this change stay encrypted.')}</div>
          )}
        </div>
      )}

      {haveKey && onMasterPubkeyFileChange && (
        <div style={{ marginTop: '14px', fontSize: '13px' }}>
          <div style={{ fontWeight: 600, marginBottom: '4px' }}>{tl('masterKeyTitle', 'Master key')}</div>
          <div style={{ color: 'var(--fg-666666, #666)', fontSize: '12px', marginBottom: '6px' }}>
            {tl('masterKeyIntro', 'With a master public key, each backup also stores a copy of the encryption key, locked with it. If the key is ever lost, the master key\'s private half opens that copy. Keep the private half away from this computer.')}
          </div>
          {masterPubkeyFile && (
            <div style={{ wordBreak: 'break-all', marginBottom: '6px' }}>
              <div>{masterPubkeyFile}</div>
              {masterInfo && masterInfo.usable && masterInfo.fingerprint && (
                <div style={{ color: 'var(--fg-1a7f37, #1a7f37)' }}>
                  {tl('masterKeyOk', 'Master public key, {bits} bits, fingerprint {fp}').replace('{bits}', String(masterInfo.length)).replace('{fp}', masterInfo.fingerprint)}
                </div>
              )}
              {masterInfo && !masterInfo.usable && masterInfo.reason && (
                <div style={{ color: 'var(--fg-c62828, #c62828)' }}>{masterInfo.reason}</div>
              )}
            </div>
          )}
          <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap' }}>
            <button type="button" className="btn btn-secondary" style={{ margin: 0, padding: '6px 12px' }} onClick={() => setMasterDialog('create')} disabled={busy}>
              <Icon name="key" /> {tl('masterKeyCreateOpen', 'Create master key...')}
            </button>
            <button type="button" className="btn btn-secondary" style={{ margin: 0, padding: '6px 12px' }} onClick={handleMasterImport} disabled={!importMaster || !openMasterFile || busy} title={webNotYet}>
              <Icon name="file" /> {tl('masterKeyImportOpen', 'Use a master public key file...')}
            </button>
            {masterPubkeyFile && (
              <button type="button" className="btn btn-secondary" style={{ margin: 0, padding: '6px 12px' }} onClick={() => onMasterPubkeyFileChange('')} disabled={busy}>
                {tl('masterKeyRemove', 'Stop storing key copies')}
              </button>
            )}
          </div>
        </div>
      )}

      {paperKey && <PaperKeyDialog paperKey={paperKey} onClose={() => setPaperKey(null)} />}
      {importing && <KeyImportDialog onClose={() => setImporting(false)} onImported={handleImported} />}
      {masterDialog && (
        <MasterKeyDialog mode={masterDialog} serverId={serverId} onClose={() => setMasterDialog(null)}
          onCreated={(imported) => { if (onMasterPubkeyFileChange && imported.path) { onMasterPubkeyFileChange(imported.path); setMasterInfo(imported) } }}
          onRecovered={handleRecovered} />
      )}
      {changingPass && (
        <ChangePassphraseDialog path={value || ''} fingerprint={info && info.fingerprint} onClose={() => setChangingPass(false)}
          onChanged={(r) => { if (r) setInfo(r); if (onPassphraseChange) onPassphraseChange('') }} />
      )}

      {info && info.passphrase_protected && (
        <div style={{ marginTop: '10px', fontSize: '13px' }}>
          <div style={{ fontWeight: 600, marginBottom: '4px' }}>{t('encryptionPassphraseTitle')}</div>
          <div style={{ color: 'var(--fg-666666, #666)', fontSize: '12px', marginBottom: '6px' }}>{t('encryptionPassphraseIntro')}</div>
          <button type="button" className="btn btn-secondary" style={{ margin: '0 0 8px', padding: '4px 10px', fontSize: '12px' }}
            onClick={() => setChangingPass(true)} disabled={busy || !info.exists}>
            <Icon name="lock" /> {tl('passChangeOpen', 'Change the passphrase...')}
          </button>
          <label style={{ display: 'flex', gap: '6px', alignItems: 'flex-start', marginBottom: '4px', fontWeight: 'normal' }}>
            <input
              type="radio"
              name="encryption-unlock-mode"
              checked={mode === 'ask'}
              onChange={() => chooseMode('ask')}
              style={{ width: 'auto', marginTop: '3px' }}
            />
            <span>{t('encryptionPassphraseAsk')}</span>
          </label>
          <label style={{ display: 'flex', gap: '6px', alignItems: 'flex-start', marginBottom: '4px', fontWeight: 'normal' }}>
            <input
              type="radio"
              name="encryption-unlock-mode"
              checked={mode === 'remember'}
              onChange={() => chooseMode('remember')}
              style={{ width: 'auto', marginTop: '3px' }}
            />
            <span>{t('encryptionPassphraseRemember')}</span>
          </label>
          {mode === 'ask' && (
            <div style={{ color: 'var(--fg-a06000, #a06000)', fontSize: '12px' }}>{t('encryptionPassphraseAskNote')}</div>
          )}
          {mode === 'remember' && (
            <div style={{ marginTop: '6px' }}>
              <div style={{ display: 'flex', gap: '8px', alignItems: 'stretch' }}>
                <input
                  type="password"
                  value={passphrase || ''}
                  onChange={(e) => {
                    setVerifyMsg(null)
                    if (onPassphraseChange) onPassphraseChange(e.target.value)
                  }}
                  placeholder={passphraseSet ? t('encryptionPassphraseKeep') : t('encryptionPassphrasePlaceholder')}
                  autoComplete="new-password"
                  spellCheck={false}
                />
                <button type="button" className="btn btn-secondary" onClick={handleVerify} disabled={!verify || busy}>
                  {t('encryptionPassphraseVerify')}
                </button>
              </div>
              {verifyMsg && (
                <div style={{ color: verifyMsg.ok ? 'var(--fg-1a7f37, #1a7f37)' : 'var(--fg-c62828, #c62828)', fontSize: '13px', fontWeight: 600, marginTop: '6px', wordBreak: 'break-word' }}>
                  {verifyMsg.text}
                </div>
              )}
              <div style={{ color: 'var(--fg-a06000, #a06000)', fontSize: '12px', marginTop: '4px' }}>{t('encryptionPassphraseRememberNote')}</div>
            </div>
          )}
        </div>
      )}
    </div>
  )
}