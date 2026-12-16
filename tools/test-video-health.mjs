// node (22.13+) tools/test-video-health.mjs
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { stripTypeScriptTypes } from 'node:module'

const source = new URL('../harmonyos/entry/src/main/ets/common/VideoHealth.ets', import.meta.url)
const code = stripTypeScriptTypes(readFileSync(source, 'utf8'))
const { VideoHealth } = await import('data:text/javascript,' + encodeURIComponent(code))
const v = new VideoHealth()
assert.equal(v.loss(-1, 0), -1)
assert.equal(v.loss(1000, 10), -1)
assert.equal(v.loss(2000, 40), 0.03)
assert.equal(v.loss(2000, 40), -1)
assert.equal(v.loss(2099, 42), -1)
assert.equal(v.loss(15, 0), -1)
assert.equal(v.loss(515, 0), 0)

function checkWindow(meter, start, losses, hostMs = 5) {
  return losses.map((loss, i) => meter.warning(start + i * 1000, loss, hostMs, 20000)).filter(Boolean)
}
const bad = [0.03, 0.05, 0.04, 0, 0.03]
assert.deepEqual(checkWindow(v, 0, [-1, -1, -1, -1, -1]), [])
assert.deepEqual(checkWindow(v, 5000, [0, 0, 0, 0, 0.5]), [])
assert.match(checkWindow(v, 10000, bad)[0], /16\.0 Mbps/)
assert.deepEqual(checkWindow(v, 15000, bad), [])
assert.match(checkWindow(v, 30000, [0, 0, 0, 0, 0], 110)[0], /电脑负载/)
assert.deepEqual(checkWindow(v, 50000, bad), [])
const input = new VideoHealth()
assert.equal(input.frameGap(0, 0xfffffff0, 5), -1)
assert.equal(input.frameGap(1000, 84, 101), 0.04)
assert.equal(input.frameGap(2000, 184, 201), 0)
assert.equal(input.frameGap(3000, 184, 201), -1)
assert.equal(input.frameGap(4000, 188, 205), -1)
assert.equal(input.frameGap(5000, 1, 1), -1)
assert.equal(input.frameGap(6000, 501, 5), -1)
assert.equal(input.frameGap(9500, 601, 95), -1)
assert.equal(input.frameGap(10500, -1, 0), -1)
assert.equal(input.frameGap(11500, 10, 1), -1)
for (let i = 1; i <= 5; i++) {
  const now = i * 1000 + 11500
  const gap = input.frameGap(now, 10 + i*120, 1 + i*115)
  const message = input.warning(now, 0, 6, 10000, gap)
  if (i < 5) assert.equal(message, '')
  else assert.match(message, /画面缺失.*8\.0 Mbps/)
}
assert.equal(input.suggestedRate(18000), 8000)
assert.equal(input.suggestedRate(46500), 0)
const floor = new VideoHealth()
for (let i = 1; i <= 5; i++) floor.warning(i*1000, 0, 6, 5000, 0.12)
assert.equal(floor.suggestedRate(5000), 0)
const host = new VideoHealth()
for (let i = 1; i <= 5; i++) host.warning(i*1000, 0, 130, 10000, 0.1)
assert.equal(host.suggestedRate(5000), 0)
console.log('VideoHealth passed')
