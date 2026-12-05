import RadioGroup from './RadioGroup'

// The Restore page's options (step 5): the same choices as salvanza-cli
// restore. Each detail on its own (ACLs, extended attributes, owners,
// permissions, times), "If a file already exists" as one choice with the
// kinds that may replace something under More options. An option that does
// nothing on this system is shown greyed with the reason, never hidden.
// Backend: gui/restore_choices.go RestoreSnapshotWith, pbscommon/restore_finish.go.

export const defaultRestoreOptions = () => ({
  overwrite: false,
  timestamps: true,
  verify: false, // re-read restored files and compare with the snapshot
  acls: true, // on, as salvanza-cli, the text window and the official client
  ads: true, // extended attributes; on Windows the alternate data streams and NTFS extended attributes
  owners: true,
  perms: true,
  kinds: { files: true, symlinks: true, hardlinks: true },
})

// restoreChoices turns the panel's state into pbscommon.RestoreChoices.
export function restoreChoices(o, inPlace) {
  const k = o.kinds || {}
  const replace = inPlace || o.overwrite
  return {
    ignore_acls: !o.acls,
    ignore_xattrs: !o.ads,
    ignore_ownership: !o.owners,
    ignore_permissions: !o.perms,
    no_times: !o.timestamps,
    overwrite: replace
      ? (inPlace ? { files: true, symlinks: true, hardlinks: true } : { files: !!k.files, symlinks: !!k.symlinks, hardlinks: !!k.hardlinks })
      : { files: false, symlinks: false, hardlinks: false },
  }
}

const row = { display: 'flex', alignItems: 'center', gap: '6px' }
const greyed = (off) => ({ ...row, opacity: off ? 0.5 : 1, cursor: off ? 'not-allowed' : 'pointer' })

function Check({ checked, onChange, disabled, title, children }) {
  return (
    <label style={greyed(disabled)} title={title}>
      <input type="checkbox" checked={checked} disabled={disabled} onChange={(e) => onChange(e.target.checked)} />
      {children}
    </label>
  )
}

