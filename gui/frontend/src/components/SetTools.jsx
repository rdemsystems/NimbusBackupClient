import { useState, useEffect, useMemo, useRef } from 'react'
import RadioGroup from './RadioGroup'
import Icon, { IconText } from './Icon'
import RenamedList from './RenamedList'
import { askConfirm } from './ConfirmDialog'
import { WizardSteps, WizardSummary, WizardNav } from './WizardSteps.jsx'
import { openSteps, clampStep, undeleteReached, rollbackReached } from './stepRules.mjs'
import { ListPagerBar, ListPagerFoot, useListShow } from './ListPager.jsx'
import { newestFirst, pageSize, pageItems, pageOf, unixFromLocal } from './listPaging.mjs'
import { WEB_NEEDS_ADMIN } from '../webAccess'
import { RunFoldersChoice, useRunFolderGuard, useRunFolderUnlock, runFoldersAsk } from './RunFolders.jsx'
import { folderLines } from './runFolders.mjs'

// Undelete and Roll back pages (side menu) and the Run as Service section of
// Preferences > Advanced. Backend: gui/undelete_rollback.go,
// gui/service_control_windows.go. Helpers that live in App.jsx (formatting,
// WaitBar, Wails bindings) come in through the `ui` prop.

const fileKey = (f) => f.folder + '\u0000' + f.path

function fmtDate(unix) {
  if (!unix) return ''
  return new Date(unix * 1000).toLocaleString(undefined, { weekday: 'short', day: '2-digit', month: '2-digit', year: 'numeric', hour: '2-digit', minute: '2-digit' })
}

// Scan progress from the backend's setscan:progress events, as one line.
// Subscribed for the page's whole life: the first event can arrive before a
// re-render would have subscribed. Lines arriving while idle are ignored.
// Also returns how far through the current step it is (0..1), or null when
// the step has no count.
function useScanProgress(ui, active) {
  const [line, setLine] = useState('')
  const [fraction, setFraction] = useState(null)
  useEffect(() => {
    if (!ui.EventsOn) return undefined
    const off = ui.EventsOn('setscan:progress', (d) => {
      const tl = ui.tl
      const done = d.done || 0
      const total = d.total || 0
      const num = (n) => n.toLocaleString()
      switch (d.phase) {
        case 'snapshots':
          setLine(tl('scanPhaseSnapshots', 'Listing the set\'s snapshots...')); setFraction(null); break
        case 'index':
          setLine(tl('scanPhaseIndex', 'Reading the file list of snapshot {n} of {total}').replace('{n}', done + 1).replace('{total}', total || 1))
          setFraction(total > 0 ? done / total : null); break
        case 'walk':
          // total is what the newest backup had there: an estimate.
          setLine(total > 0
            ? tl('scanPhaseWalkCount', 'Reading the folder {folder}: {n} of about {total} files and folders').replace('{folder}', d.detail || '').replace('{n}', num(done)).replace('{total}', num(total))
            : tl('scanPhaseWalkSoFar', 'Reading the folder {folder}: {n} files and folders so far').replace('{folder}', d.detail || '').replace('{n}', num(done)))
          setFraction(total > 0 ? Math.min(1, done / total) : null); break
        case 'compare':
          setLine(tl('scanPhaseCompare', 'Comparing...')); setFraction(null); break
        default:
          setLine(''); setFraction(null)
      }
    })
    return () => { if (typeof off === 'function') off() }
  }, [])
  return [active ? line : '', setLine, active ? fraction : null]
}

// useReportBusy tells App when the page is busy with something of its own
// (listing, comparing, an Undo), so choosing it in the sidebar then only
// shows it instead of starting it afresh.
function useReportBusy(onBusy, tab, busy) {
  useEffect(() => {
    if (onBusy) onBusy(tab, busy)
  }, [onBusy, tab, busy])
  useEffect(() => () => { if (onBusy) onBusy(tab, false) }, [onBusy, tab])
}

// NotOpenedNote names the set folders the logged in user could not open (a
// network share only the saved backup login reaches, say), and the usual cure.
function NotOpenedNote({ tl, folders, text, style }) {
  if (!folders || folders.length === 0) return null
  const onWindows = typeof navigator !== 'undefined' && /Windows/i.test(navigator.userAgent || '')
  const hint = onWindows
    ? tl('notOpenedHintWin', 'If it is a network share, open it once in File Explorer, then try again.')
    : tl('notOpenedHintLinux', 'If it is a network share, open it once in the file manager, then try again.')
  return (
    <div className="info-box" style={{marginBottom: '8px', overflowWrap: 'anywhere', ...style}}>
      <Icon name="warning" /> {text.replace('{folders}', folders.join(', '))} {hint}
    </div>
  )
}

export function SetPicker({ ui, jobs, value, onChange }) {
  const { tl } = ui
  // Machine sets too: their folders for Undelete and Roll back are read
  // from the disk images (NTFS on Windows, ext4 or XFS on Linux).
  const sets = jobs || []
  const folders = (j) => j.backupType === 'machine'
    ? ((j.imageFolders && j.imageFolders.length > 0) ? j.imageFolders : [tl('setPickerMachineDefault', 'your Desktop, Documents, Pictures...')])
    : (j.backupDirs || [])
  const describe = (j) => (j.backupType === 'machine' ? `${tl('setPickerMachine', 'machine')}: ` : '') + folders(j).join(', ')
  // The open list is as wide as its longest entry and Windows draws it past
  // the window's edge, so an entry shows the first folder and how many more,
  // cut short if still long; the chosen set's folders are listed in full
  // under the list.
  const short = (j) => {
    const f = folders(j)
    let s = (j.backupType === 'machine' ? `${tl('setPickerMachine', 'machine')}: ` : '') + (f[0] || '')
    if (f.length > 1) s += ` +${f.length - 1}`
    const label = `${j.name} (${s})`
    return label.length > 90 ? label.slice(0, 89) + '…' : label
  }
  const chosen = sets.find(j => j.id === value)
  return (
    <div className="form-group">
      <label htmlFor={`setpick-${ui.idSuffix || ''}`}>{tl('setPickerLabel', 'Backup Set')}</label>
      {/* With none, the list itself says so, highlighted, and how to get
          one follows under it (a small grey line was missed). */}
      <select id={`setpick-${ui.idSuffix || ''}`} value={value || ''} onChange={(e) => onChange(e.target.value)} disabled={sets.length === 0}
        aria-describedby={sets.length === 0 ? `setpick-none-${ui.idSuffix || ''}` : undefined}
        style={sets.length === 0 ? {backgroundColor: 'var(--bg-fff3cd, #fff3cd)', borderColor: 'var(--bd-ffc107, #ffc107)', color: 'var(--fg-1f2937, #1f2937)', fontWeight: 600, opacity: 1, cursor: 'default'} : undefined}>
        <option value="">{sets.length === 0 ? tl('setPickerNoneTitle', 'No Backup Set exists on this computer yet.') : tl('setPickerChooseAny', 'Choose a Backup Set...')}</option>
        {sets.map(j => (
          <option key={j.id} value={j.id} title={`${j.name} (${describe(j)})`}>{short(j)}</option>
        ))}
      </select>
      {sets.length === 0 && (
        <div id={`setpick-none-${ui.idSuffix || ''}`} style={{fontSize: '13px', marginTop: '6px', display: 'flex', gap: '10px', alignItems: 'center', flexWrap: 'wrap'}}>
          <span>{tl('setPickerNoneHow', "Create a Backup Set in order to use this feature: it works by comparing the disk with that set's backups. One-off backups cannot be used here.")}</span>
          {ui.goToBackup && (
            <button type="button" className="btn btn-secondary" style={{margin: 0}} onClick={ui.goToBackup}>
              {tl('setPickerGoBackup', 'Go to the Backup page')}
            </button>
          )}
        </div>
      )}
      {chosen && (
        <p style={{fontSize: '13px', color: 'var(--fg-718096, #718096)', marginTop: '6px', overflowWrap: 'anywhere'}}>{describe(chosen)}</p>
      )}
    </div>
  )
}

// ---- Undelete -------------------------------------------------------------

function buildTree(files) {
  const roots = new Map()
  for (const f of files) {
    let root = roots.get(f.folder)
    if (!root) {
      root = { key: f.folder, name: f.folder, dirs: new Map(), files: [], count: 0, size: 0 }
      roots.set(f.folder, root)
    }
    let node = root
    root.count++; root.size += f.size
    const parts = f.path.split('/')
    for (let i = 0; i < parts.length - 1; i++) {
      let child = node.dirs.get(parts[i])
      if (!child) {
        child = { key: node.key + '/' + parts[i], name: parts[i], dirs: new Map(), files: [], count: 0, size: 0 }
        node.dirs.set(parts[i], child)
      }
      child.count++; child.size += f.size
      node = child
    }
    node.files.push(f)
  }
  return [...roots.values()]
}

function nodeFiles(node, out = []) {
  out.push(...node.files)
  for (const c of node.dirs.values()) nodeFiles(c, out)
  return out
}

