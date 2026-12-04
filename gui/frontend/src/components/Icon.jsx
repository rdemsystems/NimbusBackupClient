// The app's icons: small line drawings in the colour of the text around them
// (currentColor), so they suit every theme, the Dark one included, and look
// the same on every system. They replace emoji, which each system draws in
// its own style (and Windows 7 and some Linux systems as empty boxes).
// Symbols are kept only where they help to read a screen: a result (done,
// failed, warning, information), a control (play, pause, stop, close, the
// arrows) and a few things the eye looks for (the padlock on a protected
// snapshot, the key of an encryption key, the default server's star).

const STROKE = {
  check: ['M5 12.5l4.5 4.5L19 7.5'],
  cross: ['M6.5 6.5l11 11M17.5 6.5l-11 11'],
  warning: ['M12 3.8L21.8 20.5H2.2Z', 'M12 10v4.6', 'M12 17.4v.2'],
  info: ['M12 11.2v5.6', 'M12 7.6v.2', 'C12 12 9'],
  question: ['M9.4 9.4a2.7 2.7 0 1 1 3.9 2.4c-.8.4-1.3 1-1.3 1.9v.4', 'M12 17.2v.2', 'C12 12 9'],
  clock: ['C12 12 9', 'M12 7.2V12l3.2 2'],
  pause: ['M9 6.5v11', 'M15 6.5v11'],
  chevronDown: ['M6.5 9.5l5.5 5.5 5.5-5.5'],
  chevronRight: ['M9.5 6.5l5.5 5.5-5.5 5.5'],
  chevronUp: ['M6.5 14.5L12 9l5.5 5.5'],
  arrowLeft: ['M19 12H5.5', 'M11 6.5L5.5 12l5.5 5.5'],
  arrowRight: ['M5 12h13.5', 'M13 6.5l5.5 5.5-5.5 5.5'],
  starOutline: ['M12 3.6l2.6 5.3 5.8.8-4.2 4.1 1 5.8L12 16.9l-5.2 2.7 1-5.8-4.2-4.1 5.8-.8z'],
  search: ['C10.8 10.8 6.3', 'M15.4 15.4l5 5'],
  file: ['M14 3.2H7.2A2 2 0 0 0 5.2 5.2v13.6a2 2 0 0 0 2 2h9.6a2 2 0 0 0 2-2V8z', 'M14 3.2V8h4.8', 'M8.8 12.6h6.4', 'M8.8 16.4h6.4'],
  save: ['M5.2 3.5h10.6l3 3v12.3a1.7 1.7 0 0 1-1.7 1.7H6.9a1.7 1.7 0 0 1-1.7-1.7z', 'M8.2 3.5v4.6h6.6V3.5', 'M8.2 20.5v-6h7.6v6'],
  print: ['M7 9V3.5h10V9', 'M7 17H5.2a1.7 1.7 0 0 1-1.7-1.7v-4.6A1.7 1.7 0 0 1 5.2 9h13.6a1.7 1.7 0 0 1 1.7 1.7v4.6a1.7 1.7 0 0 1-1.7 1.7H17', 'M7 13.5h10v7H7z'],
  lock: ['M6.2 10.8h11.6a1.2 1.2 0 0 1 1.2 1.2v7.3a1.2 1.2 0 0 1-1.2 1.2H6.2A1.2 1.2 0 0 1 5 19.3V12a1.2 1.2 0 0 1 1.2-1.2z', 'M8.2 10.8V7.6a3.8 3.8 0 0 1 7.6 0v3.2'],
  key: ['C8 15.5 4', 'M10.9 12.6l8.6-8.6', 'M16.5 7l2.6 2.6', 'M14.3 9.2l2 2'],
  folder: ['M3.2 6.6a1.6 1.6 0 0 1 1.6-1.6h4.4l2 2.4h8a1.6 1.6 0 0 1 1.6 1.6v9.4a1.6 1.6 0 0 1-1.6 1.6H4.8a1.6 1.6 0 0 1-1.6-1.6z'],
  grid: ['M4 4h6.5v6.5H4z', 'M13.5 4H20v6.5h-6.5z', 'M4 13.5h6.5V20H4z', 'M13.5 13.5H20V20h-6.5z'],
  boxChecked: ['M5 4h14a1 1 0 0 1 1 1v14a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V5a1 1 0 0 1 1-1z', 'M7.8 12.2l3 3 5.6-6'],
  boxEmpty: ['M5 4h14a1 1 0 0 1 1 1v14a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V5a1 1 0 0 1 1-1z'],
  user: ['C12 8.2 3.8', 'M4.8 20.2a7.2 7.2 0 0 1 14.4 0'],
  camera: ['M4.5 7.5h3l1.6-2.3h5.8l1.6 2.3h3A1.5 1.5 0 0 1 21 9v9a1.5 1.5 0 0 1-1.5 1.5h-15A1.5 1.5 0 0 1 3 18V9a1.5 1.5 0 0 1 1.5-1.5z', 'C12 13.2 3.6'],
  image: ['M4.5 4.5h15A1.5 1.5 0 0 1 21 6v12a1.5 1.5 0 0 1-1.5 1.5h-15A1.5 1.5 0 0 1 3 18V6a1.5 1.5 0 0 1 1.5-1.5z', 'C8.8 9.4 1.6', 'M21 15.5l-5-5L5 19.5'],
  keyboard: ['M3.5 6.5h17a1 1 0 0 1 1 1v9a1 1 0 0 1-1 1h-17a1 1 0 0 1-1-1v-9a1 1 0 0 1 1-1z', 'M6.5 10h.2M10 10h.2M13.5 10h.2M17 10h.2M6.5 13.5h.2M17 13.5h.2', 'M9.5 13.5h5'],
  skip: ['M6 6.5l7.5 5.5L6 17.5z', 'M17.5 6.5v11'],
}