export default function RestoreOptionsPanel({ t, tl, os, canSetOwners, isInPlace, value, onChange }) {
  const o = value
  const set = (patch) => onChange({ ...o, ...patch })
  const kinds = o.kinds || {}
  const setKind = (k, on) => set({ kinds: { ...kinds, [k]: on } })
  const windows = os === 'windows'
  const replace = isInPlace || o.overwrite
  const noKind = replace && !isInPlace && !kinds.files && !kinds.symlinks && !kinds.hardlinks

  const ownersOff = windows || !canSetOwners
  const ownersWhy = windows
    ? tl('optionOwnersWindows', 'On Windows the owner is part of the permissions: it comes back with Restore ACLs.')
    : tl('optionOwnersNotRoot', 'Owners can only be put back when the app runs as root (administrator).')
  const kindsWhy = isInPlace
    ? t('overwriteForcedInPlace')
    : (!o.overwrite ? tl('optionKindsNeedReplace', 'Choose "Replace it" above first.') : '')

  return (
    <div>
      <div style={{ marginBottom: '12px' }}>
        <div id="restore-if-exists" style={{ fontWeight: 600, marginBottom: '4px' }}>{tl('optionIfExists', 'If a file already exists')}</div>
        <div title={isInPlace ? t('overwriteForcedInPlace') : ''}>
          <RadioGroup
            name="restoreIfExists"
            labelId="restore-if-exists"
            value={replace ? 'replace' : 'keep'}
            disabled={isInPlace}
            onChange={(v) => set({ overwrite: v === 'replace' })}
            options={[
              { value: 'keep', label: tl('optionKeepExisting', 'Keep it (the restored copy is left out)') },
              { value: 'replace', label: tl('optionReplaceExisting', 'Replace it with the copy from the backup') },
            ]}
          />
        </div>
      </div>
      <div style={{ display: 'flex', flexWrap: 'wrap', gap: '12px', marginBottom: '12px' }}>
        <Check checked={o.timestamps} onChange={(v) => set({ timestamps: v })}>
          {t('optionTimestamps')}
        </Check>
        <Check checked={o.verify} onChange={(v) => set({ verify: v })}
          title={tl('optionVerifyHint', 'After restoring, re-read every restored file and compare it with the snapshot. Takes extra time; mismatches are reported, nothing is deleted.')}>
          {tl('optionVerify', 'Verify after restore')}
        </Check>
        <Check checked={o.acls} onChange={(v) => set({ acls: v })}
          title={tl('optionACLsOnlyHint', 'Windows: the owner, group and permissions (DACL). Linux: POSIX ACLs, default ACLs included. macOS: the ACL. Restoring onto another computer, the ACLs may name users and groups it does not have: untick to give the files the permissions of the folder they go into.')}>
          {tl('optionACLsOnly', 'Restore ACLs')}
        </Check>
        <Check checked={o.ads} onChange={(v) => set({ ads: v })}
          title={windows ? t('optionStreamsHint') : tl('optionXattrsHint', 'Extended attributes such as the SELinux label or the macOS quarantine mark. File capabilities are always put back.')}>
          {windows ? t('optionStreams') : tl('optionXattrs', 'Restore extended attributes')}
        </Check>
        <Check checked={o.perms} onChange={(v) => set({ perms: v })}
          title={windows
            ? tl('optionPermsHintWindows', 'The Read-only, Hidden, System and Archive attributes. Off, files keep the attributes a new file gets.')
            : tl('optionPermsHint', 'The permission bits (and on macOS the file flags). Off, files and folders get the mode a new one gets here.')}>
          {windows ? tl('optionAttrsWindows', 'Restore file attributes') : tl('optionPerms', 'Restore permissions')}
        </Check>
        <Check checked={ownersOff ? false : o.owners} disabled={ownersOff} onChange={(v) => set({ owners: v })}
          title={ownersOff ? ownersWhy : tl('optionOwnersHint', 'The recorded owner and group of each file and folder.')}>
          {tl('optionOwners', 'Restore owners')}
          {ownersOff && <span style={{ fontSize: '11px', color: 'var(--fg-64748b, #64748b)' }}>({windows ? tl('optionOwnersWindowsShort', 'with ACLs on Windows') : tl('optionOwnersNotRootShort', 'needs root')})</span>}
        </Check>
      </div>
      <details style={{ marginBottom: '12px' }}>
        <summary style={{ cursor: 'pointer' }}>{tl('restoreMoreOptions', 'More options')}</summary>
        <div style={{ marginTop: '8px', paddingLeft: '4px' }}>
          <div style={{ marginBottom: '4px' }}>{tl('optionReplaceKinds', 'When replacing, the backup\'s copy may replace what is there when it is:')}</div>
          <div style={{ display: 'flex', flexWrap: 'wrap', gap: '12px' }} title={kindsWhy}>
            <Check checked={isInPlace || (replace && !!kinds.files)} disabled={!o.overwrite || isInPlace} onChange={(v) => setKind('files', v)}>
              {tl('optionKindFiles', 'A file')}
            </Check>
            <Check checked={isInPlace || (replace && !!kinds.symlinks)} disabled={!o.overwrite || isInPlace} onChange={(v) => setKind('symlinks', v)}>
              {tl('optionKindSymlinks', 'A symbolic link')}
            </Check>
            <Check checked={isInPlace || (replace && !!kinds.hardlinks)} disabled={!o.overwrite || isInPlace} onChange={(v) => setKind('hardlinks', v)}>
              {tl('optionKindHardlinks', 'A hard link')}
            </Check>
          </div>
          {kindsWhy && <div style={{ fontSize: '12px', color: 'var(--fg-64748b, #64748b)', marginTop: '4px' }}>{kindsWhy}</div>}
          {noKind && <div style={{ fontSize: '12px', color: 'var(--fg-b45309, #b45309)', marginTop: '4px' }}>{tl('optionNoKind', 'No kind ticked: nothing already there will be replaced.')}</div>}
        </div>
      </details>
    </div>
  )
}