function TreeNode({ ui, node, depth, expanded, toggleExpand, selected, setSelected }) {
  const { tl, formatBytesDual } = ui
  const all = useMemo(() => nodeFiles(node), [node])
  const n = all.filter(f => selected.has(fileKey(f))).length
  const boxRef = useRef(null)
  useEffect(() => { if (boxRef.current) boxRef.current.indeterminate = n > 0 && n < all.length }, [n, all.length])
  const open = expanded.has(node.key)
  const toggleAll = () => {
    const next = new Set(selected)
    if (n === all.length) all.forEach(f => next.delete(fileKey(f)))
    else all.forEach(f => next.add(fileKey(f)))
    setSelected(next)
  }
  return (
    <div>
      <div style={{display: 'flex', alignItems: 'center', gap: '6px', padding: '3px 0', paddingLeft: depth * 18}}>
        <input ref={boxRef} type="checkbox" checked={n === all.length && all.length > 0} onChange={toggleAll} style={{width: 'auto', margin: 0}} aria-label={node.name} />
        <button type="button" className="tree-toggle" onClick={() => toggleExpand(node.key)} aria-expanded={open}
          style={{background: 'none', border: 'none', padding: 0, cursor: 'pointer', fontWeight: 600, color: 'var(--fg-2d3748, #2d3748)', textAlign: 'left'}}>
          <Icon name={open ? 'chevronDown' : 'chevronRight'} size="14px" /> <Icon name="folder" /> {node.name}
        </button>
        <span style={{fontSize: '12px', color: 'var(--fg-718096, #718096)'}}>
          {tl('undeleteNodeCount', '{n} files, {size}').replace('{n}', node.count.toLocaleString()).replace('{size}', formatBytesDual(node.size))}
        </span>
      </div>
      {open && (
        <>
          {[...node.dirs.values()].sort((a, b) => a.name.localeCompare(b.name)).map(c => (
            <TreeNode key={c.key} ui={ui} node={c} depth={depth + 1} expanded={expanded} toggleExpand={toggleExpand} selected={selected} setSelected={setSelected} />
          ))}
          {node.files.slice().sort((a, b) => a.path.localeCompare(b.path)).map(f => {
            const k = fileKey(f)
            const name = f.path.split('/').pop()
            return (
              <label key={k} style={{display: 'flex', alignItems: 'baseline', gap: '6px', padding: '2px 0', paddingLeft: (depth + 1) * 18, fontWeight: 'normal', margin: 0, cursor: 'pointer'}}>
                <input type="checkbox" checked={selected.has(k)} style={{width: 'auto', margin: 0}}
                  onChange={() => { const next = new Set(selected); if (next.has(k)) next.delete(k); else next.add(k); setSelected(next) }} />
                <span style={{fontFamily: 'Consolas, monospace', fontSize: '12px'}}>{name}</span>
                <span style={{fontSize: '12px', color: 'var(--fg-718096, #718096)'}}>
                  {formatBytesDual(f.size)} · {f.goneByUnix
                    ? tl('undeleteGoneBetween', 'deleted between {a} and {b}').replace('{a}', fmtDate(f.snapshotUnix)).replace('{b}', fmtDate(f.goneByUnix))
                    : tl('undeleteGoneSince', 'deleted since {a}').replace('{a}', fmtDate(f.snapshotUnix))}
                </span>
                {f.movedTo && (
                  <span style={{fontSize: '12px', color: 'var(--fg-a06000, #a06000)'}}>
                    {tl('undeleteMovedTo', 'probably moved to {path}').replace('{path}', f.movedTo)}
                  </span>
                )}
                {f.link && (
                  <span style={{fontSize: '12px', color: 'var(--fg-a06000, #a06000)'}}>
                    <Icon name="warning" /> {tl('undeleteLinkTag', 'a link is on the way: {path}').replace('{path}', f.link)}
                  </span>
                )}
              </label>
            )
          })}
        </>
      )}
    </div>
  )
}

