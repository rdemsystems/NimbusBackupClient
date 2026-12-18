// node src/imageEta.test.mjs
import assert from 'node:assert/strict'
import { newImageEta, observe, costs, remaining, resumed, SEEN_BYTES } from './imageEta.js'

const MB = 1e6
const GB = 1e9
// A disk like Polaris's: 256 GB, 24 GB of data, the rest free space, in
// stretches. Data reads at 32 MB/s, free space goes by at 300 MB/s.
const DATA_RATE = 32 * MB
const FREE_RATE = 300 * MB
const stretches = [
  ['free', 45 * GB], ['data', 2 * GB], ['free', 100 * GB], ['data', 8 * GB],
  ['free', 70 * GB], ['data', 14 * GB], ['free', 17 * GB],
]
const total = stretches.reduce((n, [, size]) => n + size, 0)
const readTotal = stretches.filter(([kind]) => kind === 'data').reduce((n, [, size]) => n + size, 0)

// One stats event a second through the whole run, as the card gets them.
let m = newImageEta()
let t = 0
let read = 0
let pos = 0
const forecasts = []
m = observe(m, t, read, pos)
for (const [kind, size] of stretches) {
  const rate = kind === 'data' ? DATA_RATE : FREE_RATE
  for (let done = 0; done < size;) {
    const step = Math.min(rate, size - done)
    done += step
    pos += step
    if (kind === 'data') read += step
    t += (step / rate) * 1000
    m = observe(m, t, read, pos)
    forecasts.push({ t, eta: remaining(m, read, readTotal, pos, total) })
  }
}
const end = t

// Once a stretch of each kind has been through, the forecast is within 10%
// of the real time left.
const bothSeen = (45 * GB) / FREE_RATE * 1000 + (2 * GB) / DATA_RATE * 1000
for (const f of forecasts) {
  if (f.t <= bothSeen + 1000 || f.eta === null) continue
  const real = (end - f.t) / 1000
  assert.ok(Math.abs(f.eta - real) <= Math.max(5, real * 0.1), `at ${Math.round(f.t / 1000)} s: forecast ${f.eta} s, real ${Math.round(real)} s`)
}
// The costs found are the disk's.
const c = costs(m)
assert.ok(Math.abs(c.a - 1 / DATA_RATE) / (1 / DATA_RATE) < 0.01, `data cost ${c.a}`)
assert.ok(Math.abs(c.b - 1 / FREE_RATE) / (1 / FREE_RATE) < 0.01, `free cost ${c.b}`)
// At the end nothing is left.
assert.equal(forecasts[forecasts.length - 1].eta, 0)

// Before anything has gone by there is no forecast.
const m0 = observe(newImageEta(), 0, 0, 0)
assert.equal(remaining(m0, 0, readTotal, 0, total), null)
// Free space only so far: data goes at the position pace until some is read.
let m1 = observe(newImageEta(), 0, 0, 0)
for (let i = 1; i <= 10; i++) m1 = observe(m1, i * 1000, 0, i * FREE_RATE)
assert.equal(costs(m1).a, null)
assert.ok(Math.abs(costs(m1).b - 1 / FREE_RATE) < 1e-15)
assert.ok(remaining(m1, 0, readTotal, 10 * FREE_RATE, total) > 0)
// Less than SEEN_BYTES of a kind is not enough to tell its cost.
let m2 = observe(newImageEta(), 0, 0, 0)
m2 = observe(m2, 1000, SEEN_BYTES / 2, SEEN_BYTES / 2)
assert.equal(costs(m2).a, null)
// A slow disk: 4 MiB steps at 1 MiB/s, with events ten times a second, most
// of them with no step. The time of those events is not lost.
const MiB = 1024 * 1024
let ms = observe(newImageEta(), 0, 0, 0)
let at = 0
let rd = 0
for (let step = 0; step < 200; step++) {
  for (let tick = 0; tick < 39; tick++) { at += 100; ms = observe(ms, at, rd, rd) }
  at += 100
  rd += 4 * MiB
  ms = observe(ms, at, rd, rd)
}
const slow = remaining(ms, rd, rd + 100 * MiB, rd, rd + 100 * MiB)
assert.ok(Math.abs(slow - 100) <= 5, `slow disk, 100 MiB left at 1 MiB/s: forecast ${slow} s`)
// Paused for 30 minutes with events still coming: the forecast after the
// pause is what it was before.
let mp = observe(newImageEta(), 0, 0, 0)
let tp = 0
let rp = 0
for (let i = 0; i < 60; i++) { tp += 1000; rp += 200 * MiB; mp = observe(mp, tp, rp, rp) }
const left = 10 * 1024 * MiB
const before = remaining(mp, rp, rp + left, rp, rp + left)
for (let i = 0; i < 1800; i++) { tp += 1000; mp = observe(mp, tp, rp, rp) }
mp = resumed(mp)
mp = observe(mp, tp + 100, rp, rp)
assert.equal(remaining(mp, rp, rp + left, rp, rp + left), before)

// After a pause, the paused minutes are not counted: the next event only
// marks the place, and the costs learnt stay.
const p = observe(resumed(m), end + 3600000, read, pos)
assert.equal(p.t, m.t)
assert.deepEqual(costs(p), costs(m))
// The run starting again (the position goes back) starts the model over.
const again = observe(m, end + 1000, 0, 0)
assert.equal(again.t, 0)
assert.equal(remaining(again, 0, readTotal, 0, total), null)
console.log('imageEta: all passed')
