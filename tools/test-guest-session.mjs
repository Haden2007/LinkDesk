// node --disable-warning=ExperimentalWarning tools/test-guest-session.mjs
// Run the real Index, AppListPage, StreamPage, HostStore and bridge lifecycle methods.
// All platform I/O lives in this fixture. No camera, router, peer or network.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { stripTypeScriptTypes } from 'node:module'
import test from 'node:test'

const source = path => readFileSync(new URL('../harmonyos/entry/src/main/ets/' + path, import.meta.url), 'utf8')
  .replaceAll('\r', '')
const index = source('pages/Index.ets')
const appList = source('pages/AppListPage.ets')
const bridge = source('services/MoonBridgeService.ets')
const stream = source('pages/StreamPage.ets')
const plain = path => source(path).replace(/^export /gm, '')
const routeParams = plain('common/AppTheme.ets').match(/^class RouteParams \{.*?^\}/ms)?.[0]
assert.ok(routeParams, 'RouteParams class missing')
const direct = '127.0.0.2'
const makeCode = (kind, seed) => 'LD-' + kind + '-' + Buffer.alloc(18, seed).toString('base64url') + '.' +
  Buffer.from('https://guest.test.invalid').toString('base64url') + '.' + Buffer.alloc(32, seed).toString('base64url')
const originalCode = makeCode('F', 1)
const saved = { name: 'saved PC', address: direct, paired: true, online: true, pairedIdentity: 'saved', manual: true }
const lan = { ...saved, name: 'LAN', address: '192.0.2.10', pairedIdentity: 'lan' }
const info = (peer, state = 1) => JSON.stringify({
  online: true, hostname: peer + ' PC', pairedIdentity: peer, pairStatus: state, runningGameId: 0
})
const flush = () => new Promise(resolve => setImmediate(resolve))

function methods(text, names) {
  return names.map(name => {
    const begin = text.search(new RegExp('^  (?:private )?(?:async )?' + name + '\\(', 'm'))
    const end = text.indexOf('\n  }', begin)
    assert.ok(begin >= 0 && end > begin, 'method missing: ' + name)
    return text.slice(begin, end + 4)
  }).join('\n')
}

