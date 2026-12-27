// Run the actual Harmony page methods without a device, credentials or network.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { stripTypeScriptTypes } from 'node:module'

const source = readFileSync(new URL('../harmonyos/entry/src/main/ets/pages/StreamPage.ets', import.meta.url), 'utf8')
const methods = ['editQuality', 'applyQuality', 'releaseHeldKeys', 'requestStop', 'guestCurrent', 'resumeDesktop'].map(name => {
  const match = source.match(new RegExp('^  (?:private )?(?:async )?' + name + '\\([\\s\\S]*?^  }', 'm'))
  assert.ok(match, name)
  return match[0]
})
const code = 'return ' + stripTypeScriptTypes('class Page {\n guestGeneration = -1;\n' + methods.join('\n') + '\n}')
const noop = () => {}
const Page = Function('AppStorage', 'MoonBridgeService', 'HostStore', 'hilog', code)(
  {set: noop}, {DIRECT_HOST: 'direct'},
  {isGuest: () => false, directRoute: () => ['paired', 'LD-F-test'], load: () => [
    {address: 'direct', pairedIdentity: 'paired', paired: true}
  ]}, {info: noop})

for (const scenario of ['normal', 'exit', 'different host']) {
  let release
  const stopped = new Promise(resolve => { release = resolve })
  const events = []
  const page = Object.assign(new Page(), {
    streamWidth: 1280, streamHeight: 720, streamFps: 60, streamBitrate: 10000,
    liveRateControl: true, address: 'direct', appId: 1, activeIdentity: 'paired',
    connected: true, streamEpoch: 1, resumeTimer: -1, heldKeys: new Set(), mappedDown: new Set(),
    closeControls: noop, cancelScreenTouches: noop, closeWheel: noop, stopStatsPolling: noop,
    armResumeTimeout: noop, listenForStream: noop, xController: {getXComponentSurfaceId: noop},
    returnToDevices: () => events.push('back'),
    startStream() { events.push([this.streamWidth, this.streamHeight, this.streamFps, this.streamBitrate, this.liveRateControl]) },
    bridge: {
      stopConnection() { events.push('stop'); return stopped },
      clearEventCallback: noop, setSurfaceId: noop, markStreamPaused: noop,
      getHostInfo: async () => JSON.stringify({online: true, pairStatus: 1, runningGameId: 1,
        pairedIdentity: scenario === 'different host' ? 'wrong' : 'paired'})
    }
  })
  page.editQuality()
  page.editSize = '1920×1200'
  page.editQuality()
  assert.equal(page.editSize, '1280×720')
  Object.assign(page, {editSize: '2560×1600', editFps: 90, editKbps: 18000, editAuto: false})
  page.applyQuality()
  page.applyQuality()
  assert.deepEqual(events, ['stop'])
  if (scenario === 'exit') page.requestStop()
  release()
  await new Promise(resolve => setImmediate(resolve))
  assert.deepEqual(events, scenario === 'exit' ? ['stop'] : scenario === 'normal'
    ? ['stop', [2560, 1600, 90, 18000, false]] : ['stop', 'back'])
}
console.log('Stream quality draft, single restart, cancellation and identity checks passed')
