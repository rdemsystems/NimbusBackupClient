// The progress line of a backup or restore waiting for its turn
// (queuedMessage in operation_queue.go): "Queued: <name>, waiting for <what>
// to finish...". An older service puts a dash (U+2014, written here by its
// number) in place of the comma.
export const OLD_QUEUED_DASH = String.fromCharCode(0x2014)
export const QUEUED_MSG_RE = new RegExp('^Queued: (.+?)(?:,| ' + OLD_QUEUED_DASH + ') waiting for .+ to finish\\.\\.\\.$')

// queuedName is the name of the run a queued line is about, or '' when the
// line is not one.
export const queuedName = (message) => {
  const m = typeof message === 'string' && message.match(QUEUED_MSG_RE)
  return m ? m[1] : ''
}