function scalarFields(text, struct) {
  const fields = text.slice(text.indexOf('struct ' + struct + ' {'), text.indexOf('\n  aboutToAppear()'))
  return Array.from(fields.matchAll(/^  (?:@State )?(?:private )?(\w+): (?:boolean|string|number) = (true|false|-?\d+|'[^']*');$/gm),
    match => match[1] + ' = ' + match[2] + ';').join('\n')
}

const build = Function('PersistentStorage', 'AppStorage', 'moonbridge', 'router', 'AlertDialog', 'promptAction',
  'scanBarcode', 'setInterval', 'clearInterval', 'setTimeout', stripTypeScriptTypes([
    plain('services/HostStore.ets'), plain('common/Invitation.ets'),
    index.slice(index.indexOf('function reusableInvitation('), index.indexOf('@CustomDialog')),
    'const scanCore = { ScanType: { QR_CODE: 1 } }; const hilog = { info() {} };', routeParams,
    'const getContext = () => ({ filesDir: "" });',
    'const HostMenuDialog = props => props, DialogAlignment = { Center: 1 };',
    'class CustomDialogController { constructor(options) { this.actions = options.builder } open() {} close() {} }',
    'class MoonBridgeService { static DIRECT_HOST = "127.0.0.2"; directGeneration = 0;',
    methods(bridge, ['directStart', 'directPoll', 'directStop']), '}',
    'class DevicePage {', scalarFields(index, 'Index'),
    methods(index, [
      'cancelFixedRetry', 'publishHosts', 'refreshOne', 'applyHostInfo', 'closeSheet', 'onBackPress',
      'startPairing', 'openPairedHost', 'onHostClick',
      'rememberDirectHost', 'trySavedDirect', 'startDirect', 'disconnectByUser', 'directHostInfo',
      'advanceDirectEpoch', 'verifySavedDirect', 'pollDirect', 'scanInvitation', 'connectInvitation', 'addManualHost',
      'usesFixedInvitation', 'openHostMenu', 'showHostDetails', 'testHost', 'confirmDeleteHost'
    ]), '}',
    'class DesktopPage {', scalarFields(appList, 'AppListPage'),
    methods(appList, ['aboutToAppear', 'onPageHide', 'enterDesktop']), '}'
  ].join('\n')) + '\nreturn { HostStore, DevicePage, DesktopPage, MoonBridgeService }')

function fixture() {
  const values = new Map(Object.entries({
    moonHostList: JSON.stringify([saved, lan]), moonHost: lan.address,
    recentHosts: JSON.stringify([lan.address, direct]), hiddenLanHosts: '[]',
    directReconnect: saved.pairedIdentity + ' ' + originalCode
  }))
  const writes = [], starts = [], routes = [], dialogs = [], messages = []
  const timers = new Map()
  const state = {
    result: 0, peer: 'visitor', paired: true, stops: 0, transfersClosed: 0, reads: 0, nextTimer: 0, backs: 0,
    phase: 'closed', value: '', scan: originalCode,
    hostInfo: async () => info(state.peer, state.paired ? 1 : 0),
    pairBegin: async () => 'READY',
    pairComplete: async () => { state.paired = true; return 'PAIRED' },
    appList: async () => JSON.stringify({ apps: [{ id: 1, title: 'Desktop' }] })
  }
  const pushUrl = route => { routes.push(route) }
  const { HostStore: store, DevicePage, DesktopPage, MoonBridgeService } = build({
    persistProp(key, value) { if (!values.has(key)) values.set(key, value) }
  }, {
    get: key => values.get(key),
    setOrCreate(key, value) { values.set(key, value); writes.push([key, value]) }
  }, {
    directStart(code, temporary) {
      starts.push({ code, temporary })
      if (state.result === 0) state.phase = 'starting'
      return state.result
    },
    directStop() { state.stops++; state.phase = 'closed' },
    directPoll() { return JSON.stringify({ State: state.phase, Value: state.value, Answer: '' }) }
  }, {
    pushUrl, replaceUrl: pushUrl, back() { state.backs++ },
    // Delay automatic entry until the test installs its pending callback.
    getParams: () => ({ ...routes.at(-1)?.params, enterDesktop: false })
  }, { show: dialog => dialogs.push(dialog) },
  { showToast: event => messages.push(event.message) },
  { startScanForResult: async () => ({ originalValue: await state.scan }) },
  fn => { timers.set(++state.nextTimer, fn); return state.nextTimer }, id => timers.delete(id), fn => fn())
  const native = Object.assign(new MoonBridgeService(), {
    ensureInit() {},
    getHostInfo(address) { state.reads++; return state.hostInfo(address) },
    pairBegin: address => state.pairBegin(address),
    pairComplete: address => state.pairComplete(address),
    getAppList: address => state.appList(address),
    markStreamPaused() {}
  })
  const page = Object.assign(new DevicePage(), {
    bridge: native, pageVisible: true, networkKey: 'wifi', tab: 1, nearby: [], hosts: store.visible(),
    transfers: { disconnect() { state.transfersClosed++ } }, presence: { reset() {} },
    getUIContext: () => ({ getHostContext: () => ({}) }), generatePin: () => 'fixture',
    refreshHosts() { this.publishHosts() }
  })
  const desktop = Object.assign(new DesktopPage(), { bridge: native })
  const original = new Map(values)
  const tick = async (phase, value = '') => {
    state.phase = phase
    state.value = value
    assert.equal(timers.size, 1, 'one polling loop per active tunnel')
    timers.values().next().value()
    await flush()
  }
  const connect = async () => tick('connected', 'IPv4 host/host')
  const close = async () => { page.disconnectByUser(); await tick('closed') }
  function restored() {
    assert.equal(page.guestConnection, false)
    assert.equal(store.isGuest(), false)
    assert.equal(page.directActive, false)
    assert.equal(page.directConnected, false)
    assert.equal(timers.size, 0)
    assert.deepEqual(values, original)
    assert.deepEqual(writes, [], 'temporary data must never be persisted, even briefly')
    assert.deepEqual(store.directRoute(), ['saved', originalCode])
    assert.deepEqual(store.load(), [saved, lan])
  }
  return { page, desktop, store, state, writes, starts, routes, dialogs, messages, tick, connect, close, restored }
}

for (const input of ['manual', 'scan']) {
  test('explicit temporary ' + input + ' bypasses an identical saved code', async () => {
    const f = fixture()
    const { page, store, state } = f
    page.temporaryChoice = true
    assert.equal(page.trySavedDirect(), false)
    if (input === 'scan') await page.scanInvitation()
    else { page.manualAddress = originalCode; await page.addManualHost(true) }
    assert.deepEqual(f.starts, [{ code: originalCode, temporary: true }])
    assert.equal(page.directCode, '')
    assert.equal(page.manualAddress, '')
    assert.equal(page.temporaryChoice, false)
    assert.deepEqual(store.directRoute(), [])
    assert.deepEqual(page.hosts, [lan])
    assert.equal(page.trySavedDirect('saved', true, false, true), false)
    state.paired = false
    await f.connect()
    assert.deepEqual(f.routes.map(r => r.url), ['pages/AppListPage'])
    assert.equal(store.load().find(x => x.address === direct).pairedIdentity, state.peer)
    assert.equal(page.returningFromFixedDesktop, false)
    assert.equal(page.startDirect(originalCode), false)
    assert.equal(f.starts.length, 1)
    await f.close()
    f.restored()
    // An explicit stop and the eventual transport close can both request
    // idempotent cleanup. No cleanup at all would leave the old transfer live.
    assert.ok(state.transfersClosed > 0)
  })
}

for (const code of [makeCode('D', 3), 'LD-I1-' + 'x'.repeat(96), 'LD4-O-test', 'LD6P-O-test']) {
  test(code.slice(0, 6) + ' one-off offer never replaces the saved route', async () => {
    const f = fixture()
    f.page.manualAddress = code
    await f.page.addManualHost(true)
    assert.deepEqual(f.starts, [{ code, temporary: true }])
    assert.equal(f.page.directCode, '')
    await f.tick('error', 'fixedSetupTimeout')
    assert.equal(f.page.manualAddress, '', 'the previous one-off invitation stayed in the address field')
    assert.equal(f.routes.length, 0)
    f.restored()
  })
}

test('failed start, plain address rejection and retry do not consume saved state', async () => {
  const f = fixture()
  f.page.temporaryChoice = true
  f.page.manualAddress = lan.address
  await f.page.addManualHost(true)
  assert.equal(f.starts.length, 0)
  for (const result of [-1, 1, 2]) {
    f.state.result = result
    assert.equal(f.page.startDirect(originalCode), false)
    assert.equal(f.page.temporaryChoice, true)
    f.restored()
  }
  f.state.result = 0
  assert.equal(f.page.startDirect(originalCode), true)
  assert.equal(f.store.isGuest(), true)
  await f.close()
  f.restored()
})

test('a guest timeout restores the original PC and a subsequent scan resumes it normally', async () => {
  const f = fixture()
  f.page.temporaryChoice = true
  f.page.connectInvitation(originalCode)
  f.state.hostInfo = async () => '{"online":false}'
  await f.connect()
  assert.equal(f.page.streamStartupTimedOut, true)
  assert.equal(f.state.phase, 'closed')
  assert.equal(f.routes.length, 0)
  await f.tick('closed')
  f.restored()
  f.state.hostInfo = async () => info('saved')
  await f.page.scanInvitation()
  assert.equal(f.starts.at(-1).temporary, false)
  assert.equal(f.page.directExpectedIdentity, 'saved')
  await f.connect()
  assert.equal(f.routes.length, 1)
  assert.equal(f.page.returningFromFixedDesktop, true)
  assert.deepEqual(f.store.directRoute(), ['saved', originalCode])
})

for (const kind of ['F', 'R']) {
  test('normal ' + kind + ' invitation still pairs, saves and opens the new host', async () => {
    const f = fixture()
    const fresh = makeCode(kind, 4)
    f.state.paired = false
    f.page.connectInvitation(fresh)
    assert.deepEqual(f.starts, [{ code: fresh, temporary: false }])
    assert.equal(f.page.directCode, fresh)
    await f.connect()
    assert.equal(f.routes.length, 1)
    assert.deepEqual(f.store.directRoute(), [f.state.peer, fresh])
    assert.equal(f.store.lastAddress(), direct)
    await f.close()
    assert.deepEqual(f.store.directRoute(), [f.state.peer, fresh])
  })
}

for (const step of ['pairBegin', 'pairComplete']) {
  test('closing during ' + step + ' does not open a desktop when the reply arrives', async () => {
    const f = fixture()
    const pending = Promise.withResolvers()
    f.state[step] = () => pending.promise
    f.state.paired = false
    f.page.startDirect(makeCode('D', 2))
    await f.connect()
    assert.equal(f.page.overlayMode, 'pair')
    if (step === 'pairBegin') f.page.closeSheet()
    else assert.equal(f.page.onBackPress(), true)
    assert.equal(f.page.onBackPress(), false)
    pending.resolve(step === 'pairBegin' ? 'READY' : 'PAIRED')
    await flush()
    assert.equal(f.routes.length, 0)
    assert.equal(f.page.pairPin, '')
    assert.equal(f.page.pairStatus, '')
    await f.close()
    f.restored()
  })
}

test('final device validation and native error details are safe for the pairing sheet', async () => {
  for (const reason of ['FAILED:pairchallenge', 'FAILED:clientpairingsecret', 'FAILED:private-detail']) {
    const f = fixture()
    f.state.pairComplete = async () => reason
    f.state.paired = false
    f.page.startDirect(makeCode('D', 2))
    await f.connect()
    assert.equal(f.routes.length, 0)
    assert.ok(f.page.pairStatus.length > 0)
    assert.doesNotMatch(f.page.pairStatus, /FAILED|private-detail/)
    if (!reason.includes('private')) assert.match(f.page.pairStatus, /设备身份/)
    await f.close()
    f.restored()
  }
})

for (const step of ['hostInfo', 'pairBegin', 'pairComplete']) {
  test('an obsolete ' + step + ' must not stall or mutate the next guest', async () => {
    const f = fixture()
    const pending = Promise.withResolvers()
    const original = f.state[step]
    let entered = false
    f.state[step] = () => { entered = true; return pending.promise }
    f.state.paired = false
    f.page.startDirect(makeCode('D', 2))
    await f.connect()
    assert.equal(entered, true)
    await f.close()
    f.restored()
    f.state[step] = original
    f.state.peer = 'new'
    f.state.paired = true
    f.page.startDirect(makeCode('D', 3))
    await f.connect()
    const opened = f.routes.length
    pending.resolve(step === 'hostInfo' ? info('old') : step === 'pairBegin' ? 'READY' : 'PAIRED')
    await flush()
    assert.equal(opened, 1, step + ' blocked the new session before its old callback settled')
    assert.equal(f.routes.length, 1)
    assert.equal(f.store.load().find(x => x.address === direct).pairedIdentity, 'new')
    assert.equal(f.state.phase, 'connected')
    await f.close()
    f.restored()
  })
}

for (const step of ['hostInfo', 'pairBegin']) {
  test('a rejected old ' + step + ' cannot release a newer in-flight operation', async () => {
    const f = fixture()
    const old = Promise.withResolvers()
    const fresh = Promise.withResolvers()
    const busy = step === 'hostInfo' ? 'checkingAddress' : 'openingHost'
    let count = 0
    f.state.paired = step === 'hostInfo'
    f.state[step] = () => ++count === 1 ? old.promise : fresh.promise
    f.page.startDirect(makeCode('D', 6))
    await f.connect()
    assert.equal(count, 1)
    await f.close()
    assert.equal(f.page[busy], false, 'close must release the previous UI guard')
    f.state.peer = 'new'
    f.page.startDirect(makeCode('D', 7))
    await f.connect()
    assert.equal(count, 2)
    const messages = f.messages.length
    old.reject(Error('old request closed'))
    await flush()
    assert.equal(f.page[busy], true, 'a stale finally released the newer UI guard')
    assert.equal(f.messages.length, messages, 'obsolete error escaped into the new session')
    assert.equal(f.routes.length, 0)
    fresh.resolve(step === 'hostInfo' ? info('new') : 'READY')
    await flush()
    assert.equal(f.routes.length, 1)
    assert.equal(f.page[busy], false)
    await f.close()
    f.restored()
  })
}

test('late rejection of an old fixed pairing cannot erase it during a new guest session', async () => {
  const f = fixture()
  const infoRequest = Promise.withResolvers()
  f.state.hostInfo = () => infoRequest.promise
  assert.equal(f.page.trySavedDirect('saved', true), true)
  await f.connect()
  assert.equal(f.page.directConfirming, true)
  await f.close()
  f.state.hostInfo = async () => info('visitor')
  f.page.startDirect(makeCode('D', 8))
  await f.connect()
  assert.equal(f.routes.length, 1)
  infoRequest.resolve(info('saved', 0))
  await flush()
  assert.equal(f.state.phase, 'connected')
  assert.equal(f.routes.length, 1)
  await f.close()
  f.restored()
})

for (const step of ['manual', 'click', 'pairing']) {
  for (const outcome of ['resolve', 'reject']) {
    test('old LAN ' + step + ' ' + outcome + ' cannot open or interrupt the visitor', async () => {
      const f = fixture()
      const old = Promise.withResolvers()
      let issued = false
      const delay = () => { issued = true; return old.promise }
      f.state.hostInfo = address => address === direct ? info('visitor') :
        step === 'pairing' ? info('lan') : delay()
      f.state.pairBegin = delay
      f.page.manualAddress = lan.address
      const operation = step === 'manual' ? f.page.addManualHost(true) :
        f.page.onHostClick({ ...lan, online: step === 'pairing', paired: step !== 'pairing' })
      await flush()
      assert.equal(issued, true)
      // Ignore pre-guest LAN writes explicitly requested by this user.
      f.writes.length = 0
      f.page.startDirect(makeCode('D', 9))
      await f.connect()
      assert.deepEqual(f.routes.map(r => r.params.address), [direct])
      const count = f.messages.length
      if (outcome === 'reject') old.reject(Error('old LAN request failed'))
      else old.resolve(step === 'pairing' ? 'ALREADY_PAIRED' : info('lan'))
      await operation
      await flush()
      assert.equal(f.messages.length, count)
      assert.equal(f.page.overlayMode, 'none')
      assert.deepEqual(f.routes.map(r => r.params.address), [direct])
      await f.close()
      f.restored()
    })
  }
}

test('independent LAN discovery continues during an active guest session', async () => {
  const f = fixture()
  f.page.startDirect(makeCode('D', 10))
  await f.connect()
  const fresh = { ...lan, name: 'updated LAN' }
  f.state.hostInfo = async () => JSON.stringify({ ...JSON.parse(info('lan')), hostname: fresh.name })
  await f.page.refreshOne({ ...lan }, f.page.refreshGeneration)
  assert.deepEqual(f.store.load().find(x => x.address === lan.address), fresh)
  assert.equal(f.store.load().find(x => x.address === direct).pairedIdentity, 'visitor')
  await f.close()
  assert.deepEqual(f.store.directRoute(), ['saved', originalCode])
  assert.deepEqual(f.store.load(), [saved, fresh])
})

for (const timing of ['current', 'expired', 'replaced']) {
  test('deletion confirmation belongs only to its ' + timing + ' guest generation', async () => {
    const f = fixture()
    f.page.startDirect(makeCode('D', 3))
    await f.connect()
    const record = f.store.load().find(x => x.address === direct)
    f.page.confirmDeleteHost(record)
    const confirm = f.dialogs.at(-1).primaryButton.action
    if (timing !== 'current') await f.close()
    if (timing === 'replaced') {
      f.page.startDirect(makeCode('D', 4))
      await f.connect()
    }
    const stops = f.state.stops
    confirm()
    if (timing === 'current') {
      assert.equal(f.state.phase, 'closed')
      assert.deepEqual(f.store.load(), [lan])
      await f.tick('closed')
    } else {
      assert.equal(f.state.stops, stops)
      if (timing === 'replaced') {
        assert.equal(f.store.load().some(x => x.address === direct), true)
        await f.close()
      }
    }
    f.restored()
  })
}

test('a saved-host deletion dialog cannot delete a later visitor at the same address', async () => {
  const f = fixture()
  f.page.confirmDeleteHost(f.store.load()[0])
  const confirm = f.dialogs.at(-1).primaryButton.action
  f.state.peer = saved.pairedIdentity
  f.page.startDirect(makeCode('D', 4))
  await f.connect()
  confirm()
  assert.equal(f.state.phase, 'connected')
  assert.equal(f.store.load().some(x => x.address === direct), true)
  await f.close()
  f.restored()
})

for (const action of ['onDelete', 'onWatch', 'onOpen', 'onDetails']) {
  test('stale guest menu cannot target the fixed profile via ' + action, async () => {
    const f = fixture()
    f.state.peer = saved.pairedIdentity
    f.page.startDirect(makeCode('D', 4))
    await f.connect()
    f.page.openHostMenu(f.store.load().find(x => x.address === direct))
    const oldAction = f.page.hostMenuDialog.actions[action]
    await f.close()
    oldAction()
    // A late delete is especially risky when both profiles have the same ID.
    if (action === 'onDelete') f.dialogs.at(-1)?.primaryButton?.action()
    await flush()
    assert.equal(f.starts.length, 1, 'expired action reopened the persistent tunnel')
    assert.equal(f.dialogs.length, 0, 'expired action opened a dialog for the wrong profile')
    f.restored()
  })
}

for (const method of ['showHostDetails', 'testHost']) {
  for (const outcome of ['resolve', 'reject']) {
    test('a late guest ' + method + ' ' + outcome + ' cannot reveal obsolete details', async () => {
      const f = fixture()
      f.page.startDirect(makeCode('D', 3))
      await f.connect()
      const old = Promise.withResolvers()
      f.state.hostInfo = () => old.promise
      const pending = f.page[method](f.store.load().find(x => x.address === direct))
      await f.close()
      const count = f.messages.length
      if (outcome === 'resolve') old.resolve(info('visitor'))
      else old.reject(Error('old transport expired'))
      await pending
      assert.equal(f.dialogs.length, 0)
      assert.equal(f.messages.length, count)
      f.restored()
    })
  }
}

test('a delayed scan cannot lose the temporary choice on an intervening connection', async () => {
  const f = fixture()
  const old = Promise.withResolvers()
  f.state.scan = old.promise
  f.page.temporaryChoice = true
  const scanning = f.page.scanInvitation()
  await flush()
  f.page.startDirect(makeCode('D', 5))
  await f.close()
  old.resolve(originalCode)
  await scanning
  assert.equal(f.starts.length, 1, 'old scan started a persistent session')
  f.restored()
})

for (const result of ['resolve', 'reject']) {
  test('changing the temporary choice invalidates a pending scan: ' + result, async () => {
    const f = fixture()
    const scan = Promise.withResolvers()
    f.state.scan = scan.promise
    f.page.temporaryChoice = true
    const pending = f.page.scanInvitation()
    assert.equal(f.page.scanningInvitation, true)
    f.page.temporaryChoice = false
    if (result === 'resolve') scan.resolve(originalCode)
    else scan.reject(Error('old scan'))
    await pending
    assert.equal(f.page.scanningInvitation, false)
    assert.deepEqual(f.starts, [])
    assert.deepEqual(f.messages, [])
    f.restored()
  })
}

test('normal fixed removal still needs explicit confirmation and clears its route', () => {
  const f = fixture()
  f.page.confirmDeleteHost(f.store.load()[0])
  f.dialogs.at(-1).secondaryButton.action()
  f.restored()
  f.dialogs.at(-1).primaryButton.action()
  assert.deepEqual(f.store.load(), [lan])
  assert.equal(f.store.directRoute().includes(originalCode), false)
})

for (const outcome of ['hide', 'switch', 'wrongIdentity', 'valid']) {
  test('desktop entry verifies the live guest before remembering its address: ' + outcome, async () => {
    const f = fixture()
    f.page.startDirect(makeCode('D', 5))
    await f.connect()
    f.desktop.aboutToAppear()
    f.routes.length = 0
    const apps = Promise.withResolvers()
    f.state.appList = () => apps.promise
    if (outcome === 'wrongIdentity') f.state.peer = 'different'
    const entering = f.desktop.enterDesktop(true, true)
    await flush()
    if (outcome === 'hide') f.desktop.onPageHide()
    if (outcome === 'switch') await f.close()
    apps.resolve('{"apps":[{"title":"Desktop","id":1}]}')
    await entering
    assert.equal(f.routes.length, outcome === 'valid' ? 1 : 0)
    if (outcome === 'valid') {
      assert.equal(f.routes[0].url, 'pages/StreamPage')
      assert.equal(f.routes[0].params.viewOnly, true)
    }
    if (outcome !== 'switch') await f.close()
    f.restored()
  })
}

// The same computer can be opened once as a visitor and also have a fixed
// invitation. A matching ID alone is insufficient to resume a guest stream.
// Only route and lifecycle logic run. No actual connections, surfaces or media.
const appear = methods(stream, ['aboutToAppear'])
const setup = appear.slice(appear.indexOf('const params = router.getParams()'), appear.indexOf('this.bridge.setViewOnly('))
assert.ok(setup.includes('this.address = params.address'))
const resumePage = Function('HostStore', 'MoonBridgeService', 'hilog', 'router', 'setTimeout', 'clearTimeout', 'promptAction',
  stripTypeScriptTypes(['const display = { getDefaultDisplaySync: () => ({ supportedRefreshRates: [60] }) };',
    'class ResumePage {', scalarFields(stream, 'StreamPage'),
    'readRoute() {', setup, '}',
    methods(stream, ['resumeDesktop', 'armResumeTimeout', 'endResume', 'onPageShow', 'guestCurrent', 'startStream',
      'listenForStream', 'returnToDevices', 'requestStop', 'closeControls']), '}'].join('\n')) +
  '\nreturn ResumePage')

function screenFor(f, realStartup = false) {
  assert.equal(f.routes.at(-1).url, 'pages/StreamPage')
  const calls = [], timers = []
  let listener
  const ResumePage = resumePage(f.store, { DIRECT_HOST: direct }, { info() {} },
    { getParams: () => f.routes.at(-1).params, back: () => calls.push('back') }, fn => timers.push(fn), () => {},
    { showToast: event => f.messages.push(event.message) })
  const screen = Object.assign(new ResumePage(), {
    bridge: Object.assign(f.page.bridge, {
      resumeTunnel() { calls.push('fixed invitation'); return true },
      setEventCallback(fn) { listener = fn },
      clearEventCallback() { listener = undefined },
      async stopConnection() {},
      setSurfaceId() {}
    }),
    xController: { getXComponentSurfaceId() { return 'fixture' } },
    exitFullscreen() {}, enterFullscreen() { calls.push('foreground') },
    startStatsPolling() { calls.push('stats') }
  })
  if (!realStartup) screen.startStream = () => calls.push('start')
  screen.readRoute()
  screen.resumeIdentity = screen.activeIdentity
  return { calls, timers, screen, listener: () => listener }
}

for (const scenario of ['live', 'closed', 'new guest', 'stop pending', 'probe pending', 'timeout', 'live timeout']) {
  test('guest foreground resume when the saved PC has the same identity: ' + scenario, async () => {
    const f = fixture()
    f.state.peer = saved.pairedIdentity
    f.page.startDirect(makeCode('D', 7))
    await f.connect()
    const generation = f.page.bridge.directGeneration
    assert.equal(f.routes.at(-1).params.guestGeneration, generation, 'Index omitted the guest generation')
    f.desktop.aboutToAppear()
    await f.desktop.enterDesktop(true, true)
    assert.equal(f.routes.at(-1).url, 'pages/StreamPage')
    assert.equal(f.routes.at(-1).params.guestGeneration, generation, 'AppListPage omitted the guest generation')
    const { screen, calls, timers } = screenFor(f)
    assert.equal(screen.guestGeneration, generation)
    assert.equal(screen.resumeIdentity, saved.pairedIdentity)
    const epoch = screen.streamEpoch
    if (scenario === 'timeout' || scenario === 'live timeout') {
      screen.armResumeTimeout(epoch, 8000, true)
      if (scenario === 'timeout') await f.close()
      timers[0]()
    } else if (scenario === 'probe pending' || scenario === 'stop pending') {
      const old = Promise.withResolvers()
      if (scenario === 'stop pending') screen.stopTask = old.promise
      else f.state.hostInfo = () => old.promise
      const check = screen.resumeDesktop(epoch)
      await flush()
      await f.close()
      old.resolve(info('saved'))
      await check
    } else {
      if (scenario !== 'live') await f.close()
      if (scenario === 'new guest') {
        f.page.startDirect(makeCode('D', 8))
        await f.connect()
      }
      await screen.resumeDesktop(epoch)
    }
    assert.deepEqual(calls, [scenario === 'live' ? 'start' : 'back'])
    if (f.page.directActive) await f.close()
    f.restored()
  })
}

for (const scenario of ['fixed', 'guest replaces fixed', 'LAN alongside guest']) {
  test('ordinary foreground resume respects temporary session boundaries: ' + scenario, async () => {
    const f = fixture()
    const local = scenario === 'LAN alongside guest'
    f.state.peer = saved.pairedIdentity
    if (local) f.page.startDirect(makeCode('D', 5))
    else await f.page.scanInvitation()
    await f.connect()
    if (local) {
      f.state.peer = lan.pairedIdentity
      f.page.openPairedHost(lan, true)
    }
    f.desktop.aboutToAppear()
    await f.desktop.enterDesktop(true, true)
    const { calls, screen } = screenFor(f)
    assert.equal(screen.guestGeneration, -1)
    assert.equal(screen.resumeIdentity, local ? lan.pairedIdentity : saved.pairedIdentity)
    if (scenario === 'guest replaces fixed') {
      await f.close()
      f.page.startDirect(makeCode('D', 6))
      await f.connect()
    }
    await screen.resumeDesktop(screen.streamEpoch)
    assert.deepEqual(calls, local ? ['start'] : scenario === 'fixed' ? ['fixed invitation', 'start'] : ['back'])
    await f.close()
    assert.deepEqual(f.store.directRoute(), ['saved', originalCode])
    if (local) assert.deepEqual(f.store.load().find(x => x.address === direct), saved)
  })
}

for (const scenario of ['active', 'expired before foreground', 'replaced before event', 'stopped before event']) {
  test('foreground and queued connected events belong to one stream: ' + scenario, async () => {
    const f = fixture()
    f.state.peer = saved.pairedIdentity
    f.page.startDirect(makeCode('D', 7))
    await f.connect()
    f.desktop.aboutToAppear()
    await f.desktop.enterDesktop(true, true)
    const { screen, listener, calls, timers } = screenFor(f)
    screen.leftToBackground = true
    screen.exiting = true
    if (scenario === 'expired before foreground') await f.close()
    screen.onPageShow()
    await flush()
    if (scenario === 'expired before foreground') {
      assert.deepEqual(calls, ['back'])
      assert.equal(timers.length, 0)
    } else {
      assert.deepEqual(calls, ['foreground', 'start'])
      const notify = listener()
      if (scenario === 'replaced before event') {
        await f.close()
        f.page.startDirect(makeCode('D', 8))
        await f.connect()
      }
      if (scenario === 'stopped before event') screen.requestStop()
      notify('connected', '')
      assert.equal(screen.connected, scenario === 'active')
      const tail = scenario === 'active' ? ['stats'] : scenario === 'replaced before event' ? ['back'] : []
      // Invoke even cleared timers to model callbacks already queued by ArkUI.
      for (const callback of timers.slice()) callback()
      assert.deepEqual(calls, ['foreground', 'start', ...tail])
      assert.equal(listener() === notify, scenario === 'active')
      await f.close()
    }
    f.restored()
  })
}

for (const transition of ['guest to fixed', 'guest to guest', 'fixed to guest']) {
  test('a stale device route is rejected before probing the new profile: ' + transition, async () => {
    const f = fixture()
    f.state.peer = saved.pairedIdentity
    if (transition === 'fixed to guest') await f.page.scanInvitation()
    else f.page.startDirect(makeCode('D', 5))
    await f.connect()
    const old = f.routes.at(-1)
    assert.equal(old.url, 'pages/AppListPage')
    await f.close()
    if (transition !== 'guest to fixed') {
      f.page.startDirect(makeCode('D', 6))
      await f.connect()
    }
    f.routes.push(old)
    const reads = f.state.reads, routeCount = f.routes.length, backs = f.state.backs, writes = f.writes.length
    f.desktop.aboutToAppear()
    await f.desktop.enterDesktop(true, true)
    assert.equal(f.state.reads, reads)
    assert.equal(f.routes.length, routeCount)
    assert.equal(f.state.backs, backs + 1)
    assert.equal(f.writes.length, writes)
    if (f.page.directActive) await f.close()
    if (transition !== 'fixed to guest') f.restored()
    assert.deepEqual(f.store.directRoute(), ['saved', originalCode])
  })
}

for (const stage of ['getHostInfo', 'launchApp', 'startConnection']) {
  for (const result of ['resolve', 'reject']) {
    test('obsolete guest startup callback must exit on profile replacement: ' + stage + ' ' + result, async () => {
      const f = fixture()
      f.state.peer = saved.pairedIdentity
      f.page.startDirect(makeCode('D', 5))
      await f.connect()
      f.desktop.aboutToAppear()
      await f.desktop.enterDesktop(true, true)
      const { calls, screen } = screenFor(f, true)
      const delayed = Promise.withResolvers()
      const done = { getHostInfo: info('saved'), launchApp: '{"ok":true}', startConnection: 0 }
      // Run the real asynchronous startup checks, with every native call
      // replaced by an in-memory result. No transport or player is loaded.
      screen.bridge = Object.assign(Object.create(f.page.bridge), {
        setVideoRange() {},
        generateRiKey: () => 'fixture:1'
      })
      const steps = Object.keys(done)
      for (const step of steps) {
        screen.bridge[step] = async () => {
          calls.push(step)
          return step === stage ? delayed.promise : done[step]
        }
      }
      const pending = screen.startStream()
      await flush()
      const expected = steps.slice(0, steps.indexOf(stage) + 1)
      assert.deepEqual(calls, expected)
      await f.close()
      f.page.startDirect(makeCode('D', 6))
      await f.connect()
      if (result === 'resolve') delayed.resolve(done[stage])
      else delayed.reject(Error('end of expired test route'))
      await pending
      assert.deepEqual(calls, [...expected, 'back'])
      assert.equal(screen.starting, false)
      assert.equal(f.state.phase, 'connected')
      assert.equal(f.store.isGuest(), true)
      await f.close()
      f.restored()
    })
  }
}

for (const scenario of ['active', 'new request', 'recovered', 'late timer']) {
  test('a launch failure only affects the current stream: ' + scenario, async () => {
    const f = fixture()
    f.page.startDirect(makeCode('D', 5))
    await f.connect()
    f.desktop.aboutToAppear()
    await f.desktop.enterDesktop(true, true)
    const { calls, screen, timers } = screenFor(f, true)
    const old = Promise.withResolvers()
    f.state.hostInfo = () => old.promise
    const before = f.messages.length
    const pending = screen.startStream()
    const active = scenario !== 'new request'
    if (!active) {
      screen.requestStop()
      assert.equal(screen.starting, false)
      screen.starting = true
    }
    screen.statusText = 'unchanged'
    old.reject({ detail: 'private fixture detail' })
    await pending
    assert.equal(screen.statusText === 'unchanged', !active)
    assert.equal(screen.starting, !active, 'a late finally must not release the next launch')
    assert.equal(f.messages.length, before + Number(active))
    assert.equal(screen.statusText.includes('private fixture detail'), false)
    assert.equal(timers.length, Number(active))
    assert.deepEqual(calls, [])
    if (active) {
      if (scenario === 'late timer') screen.streamEpoch++
      if (scenario === 'recovered') screen.connected = true
      timers[0]()
      assert.deepEqual(calls, scenario === 'active' ? ['back'] : [])
    }
    await f.close()
    f.restored()
  })
}