// Drawn filled rather than outlined.
const FILL = {
  stop: 'M7 7h10v10H7z',
  play: 'M8 5.6v12.8L18.4 12z',
  star: 'M12 3.6l2.6 5.3 5.8.8-4.2 4.1 1 5.8L12 16.9l-5.2 2.7 1-5.8-4.2-4.1 5.8-.8z',
}

export const ICON_NAMES = [...Object.keys(STROKE), ...Object.keys(FILL)]

// "Ccx cy r" in a STROKE list is a circle (no path starts with C); anything
// else a path.
function part(d, i) {
  if (d[0] === 'C') {
    const [cx, cy, r] = d.slice(1).trim().split(' ').map(Number)
    return <circle key={i} cx={cx} cy={cy} r={r} />
  }
  return <path key={i} d={d} />
}

// Icon draws one icon at the size of the text around it (1.1em by default),
// on the text's baseline. Decorative unless given a title, which screen
// readers then read and a pointer shows.
export default function Icon({ name, size, title, className, style }) {
  const stroke = STROKE[name]
  const fill = FILL[name]
  if (!stroke && !fill) return null
  const dim = size || '1.1em'
  return (
    <svg
      className={'icon icon-' + name + (className ? ' ' + className : '')}
      width={dim} height={dim} viewBox="0 0 24 24"
      fill={fill ? 'currentColor' : 'none'}
      stroke={stroke ? 'currentColor' : 'none'}
      strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"
      role={title ? 'img' : undefined}
      aria-hidden={title ? undefined : 'true'}
      focusable="false"
      style={style}
    >
      {title && <title>{title}</title>}
      {fill ? <path d={fill} /> : stroke.map(part)}
    </svg>
  )
}

// The symbols the app's messages used to start with, and the icon each
// becomes. null drops a purely decorative one. Variation selectors (U+FE0F)
// are removed before the lookup.
export const SYMBOL_ICONS = {
  '✅': 'check', '✓': 'check', '✔': 'check', '☑': 'boxChecked',
  '❌': 'cross', '✗': 'cross', '✖': 'cross', '✕': 'cross',
  '⚠': 'warning', 'ℹ': 'info', '❓': 'question',
  '⏳': 'clock', '⌛': 'clock', '⏹': 'stop', '⏸': 'pause', '▶': 'play',
  '🔒': 'lock', '🔐': 'lock', '🔑': 'key', '👤': 'user',
  '⭐': 'star', '☆': 'starOutline', '🔍': 'search', '📄': 'file',
  '💾': 'save', '🖨': 'print', '📁': 'folder', '▦': 'grid', '☐': 'boxEmpty',
  '📷': 'camera', '🖼': 'image', '⌨': 'keyboard', '💤': 'skip', '🔌': 'clock',
  '💽': null, '♻': null, '↩': null,
}

const LEADING = /^\s*([ℹ←-⯿\u{1F300}-\u{1FAFF}])️?\s*/u

// splitSymbol takes a message that starts with one of the symbols above and
// returns { icon, text }: the icon's name (null when there is none or it is
// dropped) and the message without it. Other text comes back unchanged.
export function splitSymbol(message) {
  const s = String(message ?? '')
  const m = s.match(LEADING)
  if (!m || !(m[1] in SYMBOL_ICONS)) return { icon: null, text: s }
  return { icon: SYMBOL_ICONS[m[1]], text: s.slice(m[0].length) }
}

// stripSymbols removes the symbols above wherever they are, for text that
// is not drawn as a page (a title, a tooltip, a copy to the clipboard).
export function stripSymbols(message) {
  let s = String(message ?? '')
  for (const sym of Object.keys(SYMBOL_ICONS)) s = s.split(sym + '️').join('').split(sym).join('')
  return s.replace(/\s{2,}/g, ' ').trim()
}

// The icon a message of this kind gets when it brings none of its own.
const TYPE_ICON = { success: 'check', error: 'cross', warning: 'warning', info: 'info' }

// IconText draws a message with its icon: the one it starts with, or else
// the one for its kind (success, error, warning, info) when typeIcon is set.
export function IconText({ text, type, typeIcon = false }) {
  // Something already drawn (an element, not text) is shown as it is.
  if (text !== null && text !== undefined && typeof text !== 'string' && typeof text !== 'number') return <>{text}</>
  const { icon, text: rest } = splitSymbol(text)
  const name = icon || (typeIcon ? TYPE_ICON[type] : null)
  if (!name) return <>{rest}</>
  // Inline, not a box of its own, so a line cut short with an ellipsis
  // still cuts the text.
  return <><Icon name={name} className={type ? 'tone-' + type : undefined} />{' '}{rest}</>
}