export function UndeletePage({ ui, jobs, jobId, setJobId, restoreLoading, onStarted, restoreCard, lastResult, onBusy }) {
  const { t, tl, formatBytesDual, WaitBar } = ui
  const [days, setDays] = useState('0')
  const [scan, setScan] = useState(null)
  const [scanning, setScanning] = useState(null) // start time while scanning
  const [stale, setStale] = useState(false)
  const [error, setError] = useState('')
  const [filter, setFilter] = useState('')
  const [selected, setSelected] = useState(new Set())
  const [expanded, setExpanded] = useState(new Set())
  const [dest, setDest] = useState('original')
  const [destPath, setDestPath] = useState('')
  const [verify, setVerify] = useState(true)
  const [step, setStep] = useState(1) // 1 Set, 2 Deleted files, 3 Destination and undelete
  const [progressLine, setProgressLine, progressFraction] = useScanProgress(ui, !!scanning)
  const [, tick] = useState(0)
  // Only these folders (RunFolders.jsx): for this run only, never saved.
  const [runMode, setRunMode] = useState('set')
  const [runText, setRunText] = useState('')
  const [runCheck, setRunCheck] = useState(null)
  const [askGuard, guardDialog] = useRunFolderGuard()
  const [unlock, unlockDialog] = useRunFolderUnlock()
  const job = (jobs || []).find(j => j.id === jobId)
  const runFolders = job && job.backupType === 'machine' && runMode === 'only' ? folderLines(runText) : []
  const runNeedsFolders = runMode === 'only' && !!job && job.backupType === 'machine' && runFolders.length === 0

  useEffect(() => {
    if (!scanning) return undefined
    const id = setInterval(() => tick(n => n + 1), 1000)
    return () => clearInterval(id)
  }, [scanning])
  useEffect(() => { setScan(null); setSelected(new Set()); setError(''); setRunCheck(null) }, [jobId])
  const changeRun = (mode, text) => { setRunMode(mode); setRunText(text); setScan(null); setSelected(new Set()); setRunCheck(null) }
  useReportBusy(onBusy, 'undelete', !!scanning)
  useEffect(() => {
    if (!ui.EventsOn) return undefined
    const off = ui.EventsOn('restore:complete', (d) => { if (d && d.kind === 'undelete') setStale(true) })
    return () => { if (typeof off === 'function') off() }
  }, [])

  const runScan = async () => {
    if (!jobId) return
    setError(''); setScan(null); setSelected(new Set()); setStale(false); setProgressLine('')
    setScanning(Date.now())
    try {
      let res
      if (runFolders.length > 0) {
        // What each folder is, for the warnings before the run starts, and
        // through the background service the password for them, once.
        const chk = await ui.CheckRunFolders(jobId, runFolders)
        const paths = chk.folders.map(f => f.path)
        if (!(await unlock({ ui, check: chk, jobId, folders: paths }))) return
        setRunCheck(chk)
        res = await ui.ScanUndeleteIn(jobId, parseInt(days, 10), paths)
      } else {
        setRunCheck(null)
        res = await ui.ScanUndelete(jobId, parseInt(days, 10))
      }
      setScan(res)
      const files = res.files || []
      setSelected(new Set(files.filter(f => !f.movedTo).map(fileKey)))
      const exp = new Set([...new Set(files.map(f => f.folder))])
      if (files.length <= 200) buildTree(files).forEach(function walk(n) { exp.add(n.key); n.dirs.forEach(walk) })
      setExpanded(exp)
      setStep(2)
    } catch (err) {
      setError(String(err))
    } finally {
      setScanning(null)
    }
  }

  const visible = useMemo(() => {
    const files = (scan && scan.files) || []
    const q = filter.trim().toLowerCase()
    return q ? files.filter(f => (f.folder + '/' + f.path).toLowerCase().includes(q)) : files
  }, [scan, filter])
  const tree = useMemo(() => buildTree(visible), [visible])
  const chosen = useMemo(() => ((scan && scan.files) || []).filter(f => selected.has(fileKey(f))), [scan, selected])
  const chosenSize = chosen.reduce((s, f) => s + f.size, 0)
  // Put back where they were, the chosen files with a symbolic link or
  // junction on the way or in their place are not restored (f.link).
  const chosenLinked = dest === 'original' ? chosen.filter(f => f.link).length : 0
  const linkedNote = tl('undeleteConfirmLinked', '{n} of them are not restored, as a symbolic link or junction is on the way to them or in their place.').replace('{n}', chosenLinked.toLocaleString())
  const chosenText = tl('undeleteChosen', '{n} files selected, {size}').replace('{n}', chosen.length.toLocaleString()).replace('{size}', formatBytesDual(chosenSize))
  const toggleExpand = (k) => { const next = new Set(expanded); if (next.has(k)) next.delete(k); else next.add(k); setExpanded(next) }

  // The steps open in turn (stepRules.mjs); a new set or look-back clears
  // the scan, so the page goes back to step 1.
  const open = openSteps(undeleteReached({ scanned: !!scan && !scanning, files: chosen.length }))
  const openKey = open.join()
  useEffect(() => {
    const s = clampStep(step, open)
    if (s !== step) setStep(s)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [step, openKey])

  // What the next undelete would do. Once an undelete of exactly that has
  // finished, the button says Completed and is greyed; a change of files or
  // destination makes it Undelete again.
  const ranRef = useRef('')
  const runKey = runCheck ? runCheck.folders.map(f => f.path).join('\n') : ''
  const choiceKey = useMemo(() => JSON.stringify([jobId, chosen.map(fileKey).sort(), dest, dest === 'other' ? destPath : '', verify, runKey]),
    [jobId, chosen, dest, destPath, verify, runKey])
  const done = !!lastResult && lastResult.type === 'success' && !restoreLoading && ranRef.current === choiceKey

  const start = async () => {
    if (chosen.length === 0) return
    if (dest === 'other' && !destPath) { setError(t('destinationRequired')); return }
    const msg = (dest === 'original'
      ? tl('undeleteConfirmOriginal', 'Put {n} files ({size}) back where they were? Files that exist again at those places are left alone.')
      : tl('undeleteConfirmOther', 'Restore {n} files ({size}) to {path}?').replace('{path}', destPath))
      .replace('{n}', chosen.length.toLocaleString()).replace('{size}', formatBytesDual(chosenSize))
      + (chosenLinked > 0 ? ' ' + linkedNote : '')
    const title = tl('dlgUndeleteTitle', 'Restore deleted files?')
    const confirmLabel = tl('dlgRestoreBtn', 'Restore')
    // Only these folders: a drive's root needs the warning and the password
    // again first (RunFolders.jsx); the backend checks it again.
    let run = null
    if (runCheck) {
      run = await runFoldersAsk({ ui, ask: askGuard, askConfirm, kind: 'undelete', check: runCheck, folders: runCheck.folders.map(f => f.path), title, message: msg, confirmLabel })
      if (!run) return
    } else if (!(await askConfirm({ title, message: msg, confirmLabel }))) return
    setError('')
    ranRef.current = choiceKey
    const items = chosen.map(f => ({ archive: f.archive, path: f.path, snapshotUnix: f.snapshotUnix }))
    const to = dest === 'original' ? '' : destPath
    try {
      onStarted()
      // The run's id: Stop on the restore card stops this run (App.jsx).
      ui.onRunStarted?.(await (run ? ui.StartUndeleteIn(jobId, items, to, verify, run) : ui.StartUndelete(jobId, items, to, verify)))
    } catch (err) {
      ui.onStartFailed(String(err))
    }
  }

  const lookBackLabel = { '0': tl('undeleteLatest', 'Latest backup'), '7': tl('undeleteDays7', 'Last 7 days'), '30': tl('undeleteDays30', 'Last 30 days') }[days]
  const setName = ((jobs || []).find(j => j.id === jobId) || {}).name || ''
  const errorBox = error && <div className="info-box" style={{borderColor: 'var(--bd-e53e3e, #e53e3e)', color: 'var(--fg-c53030, #c53030)', margin: '0 0 12px'}}><Icon name="cross" /> {error}</div>

  return (
    <div className="card">
      <h2 style={{marginTop: 0}}>{tl('undeleteTitle', 'Undelete')}</h2>
      <p style={{marginTop: 0, color: 'var(--fg-4a5568, #4a5568)', fontSize: '14px'}}>
        {tl('undeleteIntro', 'Finds files that are in a Backup Set\'s backups but no longer on disk, and puts them back. Only folder listings are read; no file is opened.')}
      </p>
      {restoreCard}
      <WizardSteps
        label={tl('wizUndeleteSteps', 'Undelete steps')}
        current={step}
        onSelect={setStep}
        steps={[
          { label: tl('wizStepSet', 'Set'), open: open[0] },
          { label: tl('wizStepDeleted', 'Deleted files'), open: open[1], need: tl('wizNeedScan', 'Find the deleted files first') },
          { label: tl('wizStepDestUndelete', 'Destination and undelete'), open: open[2], need: tl('wizNeedFiles', 'Choose the files first') },
        ]}
      />

      {step === 1 && (<>
      <div className="wiz-panel">
        <h3>{tl('wizWhichMissing', 'Which files went missing?')}</h3>
        <SetPicker ui={{...ui, idSuffix: 'undelete'}} jobs={jobs} value={jobId} onChange={setJobId} />
        <div className="form-group" style={{marginBottom: 0}}>
          <label id="undelete-days-label">{tl('undeleteLookBack', 'Look back')}</label>
          <RadioGroup name="undelete-days" labelId="undelete-days-label" value={days} onChange={(v) => { setDays(v); setScan(null); setSelected(new Set()) }} disabled={!!scanning}
            options={[
              { value: '0', label: tl('undeleteLatest', 'Latest backup') },
              { value: '7', label: tl('undeleteDays7', 'Last 7 days') },
              { value: '30', label: tl('undeleteDays30', 'Last 30 days') },
            ]} />
        </div>
        <RunFoldersChoice ui={ui} idSuffix="undelete" job={job} mode={runMode} onMode={(m) => changeRun(m, runText)}
          text={runText} onText={(v) => changeRun(runMode, v)} disabled={!!scanning} />
      </div>
      {errorBox}
      <WizardNav
        extra={scanning && <button className="btn btn-secondary" onClick={() => ui.CancelSetScan()}>{t('cancel') !== 'cancel' ? t('cancel') : 'Cancel'}</button>}
        next={{
          label: tl('undeleteFind', 'Find deleted files'),
          onClick: runScan,
          disabled: !jobId || !!scanning || restoreLoading || runNeedsFolders,
          title: !jobId ? tl('wizNeedSet', 'Choose a set first') : runNeedsFolders ? tl('runFoldersNeedOne', 'Give at least one folder, one per line.') : undefined,
        }}
      />
      {scanning && <WaitBar label={progressLine || tl('undeleteScanning', 'Looking for deleted files...')} startedAt={scanning} fraction={progressFraction}
        slowHint={tl('undeleteSlowHint', 'A large set takes a few minutes: every folder is listed, and each snapshot\'s file list is read once and kept on this computer.')} />}
      </>)}

      {step >= 2 && scan && (
        <div>
          <WizardSummary
            items={[
              [tl('wizStepSet', 'Set'), setName],
              [tl('undeleteLookBack', 'Look back'), lookBackLabel],
              ...(runCheck ? [[tl('runFoldersOnly', 'Only these folders'), runCheck.folders.map(f => f.path).join(', ')]] : []),
            ]}
            action={{ label: tl('wizChange', 'Change'), onClick: () => setStep(1) }}
          />
          {errorBox}
          {step === 2 && (<>
          <div className="wiz-panel">
          <div style={{fontSize: '14px', marginBottom: '8px'}}>
            <strong>
              {(scan.files || []).length === 0
                ? tl('undeleteNone', 'Nothing is missing: every file in the checked backups is on disk.')
                : tl('undeleteFound', '{n} files ({size}) are in the backups but not on disk.').replace('{n}', (scan.files || []).length.toLocaleString()).replace('{size}', formatBytesDual((scan.files || []).reduce((s, f) => s + f.size, 0)))}
            </strong>
            <span style={{color: 'var(--fg-718096, #718096)'}}> {scan.snapshotsChecked === 1
              ? tl('undeleteChecked1', 'Checked the backup of {a}.').replace('{a}', fmtDate(scan.newestUnix))
              : tl('undeleteCheckedN', 'Checked {n} backups, {a} to {b}.').replace('{n}', scan.snapshotsChecked).replace('{a}', fmtDate(scan.oldestUnix)).replace('{b}', fmtDate(scan.newestUnix))}</span>
          </div>
          {stale && <div className="info-box" style={{marginBottom: '8px'}}><Icon name="info" /> {tl('undeleteStale', 'These results are from before the last undelete. Find deleted files again to refresh them.')}</div>}
          {scan.unknown > 0 && (
            <div className="info-box" style={{marginBottom: '8px'}}>
              <Icon name="warning" /> {tl('undeleteUnknown', '{n} files are under folders that could not be read now, so they are not listed:').replace('{n}', scan.unknown)} {(scan.unreadableFolders || []).slice(0, 5).join(', ')}
            </div>
          )}
          <NotOpenedNote tl={tl} folders={scan.notOpened} text={tl('undeleteNotOpened', "Couldn't open {folders} as the logged in user, so nothing there was checked.")} />
          {scan.linkCount > 0 && (
            <div className="info-box" style={{marginBottom: '8px', backgroundColor: 'var(--bg-fff3cd, #fff3cd)', borderColor: 'var(--bd-ffc107, #ffc107)', color: 'var(--fg-1f2937, #1f2937)', overflowWrap: 'anywhere'}}>
              <Icon name="warning" /> {tl('undeleteLinked', '{n} of these files ({size}) have a symbolic link or junction on the way to them or in their place ({links}). Put back where they were, they are not restored; restored to another folder, they are.')
                .replace('{n}', scan.linkCount.toLocaleString()).replace('{size}', formatBytesDual(scan.linkBytes || 0)).replace('{links}', (scan.links || []).join(', '))}
            </div>
          )}
          {(scan.files || []).length > 0 && (
            <>
              <div style={{display: 'flex', gap: '10px', alignItems: 'center', flexWrap: 'wrap', marginBottom: '8px'}}>
                <input type="search" value={filter} onChange={(e) => setFilter(e.target.value)} placeholder={tl('undeleteFilter', 'Filter by name or folder')} aria-label={tl('undeleteFilter', 'Filter by name or folder')} style={{maxWidth: '320px'}} />
                <button className="btn btn-secondary" onClick={() => { const next = new Set(selected); visible.forEach(f => next.add(fileKey(f))); setSelected(next) }}>{tl('selectAllShown', 'Select all shown')}</button>
                <button className="btn btn-secondary" onClick={() => { const next = new Set(selected); visible.forEach(f => next.delete(fileKey(f))); setSelected(next) }}>{tl('selectNoneShown', 'Clear shown')}</button>
              </div>
              <div style={{maxHeight: '420px', overflow: 'auto', border: '1px solid var(--bd-e2e8f0, #e2e8f0)', borderRadius: '6px', padding: '8px', background: 'var(--bg-ffffff, #fff)'}}>
                {tree.map(n => (
                  <TreeNode key={n.key} ui={ui} node={n} depth={0} expanded={expanded} toggleExpand={toggleExpand} selected={selected} setSelected={setSelected} />
                ))}
              </div>
              <p style={{fontSize: '13px', fontWeight: 600, margin: '8px 0 0'}}>{chosenText}</p>
            </>
          )}
          </div>
          <WizardNav
            back={{ label: tl('wizBack', 'Back'), onClick: () => setStep(1) }}
            next={{
              label: tl('wizNextDestination', 'Next: destination'),
              onClick: () => setStep(3),
              disabled: !open[2],
              title: open[2] ? undefined : tl('wizNeedFiles', 'Choose the files first'),
            }}
          />
          </>)}

          {step === 3 && (<>
          <div className="wiz-panel">
            <h3>{tl('wizWhereThey', 'Where should they go?')}</h3>
            <div className="form-group">
              <label id="undelete-dest-label">{tl('undeleteRestoreTo', 'Restore to')}</label>
              <RadioGroup name="undelete-dest" labelId="undelete-dest-label" value={dest} onChange={setDest}
                options={[
                  { value: 'original', label: tl('undeleteToOriginal', 'Where they were') },
                  { value: 'other', label: tl('undeleteToOther', 'Another folder') },
                ]} />
              {dest === 'other' && (
                <div style={{display: 'flex', gap: '8px', marginTop: '8px'}}>
                  <input type="text" value={destPath} onChange={(e) => setDestPath(e.target.value)} placeholder={ui.os === 'linux' ? '/home/name/Recovered' : 'D:\\Recovered'} aria-label={tl('undeleteDestFolder', 'Destination folder')} />
                  <button className="btn btn-secondary" onClick={async () => { try { const d = ui.pickDestFolder ? await ui.pickDestFolder(destPath) : await ui.OpenRestoreDestDialog(); if (d) setDestPath(d) } catch (e) { setError(String(e)) } }}>{t('browse') !== 'browse' ? t('browse') : 'Browse...'}</button>
                </div>
              )}
            </div>
            <label style={{display: 'flex', alignItems: 'center', gap: '6px', fontWeight: 'normal'}}>
              <input type="checkbox" checked={verify} onChange={(e) => setVerify(e.target.checked)} style={{width: 'auto', margin: 0}} />
              {tl('verifyAfterRestore', 'Verify after restore')}
            </label>
            <h3 style={{margin: '16px 0 0'}}>{tl('wizReadyUndelete', 'Ready to undelete')}</h3>
            <dl className="wiz-sum-list">
              <dt>{tl('wizStepSet', 'Set')}</dt><dd>{setName}</dd>
              {runCheck && <><dt>{tl('runFoldersOnly', 'Only these folders')}</dt><dd>{runCheck.folders.map(f => f.path).join(', ')}</dd></>}
              <dt>{tl('wizFiles', 'Files')}</dt><dd>{chosenText}</dd>
              <dt>{tl('wizDestination', 'Destination')}</dt>
              <dd>{dest === 'original' ? tl('undeleteToOriginal', 'Where they were') : (destPath || '?')}</dd>
            </dl>
            {chosenLinked > 0 && (
              <div className="info-box" style={{marginTop: '10px', marginBottom: 0, backgroundColor: 'var(--bg-fff3cd, #fff3cd)', borderColor: 'var(--bd-ffc107, #ffc107)', color: 'var(--fg-1f2937, #1f2937)'}}>
                <Icon name="warning" /> {linkedNote}
              </div>
            )}
          </div>
          {lastResult && !restoreLoading && <div className={`status ${lastResult.type} visible wiz-result`}><IconText text={lastResult.message} type={lastResult.type} typeIcon /></div>}
          {lastResult && !restoreLoading && <RenamedList count={lastResult.renamed} list={lastResult.renamedList} />}
          <WizardNav
            back={{ label: tl('wizBack', 'Back'), onClick: () => setStep(2) }}
            extra={lastResult && !restoreLoading && (
              <button className="btn btn-secondary" onClick={runScan} disabled={!!scanning}>{tl('undeleteFind', 'Find deleted files')}</button>
            )}
            next={(
              <button className="btn btn-primary" onClick={start} disabled={done || chosen.length === 0 || restoreLoading || (dest === 'other' && !destPath) || !!WEB_NEEDS_ADMIN}
                title={WEB_NEEDS_ADMIN || (done ? tl('wizCompletedHint', 'Done. Change a choice to run it again.') : undefined)}>
                {done
                  ? <><Icon name="check" /> {tl('wizCompleted', 'Completed')}</>
                  : tl('undeleteStart', 'Undelete {n} files ({size})').replace('{n}', chosen.length.toLocaleString()).replace('{size}', formatBytesDual(chosenSize))}
              </button>
            )}
          />
          </>)}
        </div>
      )}
      {guardDialog}
      {unlockDialog}
    </div>
  )
}

// ---- Roll back --------------------------------------------------------------

function ItemList({ ui, items, total, live }) {
  const { tl, formatBytesDual } = ui
  if (!items || items.length === 0) return null
  return (
    <div style={{maxHeight: '240px', overflow: 'auto', fontFamily: 'Consolas, monospace', fontSize: '12px', background: 'var(--bg-ffffff, #fff)', border: '1px solid var(--bd-e2e8f0, #e2e8f0)', borderRadius: '6px', padding: '6px 8px', marginTop: '6px'}}>
      {items.map((it, i) => (
        <div key={i} style={{whiteSpace: 'nowrap'}}>
          {it.folder}{it.folder.endsWith('\\') || it.folder.endsWith('/') ? '' : '\\'}{it.path.replace(/\//g, '\\')}
          <span style={{color: 'var(--fg-718096, #718096)'}}> · {formatBytesDual(it.size)}{live ? ` (${tl('rollbackNowSize', 'now {size}').replace('{size}', formatBytesDual(it.liveSize))})` : ''}</span>
        </div>
      ))}
      {total > items.length && <div style={{color: 'var(--fg-718096, #718096)'}}>{tl('rollbackMore', '... and {n} more').replace('{n}', (total - items.length).toLocaleString())}</div>}
    </div>
  )
}

export function RollbackPage({ ui, jobs, jobId, setJobId, restoreLoading, onStarted, restoreCard, lastResult, onBusy }) {
  const { t, tl, formatBytesDual, WaitBar } = ui
  const [snaps, setSnaps] = useState(null)
  const [loadingSnaps, setLoadingSnaps] = useState(null)
  const [snapUnix, setSnapUnix] = useState(0)
  const [atTime, setAtTime] = useState('')
  const [preview, setPreview] = useState(null)
  const [previewing, setPreviewing] = useState(null)
  const [policy, setPolicy] = useState('replace')
  const [backupFirst, setBackupFirst] = useState(true)
  const [verify, setVerify] = useState(true)
  const [confirmText, setConfirmText] = useState('')
  const [error, setError] = useState('')
  const [records, setRecords] = useState([])
  const [busyRecord, setBusyRecord] = useState('')
  const [step, setStep] = useState(1) // 1 Set, 2 Backup, 3 Changes, 4 Roll back
  const [progressLine, setProgressLine, progressFraction] = useScanProgress(ui, !!previewing)
  const [, tick] = useState(0)
  const isMachineSet = (jobs || []).some(j => j.id === jobId && j.backupType === 'machine')
  // Only these folders (RunFolders.jsx): for this run only, never saved.
  const [runMode, setRunMode] = useState('set')
  const [runText, setRunText] = useState('')
  const [runCheck, setRunCheck] = useState(null)
  const [askGuard, guardDialog] = useRunFolderGuard()
  const [unlock, unlockDialog] = useRunFolderUnlock()
  const job = (jobs || []).find(j => j.id === jobId)
  const runFolders = isMachineSet && runMode === 'only' ? folderLines(runText) : []
  const runOnly = isMachineSet && runMode === 'only'
  const runNeedsFolders = runOnly && runFolders.length === 0
  // The backups listed and the one chosen are for the folders they were
  // listed for: a change of folders clears them, and back on the set's own
  // folders they are listed again for those (loadSnaps).
  const snapsReq = useRef(0)
  const listedFor = useRef('set') // 'set', 'only' (goBackups) or '' (cleared)
  const loadSnaps = (id) => {
    const req = ++snapsReq.current
    listedFor.current = 'set'
    setSnaps(null); setSnapUnix(0); setAtTime('')
    if (!id) return
    setLoadingSnaps(Date.now())
    ui.ListSetSnapshots(id)
      .then(s => { if (snapsReq.current === req) setSnaps(s || []) })
      .catch(e => { if (snapsReq.current === req) setError(String(e)) })
      .finally(() => { if (snapsReq.current === req) setLoadingSnaps(null) })
  }
  const changeRun = (mode, text) => {
    setRunMode(mode); setRunText(text); setRunCheck(null); setPreview(null); setConfirmText('')
    if (mode === 'set') {
      if (listedFor.current !== 'set') { loadSnaps(jobId); loadRecords(jobId) }
    } else if (listedFor.current !== '') {
      snapsReq.current++
      listedFor.current = ''
      setSnaps(null); setSnapUnix(0); setAtTime(''); setLoadingSnaps(null)
    }
  }

  useEffect(() => {
    if (!loadingSnaps && !previewing) return undefined
    const id = setInterval(() => tick(n => n + 1), 1000)
    return () => clearInterval(id)
  }, [loadingSnaps, previewing])

  const loadRecords = async (id) => {
    if (!id) { setRecords([]); return }
    try { setRecords(await ui.ListRollbacks(id) || []) } catch (e) { setRecords([]) }
  }
  useEffect(() => {
    setSnaps(null); setSnapUnix(0); setPreview(null); setError(''); setAtTime(''); setConfirmText(''); setRunCheck(null)
    // A machine set's backup is a whole-disk image, far longer than the
    // roll back itself, so it is not done first unless asked for.
    setBackupFirst(!isMachineSet)
    loadRecords(jobId)
    loadSnaps(jobId)
    return () => { snapsReq.current++ }
  }, [jobId])
  useEffect(() => {
    if (!ui.EventsOn) return undefined
    const off = ui.EventsOn('restore:complete', (d) => {
      // Back to the first step, where the result shows above the new roll
      // back's Undo (the comparison is out of date now).
      if (d && d.kind === 'rollback') { setPreview(null); setConfirmText(''); loadRecords(jobIdRef.current); setStep(1) }
    })
    return () => { if (typeof off === 'function') off() }
  }, [])
  const jobIdRef = useRef(jobId)
  useEffect(() => { jobIdRef.current = jobId }, [jobId])
  useReportBusy(onBusy, 'rollback', !!loadingSnaps || !!previewing || !!busyRecord)
  useEffect(() => { setPreview(null); setConfirmText('') }, [snapUnix])

  // The backups, newest first; the date box keeps only those at or before it
  // and picks the newest of them; the list shows a page at a time of the
  // chosen size (listPaging.mjs). The list itself says when none is at or
  // before the date.
  const sorted = useMemo(() => newestFirst(snaps), [snaps])
  const newestUnix = sorted.length ? sorted[0].unix : 0
  const [show, setShow] = useListShow()
  const [pageNo, setPageNo] = useState(0)
  const isSelected = s => s.unix === snapUnix
  const page = pageItems(sorted, { size: pageSize(show), page: pageNo, before: unixFromLocal(atTime) })
  useEffect(() => { setPageNo(0) }, [jobId])

  // The date picks the newest backup at or before it: the first of the list.
  // Cleared, the list opens at the page with the chosen backup.
  const pickAt = (value) => {
    setAtTime(value)
    if (!value) {
      setPageNo(Math.max(0, pageOf(sorted, { size: pageSize(show), isSelected })))
      return
    }
    setPageNo(0)
    const want = unixFromLocal(value)
    const s = sorted.find(x => x.unix <= want)
    setSnapUnix(s ? s.unix : 0)
  }
  // A new page size (chosen here or in Restore's list, which shares it): the
  // page with the chosen backup, or the first.
  useEffect(() => {
    setPageNo(Math.max(0, pageOf(sorted, { size: pageSize(show), before: unixFromLocal(atTime), isSelected })))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [show])

  const runPreview = async () => {
    setError(''); setPreview(null); setProgressLine(''); setConfirmText('')
    setPreviewing(Date.now())
    setStep(3)
    try {
      setPreview(await (runCheck
        ? ui.PreviewRollbackIn(jobId, snapUnix, runCheck.folders.map(f => f.path))
        : ui.PreviewRollback(jobId, snapUnix)))
    } catch (e) {
      setError(String(e))
    } finally {
      setPreviewing(null)
    }
  }

  const willRestore = preview ? preview.missingCount + (policy === 'missing' ? 0 : preview.changedCount) : 0
  const willRemove = preview && policy === 'exact' ? preview.newCount : 0
  // Files the roll back leaves as they are, as a symbolic link or junction
  // is on the way to them or in their place: not in the counts above. All
  // of them on the Changes step, those the policy acts on before the run.
  const linkedAll = preview ? (preview.linkMissingCount || 0) + (preview.linkChangedCount || 0) + (preview.linkNewCount || 0) : 0
  const linkedAllBytes = preview ? (preview.linkMissingBytes || 0) + (preview.linkChangedBytes || 0) + (preview.linkNewBytes || 0) : 0
  const willLeaveLinked = preview ? (preview.linkMissingCount || 0) + (policy === 'missing' ? 0 : (preview.linkChangedCount || 0)) + (policy === 'exact' ? (preview.linkNewCount || 0) : 0) : 0
  const linkedNote = tl('rollbackLinkedNote', '{n} files are left as they are, as a symbolic link or junction is on the way to them or in their place.').replace('{n}', willLeaveLinked.toLocaleString())
  const exactOk = policy !== 'exact' || String(preview?.newCount ?? '') === confirmText.trim()
  const nothingToDo = preview && willRestore === 0 && willRemove === 0

  // The steps open in turn (stepRules.mjs): a new set clears its backups,
  // a new backup clears the preview, and the page falls back to match.
  const open = openSteps(rollbackReached({ set: !!jobId && !!snaps && !loadingSnaps && (!runOnly || !!runCheck), backup: snapUnix > 0, preview: !!preview }))

  // Next from step 1. With only these folders: what each folder is (for the
  // warnings before the run) and the backups that hold their disks.
  const goBackups = async () => {
    if (!runOnly) { setStep(2); return }
    const req = ++snapsReq.current
    setError(''); setLoadingSnaps(Date.now())
    try {
      const chk = await ui.CheckRunFolders(jobId, runFolders)
      const paths = chk.folders.map(f => f.path)
      // Through the background service: the password for these folders,
      // once for the run; then the roll backs of them are listed too.
      if (!(await unlock({ ui, check: chk, jobId, folders: paths }))) return
      if (chk.unlock) loadRecords(jobId)
      const s = await ui.ListSetSnapshotsIn(jobId, paths)
      if (snapsReq.current !== req) return
      listedFor.current = 'only'
      setSnaps(s || []); setSnapUnix(0); setRunCheck(chk); setStep(2)
    } catch (e) {
      if (snapsReq.current === req) setError(String(e))
    } finally {
      if (snapsReq.current === req) setLoadingSnaps(null)
    }
  }
  const openKey = open.join()
  useEffect(() => {
    const s = clampStep(step, open)
    if (s !== step) setStep(s)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [step, openKey])

  const start = async () => {
    const msg = tl('rollbackConfirm', 'Roll back {set} to {when}? {restore} files will be restored or replaced and {remove} removed. Everything replaced or removed is kept first, so Undo can put it back.')
      .replace('{set}', (jobs.find(j => j.id === jobId) || {}).name || '')
      .replace('{when}', fmtDate(snapUnix)).replace('{restore}', willRestore.toLocaleString()).replace('{remove}', willRemove.toLocaleString())
      + (willLeaveLinked > 0 ? ' ' + linkedNote : '')
    const title = tl('dlgRollbackTitle', 'Roll back the folders?')
    const confirmLabel = tl('dlgRollbackBtn', 'Roll back')
    // Only these folders: a system folder needs the warning and the password
    // again, a drive's root also the folder typed again (RunFolders.jsx);
    // the backend checks it again.
    let run = null
    if (runCheck) {
      run = await runFoldersAsk({ ui, ask: askGuard, askConfirm, kind: 'rollback', check: runCheck, folders: runCheck.folders.map(f => f.path), title, message: msg, confirmLabel, danger: willRemove > 0 })
      if (!run) return
    } else if (!(await askConfirm({ title, message: msg, confirmLabel, danger: willRemove > 0 }))) return
    setError('')
    const removeCount = policy === 'exact' ? preview.newCount : 0
    try {
      onStarted()
      ui.onRunStarted?.(await (run
        ? ui.StartRollbackIn(jobId, snapUnix, policy, backupFirst, removeCount, verify, run)
        : ui.StartRollback(jobId, snapUnix, policy, backupFirst, removeCount, verify)))
    } catch (e) {
      ui.onStartFailed(String(e))
    }
  }

  const undo = async (r) => {
    if (!(await askConfirm({
      title: tl('dlgUndoTitle', 'Undo this roll back?'),
      message: tl('rollbackUndoConfirm', 'Undo this roll back? Files it restored are deleted and the versions it kept go back.'),
      confirmLabel: tl('rollbackUndo', 'Undo'),
    }))) return
    setBusyRecord(r.path)
    try {
      // An undo that left problems says "completed with warnings": amber.
      const m = String(await ui.UndoRollback(r.path))
      if (m.includes('completed with warnings')) ui.showStatus('⚠️ ' + m, 'warning')
      else ui.showStatus('✅ ' + m, 'success')
    } catch (e) { ui.showStatus('❌ ' + e, 'error') }
    setBusyRecord('')
    loadRecords(jobId)
  }
  const del = async (r) => {
    if (!(await askConfirm({
      title: tl('dlgDeleteKeptTitle', 'Delete the kept versions?'),
      message: tl('rollbackDeleteConfirm', 'Delete the versions this roll back kept ({size})? It can no longer be undone.').replace('{size}', formatBytesDual(r.bytes)),
      confirmLabel: tl('delete', 'Delete'), danger: true,
    }))) return
    setBusyRecord(r.path)
    try {
      await ui.DeleteRollbackCopies(r.path)
    } catch (e) {
      // Copies kept because a link was in the way: amber, and the record
      // stays so it can be asked again.
      if (String(e).includes('completed with warnings')) ui.showStatus('⚠️ ' + e, 'warning')
      else ui.showStatus('❌ ' + e, 'error')
    }
    setBusyRecord('')
    loadRecords(jobId)
  }
  const policyName = (p) => ({
    replace: tl('rollbackPolicyReplaceShort', 'missing and changed'),
    missing: tl('rollbackPolicyMissingShort', 'missing only'),
    exact: tl('rollbackPolicyExactShort', 'exact'),
  }[p] || p)

  const setName = ((jobs || []).find(j => j.id === jobId) || {}).name || ''
  const errorBox = error && <div className="info-box" style={{borderColor: 'var(--bd-e53e3e, #e53e3e)', color: 'var(--fg-c53030, #c53030)', margin: '0 0 12px'}}><Icon name="cross" /> {error}</div>
  const summarySet = [tl('wizStepSet', 'Set'), runCheck
    ? `${setName} (${tl('runFoldersOnly', 'Only these folders')}: ${runCheck.folders.map(f => f.path).join(', ')})`
    : setName]
  const summaryBackup = [tl('wizStepBackup', 'Backup'), snapUnix ? fmtDate(snapUnix) : '']

  return (
    <div className="card">
      <h2 style={{marginTop: 0}}>{tl('rollbackTitle', 'Roll back')}</h2>
      <p style={{marginTop: 0, color: 'var(--fg-4a5568, #4a5568)', fontSize: '14px'}}>
        {tl('rollbackIntro', 'Puts a Backup Set\'s folders back as they were at a chosen backup. You see what would change first, and everything it replaces or removes is kept so the roll back can be undone.')}
      </p>
      {restoreCard}
      <WizardSteps
        label={tl('wizRollbackSteps', 'Roll back steps')}
        current={step}
        onSelect={setStep}
        steps={[
          { label: tl('wizStepSet', 'Set'), open: open[0] },
          { label: tl('wizStepBackup', 'Backup'), open: open[1], need: tl('wizNeedSet', 'Choose a set first') },
          { label: tl('wizStepChanges', 'Changes'), open: open[2], need: tl('wizNeedBackup', 'Choose a backup first') },
          { label: tl('wizStepRollBack', 'Roll back'), open: open[3], need: tl('wizNeedPreview', 'See what would change first') },
        ]}
      />

      {step === 1 && (<>
      {lastResult && !restoreLoading && <div className={`status ${lastResult.type} visible wiz-result`}><IconText text={lastResult.message} type={lastResult.type} typeIcon /></div>}
      {lastResult && !restoreLoading && <RenamedList count={lastResult.renamed} list={lastResult.renamedList} />}
      <div className="wiz-panel">
        <h3>{tl('wizWhichFolders', 'Which folders?')}</h3>
        <SetPicker ui={{...ui, idSuffix: 'rollback'}} jobs={jobs} value={jobId} onChange={setJobId} />
        <RunFoldersChoice ui={ui} idSuffix="rollback" job={job} mode={runMode} onMode={(m) => changeRun(m, runText)}
          text={runText} onText={(v) => changeRun(runMode, v)} disabled={!!loadingSnaps || !!previewing} />
        {loadingSnaps &&<WaitBar label={tl('rollbackListing', 'Listing the set\'s backups...')} startedAt={loadingSnaps} slowHint={t('listSlowHint') !== 'listSlowHint' ? t('listSlowHint') : ''} />}
        {records.length > 0 && (
          <div style={{marginTop: '8px', paddingTop: '12px', borderTop: '1px dashed var(--bd-d5dde8, #d5dde8)'}}>
            <h3 style={{margin: '0 0 8px', fontSize: '15px'}}>{tl('rollbackEarlier', 'Earlier roll backs of this set')}</h3>
            <div style={{border: '1px solid var(--bd-e2e8f0, #e2e8f0)', borderRadius: '6px', background: 'var(--bg-ffffff, #fff)'}}>
              {records.map((r, i) => (
                <div key={r.path} style={{display: 'flex', alignItems: 'center', gap: '10px', flexWrap: 'wrap', padding: '8px 10px', borderTop: i === 0 ? 'none' : '1px solid var(--bd-edf2f7, #edf2f7)'}}>
                  <div style={{flex: '1 1 300px', fontSize: '13px'}}>
                    <strong>{new Date(r.created).toLocaleString()}</strong>{' '}
                    {tl('rollbackRecordTo', 'to the backup of {when}').replace('{when}', r.snapshotId ? new Date(r.snapshotId).toLocaleString() : '?')}
                    {' · '}{policyName(r.policy)}{' · '}{r.status}
                    <div style={{color: 'var(--fg-718096, #718096)'}}>
                      {tl('rollbackRecordCounts', 'restored {a}, replaced {b}, removed {c}; kept {size}')
                        .replace('{a}', Math.max(0, r.restored - r.moved)).replace('{b}', r.moved).replace('{c}', r.removed).replace('{size}', formatBytesDual(r.bytes))}
                    </div>
                  </div>
                  {r.status !== 'undone' && (
                    <button className="btn btn-secondary" onClick={() => undo(r)} disabled={!!busyRecord || restoreLoading || !!WEB_NEEDS_ADMIN} title={WEB_NEEDS_ADMIN || undefined}>{tl('rollbackUndo', 'Undo')}</button>
                  )}
                  <button className="btn btn-secondary" onClick={() => del(r)} disabled={!!busyRecord || restoreLoading || !!WEB_NEEDS_ADMIN} title={WEB_NEEDS_ADMIN || undefined}>{tl('rollbackDeleteKept', 'Delete kept versions')}</button>
                </div>
              ))}
            </div>
          </div>
        )}
      </div>
      {errorBox}
      <WizardNav
        next={{
          label: tl('wizNextBackup', 'Next: choose a backup'),
          onClick: goBackups,
          disabled: runOnly ? (!jobId || runNeedsFolders || !!loadingSnaps) : !open[1],
          title: runNeedsFolders ? tl('runFoldersNeedOne', 'Give at least one folder, one per line.') : ((runOnly || open[1]) ? undefined : tl('wizNeedSet', 'Choose a set first')),
        }}
      />
      </>)}

      {step === 2 && snaps && (<>
      <WizardSummary items={[summarySet, [tl('wizBackups', 'Backups'), String(snaps.length)]]} action={{ label: tl('wizChange', 'Change'), onClick: () => setStep(1) }} />
      <div className="wiz-panel">
        <h3 id="rollback-snap-label">{tl('wizWhichBackup', 'Roll back to which backup?')}</h3>
        {snaps.length === 0 ? (
          <p style={{fontSize: '13px', color: 'var(--fg-718096, #718096)'}}>{tl('rollbackNoBackups', 'This set has no backups on its server yet.')}</p>
        ) : (
          <>
            {/* The date box picks the newest backup at or before it and
                lists only those; the list shows a page at a time (listPaging.mjs). */}
            <ListPagerBar tl={tl} page={page} onPage={setPageNo} idPrefix="rollback-snaps"
              show={show} onShow={setShow}
              before={atTime} onBefore={pickAt}
              beforeLabel={tl('rollbackAtTime', 'The backup at or before:')} />
            {/* No scroll box of its own: on its own step the page scrolls. */}
            {page.matching === 0 ? (
              <p style={{fontSize: '13px', color: 'var(--fg-718096, #718096)'}}>{tl('rollbackNoneBefore', 'There is no backup at or before that time.')}</p>
            ) : (
              <div role="radiogroup" aria-labelledby="rollback-snap-label" style={{marginTop: '8px', border: '1px solid var(--bd-e2e8f0, #e2e8f0)', borderRadius: '6px', background: 'var(--bg-ffffff, #fff)'}}>
                {page.shown.map((s, i) => (
                  <label key={s.unix} style={{display: 'flex', alignItems: 'center', gap: '8px', padding: '6px 10px', margin: 0, fontWeight: 'normal', cursor: 'pointer', borderTop: i === 0 ? 'none' : '1px solid var(--bd-edf2f7, #edf2f7)', background: snapUnix === s.unix ? 'var(--bg-eff6ff, #eff6ff)' : undefined}}>
                    <input type="radio" name="rollback-snap" checked={snapUnix === s.unix} onChange={() => setSnapUnix(s.unix)} style={{width: 'auto', margin: 0}} />
                    <span>{fmtDate(s.unix)}</span>
                    <span style={{fontSize: '12px', color: 'var(--fg-718096, #718096)'}}>{formatBytesDual(s.size)}{s.unix === newestUnix ? ' · ' + tl('rollbackNewest', 'newest') : ''}{s.protected ? <>{' · '}<Icon name="lock" /></> : null}</span>
                  </label>
                ))}
              </div>
            )}
            {page.matching > 0 && <ListPagerFoot tl={tl} page={page} onPage={setPageNo} />}
          </>
        )}
      </div>
      {errorBox}
      <WizardNav
        back={{ label: tl('wizBack', 'Back'), onClick: () => setStep(1) }}
        next={{
          label: tl('rollbackPreview', 'Show what would change'),
          onClick: runPreview,
          disabled: !snapUnix || !!previewing || restoreLoading,
          title: snapUnix ? undefined : tl('wizNeedBackup', 'Choose a backup first'),
        }}
      />
      </>)}

      {step === 3 && (<>
      <WizardSummary items={[summarySet, summaryBackup]} action={{ label: tl('wizChangeBackup', 'Change backup'), onClick: () => setStep(2) }} />
      {errorBox}
      {previewing && (
        <div className="wiz-panel">
          <WaitBar label={progressLine || tl('rollbackComparing', 'Comparing the backup with the folders...')} startedAt={previewing} fraction={progressFraction}
            slowHint={tl('undeleteSlowHint', 'A large set takes a few minutes: every folder is listed, and each snapshot\'s file list is read once and kept on this computer.')} />
          <button className="btn btn-secondary" onClick={() => ui.CancelSetScan()}>{t('cancel') !== 'cancel' ? t('cancel') : 'Cancel'}</button>
        </div>
      )}
      {!previewing && !preview && (
        <div className="wiz-panel">
          <p style={{margin: '0 0 10px'}}>{tl('wizCompareAgain', 'Compare this backup with the folders as they are now.')}</p>
          <button className="btn" onClick={runPreview} disabled={!snapUnix || restoreLoading}>{tl('rollbackPreview', 'Show what would change')}</button>
        </div>
      )}
      {preview && (
        <div className="wiz-panel">
          <h3 style={{marginBottom: '8px'}}>{tl('rollbackPreviewTitle', 'Compared with the backup of {when}').replace('{when}', fmtDate(preview.snapshotUnix))}</h3>
          <div style={{display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(210px, 1fr))', gap: '10px'}}>
            <div className="info-box" style={{margin: 0}}>
              <strong>{tl('rollbackMissing', 'Missing now')}</strong><br />
              {tl('rollbackFilesSize', '{n} files, {size}').replace('{n}', preview.missingCount.toLocaleString()).replace('{size}', formatBytesDual(preview.missingBytes))}
              <div style={{fontSize: '12px', color: 'var(--fg-4a5568, #4a5568)'}}>{tl('rollbackMissingHint', 'In the backup, gone from disk: restored')}</div>
            </div>
            <div className="info-box" style={{margin: 0}}>
              <strong>{tl('rollbackChanged', 'Changed since')}</strong><br />
              {tl('rollbackFilesSize', '{n} files, {size}').replace('{n}', preview.changedCount.toLocaleString()).replace('{size}', formatBytesDual(preview.changedBytes))}
              <div style={{fontSize: '12px', color: 'var(--fg-4a5568, #4a5568)'}}>{tl('rollbackChangedHint', 'Different size or time: replaced by the backup\'s version')}</div>
            </div>
            <div className="info-box" style={{margin: 0}}>
              <strong>{tl('rollbackAdded', 'Added since')}</strong><br />
              {tl('rollbackFilesSize', '{n} files, {size}').replace('{n}', preview.newCount.toLocaleString()).replace('{size}', formatBytesDual(preview.newBytes))}
              {preview.newDirCount > 0 ? tl('rollbackPlusFolders', ', {n} folders').replace('{n}', preview.newDirCount.toLocaleString()) : ''}
              <div style={{fontSize: '12px', color: 'var(--fg-4a5568, #4a5568)'}}>{tl('rollbackAddedHint', 'Not in the backup: kept, unless you choose exact')}</div>
            </div>
            <div className="info-box" style={{margin: 0}}>
              <strong>{tl('rollbackUnchanged', 'Unchanged')}</strong><br />
              {tl('rollbackFiles', '{n} files').replace('{n}', preview.unchanged.toLocaleString())}
              <div style={{fontSize: '12px', color: 'var(--fg-4a5568, #4a5568)'}}>{tl('rollbackUnchangedHint', 'Left as they are')}</div>
            </div>
            {linkedAll > 0 && (
              <div className="info-box" style={{margin: 0, backgroundColor: 'var(--bg-fff3cd, #fff3cd)', borderColor: 'var(--bd-ffc107, #ffc107)', color: 'var(--fg-1f2937, #1f2937)', overflowWrap: 'anywhere'}}>
                <strong><Icon name="warning" /> {tl('rollbackLinked', 'Left out: a link on the way')}</strong><br />
                {tl('rollbackFilesSize', '{n} files, {size}').replace('{n}', linkedAll.toLocaleString()).replace('{size}', formatBytesDual(linkedAllBytes))}
                <div style={{fontSize: '12px'}}>{tl('rollbackLinkedHint', 'A symbolic link or junction is on the way or in the place, so they are not restored, replaced or removed: {links}').replace('{links}', (preview.links || []).join(', '))}</div>
              </div>
            )}
          </div>
          {preview.unknown > 0 && <div className="info-box" style={{marginTop: '10px'}}><Icon name="warning" /> {tl('rollbackUnknown', '{n} files are under folders that could not be read now; they are left alone.').replace('{n}', preview.unknown.toLocaleString())}</div>}
          <NotOpenedNote tl={tl} folders={preview.notOpened} text={tl('rollbackNotOpened', "Couldn't open {folders} as the logged in user, so it is left alone.")} style={{marginTop: '10px'}} />
          <details style={{marginTop: '10px'}}><summary>{tl('rollbackShowMissing', 'Missing files')} ({preview.missingCount.toLocaleString()})</summary><ItemList ui={ui} items={preview.missing} total={preview.missingCount} /></details>
          <details><summary>{tl('rollbackShowChanged', 'Changed files')} ({preview.changedCount.toLocaleString()})</summary><ItemList ui={ui} items={preview.changed} total={preview.changedCount} live /></details>
          <details><summary>{tl('rollbackShowAdded', 'Files added since')} ({preview.newCount.toLocaleString()})</summary><ItemList ui={ui} items={preview.new} total={preview.newCount} /></details>
          {linkedAll > 0 && <details><summary>{tl('rollbackShowLinked', 'Files left out for a link')} ({linkedAll.toLocaleString()})</summary><ItemList ui={ui} items={preview.linked} total={linkedAll} /></details>}
        </div>
      )}
      <WizardNav
        back={{ label: tl('wizBack', 'Back'), onClick: () => setStep(2) }}
        next={{
          label: tl('wizNextRollbackOptions', 'Next: roll back options'),
          onClick: () => setStep(4),
          disabled: !open[3],
          title: open[3] ? undefined : tl('wizNeedPreview', 'See what would change first'),
        }}
      />
      </>)}

      {step === 4 && preview && (<>
      <WizardSummary items={[summarySet, summaryBackup]} action={{ label: tl('wizChangeBackup', 'Change backup'), onClick: () => setStep(2) }} />
      {errorBox}
      <div className="wiz-panel">
        <div className="form-group">
          <label id="rollback-policy-label">{tl('rollbackWhat', 'What to do')}</label>
          <RadioGroup name="rollback-policy" labelId="rollback-policy-label" value={policy} onChange={(v) => { setPolicy(v); setConfirmText('') }} vertical
            options={[
              { value: 'replace', label: tl('rollbackPolicyReplace', 'Restore missing files and replace changed ones; keep files added since') },
              { value: 'missing', label: tl('rollbackPolicyMissing', 'Restore missing files only') },
              { value: 'exact', label: tl('rollbackPolicyExact', 'Exact roll back: also remove files added since') },
            ]} />
        </div>
        {policy === 'exact' && preview.newCount > 0 && (
          <div className="form-group">
            <label htmlFor="rollback-confirm">{tl('rollbackTypeCount', 'Type {n} to confirm that {n} files added since will be removed (kept for Undo)').replace(/\{n\}/g, preview.newCount.toLocaleString())}</label>
            <input id="rollback-confirm" type="text" inputMode="numeric" value={confirmText} onChange={(e) => setConfirmText(e.target.value)} style={{maxWidth: '160px'}} />
          </div>
        )}
        <label style={{display: 'flex', alignItems: 'center', gap: '6px', fontWeight: 'normal'}}>
          <input type="checkbox" checked={backupFirst} onChange={(e) => setBackupFirst(e.target.checked)} style={{width: 'auto', margin: 0}} />
          {tl('rollbackBackupFirst', 'Back up the set first (keeps today\'s state as a backup too)')}
        </label>
        {backupFirst && isMachineSet && (
          <div style={{fontSize: '12px', color: 'var(--fg-718096, #718096)', margin: '2px 0 6px 22px'}}>
            {tl('rollbackBackupFirstMachine', 'This set backs up whole disks: the backup first takes about as long as its usual backup.')}
          </div>
        )}
        <label style={{display: 'flex', alignItems: 'center', gap: '6px', fontWeight: 'normal'}}>
          <input type="checkbox" checked={verify} onChange={(e) => setVerify(e.target.checked)} style={{width: 'auto', margin: 0}} />
          {tl('verifyAfterRestore', 'Verify after restore')}
        </label>
        {willLeaveLinked > 0 && (
          <div className="info-box" style={{marginTop: '10px', marginBottom: 0, backgroundColor: 'var(--bg-fff3cd, #fff3cd)', borderColor: 'var(--bd-ffc107, #ffc107)', color: 'var(--fg-1f2937, #1f2937)', overflowWrap: 'anywhere'}}>
            <Icon name="warning" /> {linkedNote} {(preview.links || []).join(', ')}
          </div>
        )}
        <div className="info-box" style={{marginTop: '10px', marginBottom: 0}}>
          {tl('wizRollbackSafetyNote', 'Before anything is replaced or removed it is moved to {folder} on the same disk, so Undo on the first step can put it back. While the roll back runs, this set\'s scheduled backups wait.').replace('{folder}', (preview.safetyFolders || []).join(', '))}
        </div>
      </div>
      <WizardNav
        back={{ label: tl('wizBack', 'Back'), onClick: () => setStep(3) }}
        next={(
          <button className="btn btn-primary" onClick={start} disabled={restoreLoading || nothingToDo || (policy === 'exact' && preview.newCount > 0 && !exactOk) || !!WEB_NEEDS_ADMIN}
            title={WEB_NEEDS_ADMIN || undefined}>
            {nothingToDo ? tl('rollbackNothing', 'Nothing to roll back') : tl('rollbackStart', 'Roll back to {when}').replace('{when}', fmtDate(preview.snapshotUnix))}
          </button>
        )}
      />
      </>)}
      {guardDialog}
      {unlockDialog}
    </div>
  )
}

export function ServiceControl({ ui }) {
  const { tl } = ui
  const [st, setSt] = useState(null)
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')
  const refresh = async () => { try { setSt(await ui.GetServiceStatus()) } catch (e) { setError(String(e)) } }
  useEffect(() => {
    refresh()
    const id = setInterval(refresh, 5000)
    return () => clearInterval(id)
  }, [])
  if (!st) return null
  const act = async (name, fn) => {
    setBusy(name); setError('')
    try { setSt(await fn()) } catch (e) { setError(String(e)); refresh() }
    setBusy('')
  }
  const stateText = {
    running: tl('serviceRunning', 'running'), stopped: tl('serviceStopped', 'stopped'),
    starting: tl('serviceStarting', 'starting'), stopping: tl('serviceStopping', 'stopping'),
    paused: tl('servicePaused', 'paused'),
  }[st.state] || st.state
  const linux = st.platform === 'linux'
  const startTypeText = (t) => t === 'automatic' ? tl('serviceStart_automatic', 'starts with Windows')
    : t === 'boot' ? tl('serviceStart_boot', 'starts with the computer')
    : tl('serviceStart_' + t, t)
  return (
    <div className="form-group" style={{marginTop: '24px'}}>
      <h3 style={{marginBottom: '8px'}}>{tl('serviceTitle', 'Run as Service')}</h3>
      {!st.supported ? (
        <p style={{fontSize: '13px', color: 'var(--fg-4a5568, #4a5568)'}}>{tl('serviceLinux', 'The background service is for Windows. On Linux, scheduled Backup Sets run while this app is open.')}</p>
      ) : (
        <>
          <p style={{fontSize: '13px', color: 'var(--fg-4a5568, #4a5568)', marginTop: 0}}>
            {linux
              ? tl('serviceIntroLinux', 'With the service installed, scheduled Backup Sets run in the background as root, also when nobody is logged in and this app is closed. Without it, they run only while this app is open.')
              : tl('serviceIntro', 'With the service installed, scheduled Backup Sets run in the background as Local System, also when nobody is signed in and this app is closed. Without it, they run only while this app is open.')}
          </p>
          {linux && !st.installed && (
            <div className="info-box" style={{marginBottom: '8px'}}><Icon name="info" /> {tl('serviceLinuxSettings', "Installing copies your Backup Sets and settings to {dir}, where the service keeps them; only root can open that folder. This app then works on them through the service: connecting asks for an administrator's password. Your own copy is left as it was.").replace('{dir}', st.settingsDir || '/var/lib/salvanza')}</div>
          )}
          <div style={{fontSize: '14px', marginBottom: '8px'}}>
            <strong>{tl('serviceStatusLabel', 'Status:')}</strong>{' '}
            {st.installed
              ? <>{tl('serviceInstalled', 'Installed')} ({st.name}), {stateText}{st.startType ? `, ${startTypeText(st.startType)}` : ''}</>
              : tl('serviceNotInstalled', 'Not installed')}
          </div>
          {st.installed && (
            <div style={{fontSize: '13px', color: 'var(--fg-4a5568, #4a5568)', marginBottom: '8px'}}>
              {st.serviceMode
                ? <><Icon name="check" className="tone-success" /> {tl('serviceInUse', 'This app hands backups and schedules to the service.')}</>
                : tl('serviceNotInUse', 'This app is running the schedules itself.')}
            </div>
          )}
          {st.installed && st.otherExe && (
            <div className="info-box" style={{marginBottom: '8px'}}><Icon name="warning" /> {tl('serviceOtherExe', 'The installed service runs {path}, not the copy beside this app.').replace('{path}', st.exePath)}</div>
          )}
          {!st.installed && !st.exeAvailable && (
            <div className="info-box" style={{marginBottom: '8px'}}><Icon name="info" /> {linux
              ? tl('serviceNoExeLinux', '{file} is missing. It comes with the .deb and .rpm packages.').replace('{file}', st.expectedExe)
              : tl('serviceNoExe', '{file} is not in this app\'s folder. It comes in the download; put it beside the app to install the service.').replace('{file}', st.expectedExe)}</div>
          )}
          {!st.isAdmin && (
            <div style={{display: 'flex', gap: '10px', alignItems: 'center', marginBottom: '8px', flexWrap: 'wrap'}}>
              <span><Icon name="lock" /> {tl('serviceNeedsAdmin', 'Installing, starting, stopping and removing the service need an administrator.')}</span>
              {ui.restartAsAdmin && <button className="btn btn-secondary" onClick={ui.restartAsAdmin}>{tl('jobsPolicyElevateBtn', 'Restart as administrator')}</button>}
            </div>
          )}
          <div style={{display: 'flex', gap: '10px', flexWrap: 'wrap'}}>
            {!st.installed && (
              <button className="btn" disabled={!st.isAdmin || !st.exeAvailable || !!busy} onClick={() => act('install', ui.InstallService)}>
                {busy === 'install' ? '…' : tl('serviceInstall', 'Install and start')}
              </button>
            )}
            {st.installed && st.state !== 'running' && (
              <button className="btn" disabled={!st.isAdmin || !!busy} onClick={() => act('start', ui.StartBackgroundService)}>{busy === 'start' ? '…' : tl('serviceStart', 'Start')}</button>
            )}
            {st.installed && st.state === 'running' && (
              <button className="btn btn-secondary" disabled={!st.isAdmin || !!busy} onClick={() => act('stop', ui.StopBackgroundService)}>{busy === 'stop' ? '…' : tl('serviceStop', 'Stop')}</button>
            )}
            {st.installed && (
              <button className="btn btn-secondary" disabled={!st.isAdmin || !!busy} onClick={async () => {
                if (await askConfirm({
                  title: tl('dlgServiceRemoveTitle', 'Remove the background service?'),
                  message: tl('serviceRemoveConfirm', 'Stop and remove the background service? Backup Sets, history and settings stay; this app runs the schedules again while it is open.'),
                  confirmLabel: tl('serviceRemove', 'Remove'), danger: true,
                })) act('remove', ui.RemoveService)
              }}>{busy === 'remove' ? '…' : tl('serviceRemove', 'Remove')}</button>
            )}
          </div>
          {st.message && !error && <div className="info-box" style={{marginTop: '10px'}}><Icon name="warning" /> {st.message}</div>}
          {error && <div className="info-box" style={{borderColor: 'var(--bd-e53e3e, #e53e3e)', color: 'var(--fg-c53030, #c53030)', marginTop: '10px'}}><Icon name="cross" /> {error}</div>}
        </>
      )}
    </div>
  )
}
