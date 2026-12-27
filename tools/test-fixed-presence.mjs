// node --disable-warning=ExperimentalWarning tools/test-fixed-presence.mjs
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { stripTypeScriptTypes } from 'node:module'

const source = path => readFileSync(new URL('../harmonyos/entry/src/main/ets/' + path, import.meta.url), 'utf8')
const load = code => import('data:text/javascript,' + encodeURIComponent(stripTypeScriptTypes(code)))
const { FixedPresence } = await load(source('common/FixedPresence.ets'))
const p = new FixedPresence()
assert.equal(p.online(0), false)
assert.equal(p.observe(1, 0), 9000)
assert.equal(p.observe(-2, 13000), 400)
assert.equal(p.online(17400), true)
assert.equal(p.online(20000), false)
assert.equal(p.observe(-1, 20400), 800)
assert.equal(p.online(20400), false)
for (const code of [-3, -4]) {
  p.observe(1, 1000)
  p.observe(code, 2000)
  assert.equal(p.online(2001), false)
}
p.observe(1, 10000)
p.observe(0, 12000)
assert.equal(p.online(12500), true)
assert.equal(p.online(14000), false)
p.observe(1, 15000)
p.observe(0, 16000)
p.observe(0, 16500)
assert.equal(p.online(16501), false)
p.observe(1, 20000)
assert.equal(p.online(19999), false)
p.reset()
assert.equal(p.online(20001), false)
assert.deepEqual([0,1,2,3,4,5,6].map(i=>p.observe(-2,21000+i*5000)), [400,800,1200,1600,2000,0,0])

// Exercise the actual pending verification callbacks without ArkUI rendering.
// A stale response and a rejected promise must both leave the new tunnel alone,
// even when reconnecting to the very same identity.
const page = source('pages/Index.ets')
const methods = page.slice(page.indexOf('  private disconnectByUser('),page.indexOf('  private pollDirect('))
const { Session } = await load('const MoonBridgeService = { DIRECT_HOST: "test" }; export class Session {\n'+methods+'\n}')
for (const error of [false,true]) {
  for (const cancel of [false,true]) {
    const session = new Session()
    const probe = Promise.withResolvers()
    let stops=0, polls=0
    session.bridge = {
      getHostInfo: () => probe.promise,
      directPoll: () => { polls++; return '{}' },
      directStop: () => { stops++ }
    }
    session.directEpoch=1
    session.directActive=true
    session.directExpectedIdentity='same'
    session.openAfterReconnect=true
    session.watchAfterReconnect=true
    const pending=session.verifySavedDirect('same')
    assert.equal(session.directConfirming,true)
    if (cancel) session.disconnectByUser()
    else session.directEpoch++
    if (error) probe.reject(new Error('old connection closed'))
    else probe.resolve('{"online":true,"pairStatus":1,"pairedIdentity":"same"}')
    await pending
    assert.equal(polls,0)
    assert.equal(stops,cancel?1:0)
    assert.equal(session.directConfirming,!cancel)
    assert.equal(session.openAfterReconnect,!cancel)
    assert.equal(session.watchAfterReconnect,!cancel)
  }
}
console.log('Fixed presence and stale tunnel verification passed')

// The tunnel can be ready before the Windows video driver. Exercise real
// page code with a deterministic clock, including a disconnect in backoff.
const { Probe } = await load(`const MoonBridgeService = { DIRECT_HOST: "test" };
const Date = { now: () => 0 };
const setTimeout = fn => fn();
export class Probe { ${methods} }`)
for (const [mode, expectedReads] of [['ready',1],['warming',3],['changed',1],['cancel',1],['timeout',22]]) {
  const p = new Probe()
  let count = 0
  p.directEpoch = 4
  p.directActive = true
  p.bridge = {
    getHostInfo: async () => {
      count++
      if (mode === 'warming' && count === 1) throw new Error('warming up')
      if (mode === 'timeout' || mode === 'cancel' || (mode === 'warming' && count === 2)) return '{"online":false}'
      return JSON.stringify({online:true,pairedIdentity:mode === 'changed' ? 'different' : 'saved'})
    },
    directPoll: () => {
      if (mode === 'cancel') p.directEpoch++
      return '{"State":"connected"}'
    }
  }
  const result = await p.directHostInfo(4)
  assert.equal(count,expectedReads,mode)
  assert.equal(!!p.streamStartupTimedOut,mode === 'timeout')
  assert.equal(result?.pairedIdentity,['cancel','timeout'].includes(mode) ? undefined :
    mode === 'changed' ? 'different' : 'saved')
}
console.log('Host warm-up, bounded retry, cancellation and identity hand-off passed')

// The optional public origin check must not follow redirects or mistake
// HTTP/3 preference for the protocol actually negotiated by the OS.
const diagnostic = source('services/SignalDiagnostics.ets').replace(/^import .*NetworkKit.*$/m, '')
const nativeStub = `
export const requests = []
export let releases = 0
const http = {
  RequestMethod: {HEAD:'HEAD'}, HttpProtocol:{HTTP3:2,HTTP2:1},
  createHttp: () => ({
    request: async (url,options) => {
      requests.push({url,options})
      if (requests.length > 1) throw new Error('sensitive failure details')
      return {responseCode:404,connectionExtraInfo:{networkProtocolName:'HTTP/2.0',isReusedConnection:false}}
    },
    destroy: () => { releases++ }
  })
}
`
const origin = await load(nativeStub + diagnostic)
await origin.timeSignalOrigin('http://example.org', false)
assert.equal(origin.requests.length, 0)
const fallback = await origin.timeSignalOrigin('https://example.org', true)
assert.match(fallback, /实际 HTTP\/2\.0/)
assert.match(fallback, /404/)
assert.deepEqual(origin.requests[0], {
  url:'https://example.org/',
  options:{method:'HEAD',usingProtocol:2,usingCache:false,connectTimeout:5000,readTimeout:6500,maxRedirects:0}
})
const failure = await origin.timeSignalOrigin('https://example.org', false)
assert.doesNotMatch(failure,/sensitive/)
assert.equal(origin.releases,2)
console.log('Origin diagnostic passed')
