// The finish forecast of a machine (disk image) backup.
//
// An image has two kinds of disk to get through: data, which is read, and
// free space or partitions left out, which go in as zeros unread. Both take
// time: on a mostly empty 256 GB disk (Polaris, 18/12) the free space took
// about half the run. A forecast from the data alone said far too long while
// the reader was in free space and far too short while it was in data; one
// from the disk position was wrong the other way round.
//
// So the forecast learns what a byte of each costs on this computer. Each
// stats event gives how much of each was got through since the last one and
// how long it took, and a least squares fit of
//
//   seconds = a * data bytes + b * skipped bytes
//
// over the run so far gives a and b. Older events count for less (half as
// much every HALF_LIFE_MS), so the forecast follows a change of pace.

export const HALF_LIFE_MS = 300000

// A kind of disk is known once this much of it has been got through.
export const SEEN_BYTES = 256 * 1024 * 1024

// A new model, before the first event.
export function newImageEta() {
  return { last: null, r: 0, s: 0, rr: 0, rs: 0, ss: 0, rt: 0, st: 0, pos: 0, t: 0 }
}

// resumed is the model after a pause: what it learnt stays, and the next
// event starts counting from there.
export function resumed(m) {
  return { ...m, last: null }
}

// observe adds one stats event: at is the time in ms, read the data read so
// far (readDone), position the disk position so far (bytesDone). A position
// or read count that goes back (the run started again after a lost
// connection) starts over. After resumed, the next event only marks the
// place, so the paused minutes are not counted as time spent.
export function observe(m, at, read, position) {
  const skipped = Math.max(0, position - read)
  const last = { at, read, position, skipped }
  if (m.last && (position < m.last.position || read < m.last.read)) {
    return { ...newImageEta(), last }
  }
  if (!m.last) return { ...m, last }
  const dt = (at - m.last.at) / 1000
  if (dt <= 0) return m
  const dr = read - m.last.read
  const ds = Math.max(0, skipped - m.last.skipped)
  // No step forward (the reader moves in 4 MiB steps, the card gets events
  // ten times a second, and none while paused move it): keep the last place,
  // so the next step that moves carries the whole time it took.
  if (dr === 0 && ds === 0) return m
  const k = Math.pow(0.5, (at - m.last.at) / HALF_LIFE_MS)
  return {
    last,
    r: m.r * k + dr,
    s: m.s * k + ds,
    rr: m.rr * k + dr * dr,
    rs: m.rs * k + dr * ds,
    ss: m.ss * k + ds * ds,
    rt: m.rt * k + dr * dt,
    st: m.st * k + ds * dt,
    pos: m.pos * k + (position - m.last.position),
    t: m.t * k + dt,
  }
}

// costs are the seconds per byte of data (a) and of skipped space (b); null
// for a kind not got through enough yet to tell.
export function costs(m) {
  const seenR = m.r >= SEEN_BYTES && m.rr > 0
  const seenS = m.s >= SEEN_BYTES && m.ss > 0
  if (seenR && seenS) {
    const det = m.rr * m.ss - m.rs * m.rs
    if (det > 1e-9 * m.rr * m.ss) {
      let a = (m.rt * m.ss - m.st * m.rs) / det
      let b = (m.st * m.rr - m.rt * m.rs) / det
      // Neither costs less than nothing: fit the other alone then.
      if (a < 0) {
        a = 0
        b = Math.max(0, m.st / m.ss)
      } else if (b < 0) {
        b = 0
        a = Math.max(0, m.rt / m.rr)
      }
      return { a, b }
    }
  }
  // One kind only (or always in the same mix): all the time goes to it.
  return {
    a: seenR && !seenS ? m.rt / m.rr : null,
    b: seenS && !seenR ? m.st / m.ss : null,
  }
}

// remaining is the forecast seconds left, or null before it can be told.
// readDone/readTotal are the data read and to read, position/positionTotal
// the disk position and the disks' size.
export function remaining(m, readDone, readTotal, position, positionTotal) {
  const dataLeft = Math.max(0, readTotal - readDone)
  const skipLeft = Math.max(0, (positionTotal - readTotal) - Math.max(0, position - readDone))
  if (dataLeft === 0 && skipLeft === 0) return 0
  let { a, b } = costs(m)
  // A kind not known yet goes at the pace by disk position so far: that
  // overstates skipped space and understates data, but only until a stretch
  // of each has been through.
  const perPos = m.pos > 0 ? m.t / m.pos : null
  if (a === null) a = perPos
  if (b === null) b = perPos
  if ((dataLeft > 0 && a === null) || (skipLeft > 0 && b === null)) return null
  return Math.round((dataLeft > 0 ? a * dataLeft : 0) + (skipLeft > 0 ? b * skipLeft : 0))
}
