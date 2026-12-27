// Exercise StreamPage's input routing and lifecycle without a surface or a network.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { stripTypeScriptTypes } from 'node:module'
import test from 'node:test'

const source = readFileSync(new URL('../harmonyos/entry/src/main/ets/pages/StreamPage.ets', import.meta.url), 'utf8')
  .replaceAll('\r', '')
const fields = source.slice(source.indexOf('struct StreamPage {'), source.indexOf('  aboutToAppear()'))
const defaults = Array.from(fields.matchAll(
  /^  (?:@State |@StorageLink\('[^']*'\) )?(?:private )?(\w+): (?:boolean|string|number) = (true|false|-?\d+|'[^']*');$/gm
), match => match[1] + ' = ' + match[2] + ';')
const methods = ['listenForStream', 'endResume', 'guestCurrent', 'onPageShow', 'onPageHide', 'requestStop', 'onBackPress',
  'pauseHiddenStream', 'startSmallWindow', 'stopSmallWindow', 'finishSmallWindow',
  'tapSwipeEscape', 'exitRemote', 'scheduleExitBack', 'aboutToDisappear', 'returnToDevices',
  'toggleControls', 'scheduleHideControls', 'closeControls', 'toggleViewOnly', 'handleDesktopKey', 'handleGamepadKey',
  'releaseHeldKeys', 'textPanelVisible', 'keepKeysLocal', 'resetTransientInput',
  'handleTouch', 'handleTouchpad', 'handleConvertedMouse', 'cancelPointerGesture',
  'handleDesktopMouse', 'handleDesktopScroll', 'sendWheelDelta',
  'cancelScreenTouches', 'resetDesktopMouse', 'setDesktopLeft', 'endWheelTouch', 'closeWheel', 'resetPadState']
  .map(name => {
    const start = source.search(new RegExp('^  (?:private )?(?:async )?' + name + '\\(', 'm'))
    assert.ok(start >= 0, name)
    return source.slice(start, source.indexOf('\n  }', start) + 4)
  })
function keyHandler(name) {
  const marker = '.' + name + '((event: KeyEvent) => {'
  const start = source.lastIndexOf(marker)
  assert.ok(start >= 0, name)
  return name + '(event) {' + source.slice(start + marker.length, source.indexOf('\n    })', start)) + '\n}'
}
const mouse = source.match(/^ +if \(([^\n]*this\.virtualMouseEnabled[^\n]*)\) \{$/m)
assert.ok(mouse)
const panel = source.slice(source.indexOf('StreamTextPanel({'))
const session = panel.match(/session: \(\): number => ([^]*?),\n +localKeys:/)
const localKeys = panel.match(/localKeys: \(active: boolean\) => \{ (.*) \}/)
const keyboard = source.slice(source.indexOf('TextInput({ text: this.keyboardText'))
const focus = keyboard.match(/\.onFocus\(\(\) => \{ (.*) \}\)/)
const exitButton = source.match(/Button\('退出串流'\)[^]*?\.onClick\(\(\) => (this\.\w+\(\))\)/)
assert.ok(session && localKeys && focus && exitButton)
const script = [
  source.slice(source.indexOf('const desktopKeys:'), source.indexOf('interface ResumeTunnelState')),
  'class Page {', ...defaults, ...methods, keyHandler('onKeyPreIme'), keyHandler('onKeyEvent'),
  'mouseVisible() { return ' + mouse[1] + ' }',
  'exitButton() { ' + exitButton[1] + ' }',
  'textSession() { return ' + session[1] + ' }',
  'panelFocus(active) { ' + localKeys[1] + ' }', 'keyboardFocus() { ' + focus[1] + ' }', '}'
].join('\n')
const makePage = Function('KeyCode', 'KeyType', 'hilog', 'MoonBridgeService', 'setTimeout', 'clearTimeout', 'router', 'HostStore',
  'TouchType', 'SourceType', 'SourceTool', 'MouseAction', 'MouseButton', 'AxisAction', 'PiPWindow', 'getContext', 'promptAction',
  stripTypeScriptTypes(script) + '\nreturn Page')
const codes = { KEYCODE_TAB: 1, KEYCODE_SPACE: 2, KEYCODE_CTRL_LEFT: 3, KEYCODE_ESCAPE: 4 }
const touch = { Down: 1, Move: 2, Up: 3, Cancel: 4 }
const noop = () => {}

function fixture({ live = true, guest = true, pip = {} } = {}) {
  const timers = [], sent = [], notices = []
  let notify
  const Page = makePage(codes, { Down: 1 }, { info: noop }, { DIRECT_HOST: 'direct' },
    (run, delay) => timers.push({ run, delay }), id => { timers[id - 1].cancelled = true },
    { back: () => sent.push('back') }, { isGuest: () => guest }, touch, { Mouse: 2 },
    { Finger: 1, MOUSE: 2, TOUCHPAD: 3 }, { Press: 1, Release: 2 }, { Left: 1 },
    { CANCEL: 3, END: 4 }, pip, noop, { showToast: item => notices.push(item.message) })
  const page = Object.assign(new Page(), {
    address: 'lan', activeIdentity: 'test', streamEpoch: 1, mouseExpanded: true, viewportWidth: 1000,
    heldKeys: new Set(), mappedDown: new Set(), screenTouches: new Set(), touchBindings: new Map(),
    startStatsPolling: noop, stopStatsPolling: noop, enterFullscreen: noop, exitFullscreen: noop,
    armResumeTimeout: noop, resumeDesktop() { this.stopRequested = false; this.listenForStream() }, startStream: noop,
    bridge: {
      directGeneration: 1, setEventCallback(fn) { notify = fn }, clearEventCallback() { notify = undefined },
      markStreamPaused: noop, async stopConnection() { sent.push('stop') },
      sendKeyboard(...v) { sent.push(v) }, sendScreenTouch(...v) { sent.push(['touch', ...v]); return 0 },
      sendMousePosition: noop, sendMouseScroll(amount) { sent.push(['wheel', amount]) },
      sendMouseButton(...v) { sent.push(['mouse', ...v]) }, setViewOnly(v) { sent.push(['watch', v]) }
    }
  })
  page.listenForStream()
  if (live) notify('connected', '')
  return { page, sent, timers, notices, emit: type => notify(type, '') }
}

function showPanel(page, section = '文字传输') {
  page.showControls = true
  page.openOperation = true
  page.operationSection = section
}
function checkKeyboard(page, sent) {
  sent.length = 0
  assert.equal(page.onKeyPreIme({ keyCode: codes.KEYCODE_TAB, type: 1 }), true)
  assert.equal(page.onKeyEvent({ keyCode: codes.KEYCODE_TAB, type: 2 }), true)
  assert.equal(page.onKeyEvent({ keyCode: codes.KEYCODE_SPACE, type: 1 }), true)
  assert.equal(page.onKeyPreIme({ keyCode: codes.KEYCODE_SPACE, type: 2 }), true)
  assert.deepEqual(sent, [[0x8009, 3, 0, 0], [0x8009, 4, 0, 0], [0x8020, 3, 0, 0], [0x8020, 4, 0, 0]])
}
for (const how of ['background', 'network']) {
  for (const section of ['文字传输', '连接质量']) {
    test(how + ' with ' + section + ' open restores keyboard and floating mouse', () => {
      const { page, emit, sent } = fixture()
      showPanel(page, section)
      if (how === 'background') {
        page.onPageHide()
        page.onPageShow()
      } else {
        emit('terminated')
      }
      emit('connected')
      assert.equal(page.showControls, false)
      assert.equal(page.mouseVisible(), true)
      assert.equal(page.mouseExpanded, true)
      checkKeyboard(page, sent)
      assert.equal(page.operationSection, '')
    })
  }
}

test('hiding releases held input before stop, without leaking a draft or the old mapping step', () => {
  const { page, sent, emit } = fixture()
  page.onKeyPreIme({ keyCode: codes.KEYCODE_CTRL_LEFT, type: 1 })
  page.mappedDown.add(33)
  page.desktopLeftDown = true
  Object.assign(page, { keyboardOpen: true, editingLocalText: true, keyboardText: 'private draft', keyboardMods: 2,
    mappingStep: 3, mappingTarget: { x: 1, y: 1 } })
  page.onPageHide()
  assert.deepEqual(sent, [[0x80A2, 3, 2, 0], ['mouse', 8, 1], ['touch', 7, 0, 0, 0], [0x80A2, 4, 0, 0], 'stop'])
  page.onPageShow()
  emit('connected')
  assert.equal(page.keyboardText, '')
  assert.equal(page.keyboardMods, 0)
  assert.equal(page.keyboardOpen, false)
  assert.equal(page.mappingStep, 0)
  assert.equal(page.mouseVisible(), true)
  checkKeyboard(page, sent)
})

test('dead transport cannot leave Ctrl latched on the next connection', () => {
  const { page, sent, emit } = fixture()
  page.onKeyEvent({ keyCode: codes.KEYCODE_CTRL_LEFT, type: 1 })
  emit('terminated')
  emit('connected')
  checkKeyboard(page, sent)
})

for (const attempt of [1, 2]) {
  test('hiding during retry ' + attempt + ' still resumes the original authenticated desktop', () => {
    const { page, sent, emit, timers } = fixture({ guest: false })
    const starts = []
    page.address = 'direct'
    page.viewOnly = true
    page.startStream = () => starts.push('old retry')
    page.armResumeTimeout = (epoch, delay, handshake) => starts.push([epoch, delay, handshake])
    page.resumeDesktop = function (epoch) {
      starts.push([epoch, this.resumeIdentity, this.viewOnly])
      this.listenForStream()
    }
    emit('terminated')
    if (attempt === 2) emit('terminated')
    assert.equal(timers.at(-1).delay, attempt === 1 ? 5000 : 7000)
    page.onPageHide()
    page.onPageShow()
    for (const timer of timers) timer.run()
    assert.deepEqual(starts, [[2, 8000, true], [2, 'test', true]])
    assert.deepEqual(sent, ['stop'])
    emit('connected')
    assert.equal(page.connected, true)
    assert.equal(page.retryCount, 0)
    assert.equal(page.resumeIdentity, '')
  })
}

for (const reason of ['not yet live', 'retries exhausted', 'guest replaced']) {
  test('retry cannot bypass foreground eligibility: ' + reason, () => {
    const { page, sent, emit, timers } = fixture({ live: reason !== 'not yet live' })
    page.startStream = () => assert.fail('stale retry')
    page.resumeDesktop = () => assert.fail('unexpected resume')
    if (reason === 'guest replaced') Object.assign(page, { address: 'direct', guestGeneration: 1 })
    emit('terminated')
    if (reason === 'retries exhausted') {
      emit('terminated')
      emit('terminated')
    }
    page.onPageHide()
    if (reason === 'guest replaced') page.bridge.directGeneration++
    page.onPageShow()
    for (const timer of timers) timer.run()
    assert.deepEqual(sent, ['stop', 'back'])
  })
}

for (const live of [true, false]) {
  test('termination before the launch promise resolves uses the connection event: live=' + live, () => {
    const { page, emit, sent, timers } = fixture({ live })
    page.starting = true
    emit('terminated')
    assert.equal(timers.length, live ? 1 : 0)
    page.onPageHide()
    page.onPageShow()
    assert.deepEqual(sent, live ? ['stop'] : ['stop', 'back'])
    assert.equal(page.resumeIdentity, live ? 'test' : '')
  })
}

test('text transfer stays local when the tool rail timer fires, then releases input on close', () => {
  const { page, timers, sent } = fixture()
  page.toggleControls()
  showPanel(page)
  timers[0].run()
  assert.equal(page.showControls, true)
  assert.equal(page.onKeyPreIme({ keyCode: codes.KEYCODE_SPACE, type: 1 }), false)
  assert.equal(page.onKeyEvent({ keyCode: codes.KEYCODE_TAB, type: 1 }), false)
  assert.deepEqual(sent, [])
  page.toggleControls()
  assert.equal(page.mouseVisible(), true)
  checkKeyboard(page, sent)
})

test('queued hide timer from the previous stream cannot hide newly reopened tools', () => {
  const { page, timers, emit } = fixture()
  page.toggleControls()
  page.onPageHide()
  page.onPageShow()
  emit('connected')
  page.toggleControls()
  timers[0].run()
  assert.equal(page.showControls, true)
  timers.at(-1).run()
  assert.equal(page.showControls, false)
})

test('duplicate connection notification leaves a live editor untouched', () => {
  const { page, emit, sent } = fixture()
  showPanel(page)
  emit('connected')
  assert.equal(page.showControls, true)
  assert.equal(page.openOperation, true)
  assert.equal(page.onKeyEvent({ keyCode: codes.KEYCODE_TAB, type: 1 }), false)
  page.closeControls()
  Object.assign(page, { editingLocalText: true, keyboardOpen: true, keyboardText: 'draft' })
  assert.equal(page.onKeyPreIme({ keyCode: codes.KEYCODE_SPACE, type: 1 }), false)
  assert.equal(page.keyboardText, 'draft')
  assert.deepEqual(sent, [])
})

test('view-only stays view-only after reconnect', () => {
  const { page, emit, sent } = fixture()
  page.toggleViewOnly()
  showPanel(page)
  page.onPageHide()
  page.onPageShow()
  emit('connected')
  assert.equal(page.viewOnly, true)
  assert.equal(page.mouseVisible(), false)
  assert.equal(page.onKeyEvent({ keyCode: codes.KEYCODE_TAB, type: 1 }), false)
  assert.equal(page.onKeyPreIme({ keyCode: codes.KEYCODE_SPACE, type: 1 }), false)
  assert.deepEqual(sent, [['watch', true], 'stop'])
  page.toggleViewOnly()
  checkKeyboard(page, sent)
})

for (const viewing of [true, false]) {
  test('disconnected immersive users can exit even when surface taps are disabled, viewOnly=' + viewing, () => {
    const { page, emit, timers, sent } = fixture()
    Object.assign(page, { immersiveMode: true, escOnSwipe: true, viewOnly: viewing, retryCount: 2 })
    emit('terminated')
    assert.equal(page.showControls, true, 'exit button is unreachable')
    assert.equal(page.openOperation, false)
    assert.equal(page.onBackPress(), true)
    for (const timer of timers) if (!timer.cancelled) timer.run()
    assert.deepEqual(sent, ['stop', 'back'])
  })
}

test('picture-in-picture keeps the stream but releases keys while hidden', () => {
  const { page, sent } = fixture()
  page.onKeyEvent({ keyCode: codes.KEYCODE_CTRL_LEFT, type: 1 })
  page.pipStarting = true
  page.onPageHide()
  assert.equal(page.connected, true)
  assert.deepEqual(sent, [[0x80A2, 3, 2, 0], [0x80A2, 4, 0, 0]])
  assert.equal(page.onKeyEvent({ keyCode: codes.KEYCODE_TAB, type: 1 }), false)
  page.pipStarting = false
  page.onPageShow()
  checkKeyboard(page, sent)
})

function pictureInPicture() {
  const stopped = [], calls = []
  const controller = {
    on(name, callback) {
      assert.equal(name, 'stateChange')
      stopped.push(() => callback(2))
    },
    async startPiP() { calls.push('open') },
    async stopPiP() { calls.push('close') }
  }
  const pip = {
    PiPTemplateType: { VIDEO_PLAY: 1 }, PiPState: { STOPPED: 2 },
    isPiPEnabled: () => true, create: async () => controller
  }
  return { ...fixture({ pip }), pip, controller, stopped, calls }
}

test('closing a background PiP pauses once and suppresses late keyboard, mouse, wheel and touch events', async () => {
  const { page, stopped, sent, timers, emit } = pictureInPicture()
  page.mouseExpanded = false
  await page.startSmallWindow()
  page.onPageHide()
  stopped[0]()
  stopped[0]()
  assert.equal(page.connected, true, 'allow foreground restoration to arrive')
  assert.equal(page.onKeyPreIme({ keyCode: codes.KEYCODE_TAB, type: 1 }), false)
  page.handleDesktopMouse({ x: 30, y: 30, action: 1, button: 1 })
  page.handleDesktopScroll({ action: 1, getHorizontalAxisValue: () => 0, getVerticalAxisValue: () => -15 })
  finger(page, touch.Down)
  finger(page, touch.Up)
  assert.deepEqual(sent, [])
  assert.equal(timers.length, 1)
  assert.equal(timers[0].delay, 250)
  timers[0].run()
  assert.equal(page.connected, false)
  assert.equal(page.leftToBackground, true)
  assert.equal(page.resumeIdentity, 'test')
  assert.deepEqual(sent, ['stop'])
  page.onPageShow()
  emit('connected')
  timers[0].run()
  assert.equal(page.connected, true)
  assert.deepEqual(sent, ['stop'])
  checkKeyboard(page, sent)
})

for (const when of ['before', 'after']) {
  test('returning to fullscreen ' + when + ' PiP STOPPED does not interrupt the stream', async () => {
    const { page, stopped, sent, timers } = pictureInPicture()
    await page.startSmallWindow()
    page.onPageHide()
    if (when === 'before') page.onPageShow()
    stopped[0]()
    if (when === 'after') page.onPageShow()
    for (const timer of timers) timer.run()
    assert.equal(page.connected, true)
    assert.equal(page.pip, undefined)
    assert.deepEqual(sent, [])
    checkKeyboard(page, sent)
  })
}

for (const stage of ['create', 'start']) {
  test('background PiP ' + stage + ' failure falls back to ordinary suspend', async () => {
    const { page, pip, controller, sent, timers, notices } = pictureInPicture()
    const pending = Promise.withResolvers()
    if (stage === 'create') pip.create = () => pending.promise
    else controller.startPiP = () => pending.promise
    const launch = page.startSmallWindow()
    await Promise.resolve()
    page.onPageHide()
    assert.equal(page.connected, true)
    pending.reject(new Error('dismissed'))
    await launch
    for (const timer of timers) timer.run()
    assert.equal(page.pipStarting, false)
    assert.equal(page.pip, undefined)
    assert.equal(page.leftToBackground, true)
    assert.deepEqual(notices, [])
    assert.deepEqual(sent, ['stop'])
  })
}

test('a cancelled PiP creation and old STOPPED callbacks cannot replace or pause a newer window', async () => {
  const { page, pip, controller, calls, stopped, timers, sent } = pictureInPicture()
  const creation = Promise.withResolvers()
  pip.create = () => creation.promise
  const first = page.startSmallWindow()
  page.stopSmallWindow()
  pip.create = async () => controller
  await page.startSmallWindow()
  creation.resolve(controller)
  await first
  assert.deepEqual(calls, ['open'])
  page.onPageHide()
  stopped[0]()
  page.onPageShow()
  await page.startSmallWindow()
  page.onPageHide()
  stopped[0]()
  for (const timer of timers) timer.run()
  assert.equal(page.pip, controller)
  assert.deepEqual(sent, [])
  assert.deepEqual(calls, ['open', 'open'])
})

test('leaving before PiP creation completes never opens an orphan window', async () => {
  const { page, calls, timers, sent } = pictureInPicture()
  const launch = page.startSmallWindow()
  page.aboutToDisappear()
  await launch
  for (const timer of timers) timer.run()
  assert.deepEqual(calls, [])
  assert.deepEqual(sent, ['stop'])
})

for (const late of ['success', 'failure']) {
  test('PiP STOPPED while activation is pending beats a late ' + late, async () => {
    const { page, controller, stopped, sent, timers, notices } = pictureInPicture()
    const activation = Promise.withResolvers()
    controller.startPiP = () => activation.promise
    const launch = page.startSmallWindow()
    await Promise.resolve()
    page.onPageHide()
    stopped[0]()
    if (late === 'success') activation.resolve()
    else activation.reject(new Error('closed'))
    await launch
    assert.equal(page.pip, undefined)
    assert.equal(page.pipStarting, false)
    assert.deepEqual(notices, [])
    assert.equal(timers.length, 1)
    timers[0].run()
    assert.deepEqual(sent, ['stop'])
  })
}

test('panel access requires a visible editor and the exact guest generation', () => {
  const { page, sent } = fixture()
  Object.assign(page, { address: 'direct', guestGeneration: 1 })
  page.onKeyEvent({ keyCode: codes.KEYCODE_CTRL_LEFT, type: 1 })
  showPanel(page)
  page.panelFocus(true)
  assert.deepEqual(sent, [[0x80A2, 3, 2, 0], [0x80A2, 4, 0, 0]])
  assert.equal(page.textSession(), page.streamEpoch)
  for (const [field, value] of Object.entries({ showControls: false, viewOnly: true, leftToBackground: true,
    pipStarting: true, pip: {}, exiting: true, mappingStep: 1, connected: false, viewportWidth: 0 })) {
    const original = page[field]
    page[field] = value
    assert.equal(page.textSession(), -1, field)
    page[field] = original
  }
  page.bridge.directGeneration++
  assert.equal(page.textSession(), -1)
})

test('closing the old panel cannot unprotect the keyboard editor that now owns focus', () => {
  const { page, sent } = fixture()
  page.onKeyEvent({ keyCode: codes.KEYCODE_CTRL_LEFT, type: 1 })
  page.keyboardOpen = true
  page.keyboardFocus()
  page.panelFocus(false)
  assert.equal(page.onKeyPreIme({ keyCode: codes.KEYCODE_SPACE, type: 1 }), false)
  assert.deepEqual(sent, [[0x80A2, 3, 2, 0], [0x80A2, 4, 0, 0]])
  page.keyboardOpen = false
  checkKeyboard(page, sent)
})

test('view-only does not forward immersive Escape or carry keyboard modifiers back', () => {
  const { page, sent } = fixture()
  Object.assign(page, { immersiveMode: true, escOnSwipe: true, keyboardMods: 2, keyboardText: 'pending' })
  page.toggleViewOnly()
  assert.equal(page.onBackPress(), true)
  assert.deepEqual(sent, [['watch', true]])
  assert.equal(page.keyboardMods, 0)
  assert.equal(page.keyboardText, '')
})

const escDown = [0x1B, 3, 0, 0]
const escUp = [0x1B, 4, 0, 0]
function immersive() {
  const f = fixture()
  Object.assign(f.page, { immersiveMode: true, escOnSwipe: true })
  return f
}

for (const local of ['transfer', 'keyboard', 'settings', 'mapping', 'PiP']) {
  test('immersive swipe stays local in ' + local + ' without discarding drafts', () => {
    const { page, sent, timers } = immersive()
    if (local === 'transfer') showPanel(page)
    if (local === 'settings') showPanel(page, '显示')
    if (local === 'mapping') page.mappingStep = 2
    if (local === 'PiP') page.pipStarting = true
    if (local === 'keyboard') {
      Object.assign(page, { keyboardOpen: true, keyboardText: 'unsent' })
      page.keyboardFocus()
    }
    assert.equal(page.onBackPress(), true)
    assert.equal(page.exiting, false)
    assert.deepEqual(sent, [])
    assert.deepEqual(timers, [])
    if (local === 'transfer') assert.equal(page.textSession(), page.streamEpoch)
    if (local === 'keyboard') assert.equal(page.keyboardText, 'unsent')
    page.closeControls()
    Object.assign(page, { keyboardOpen: false, mappingStep: 0, pipStarting: false })
    assert.equal(page.onBackPress(), true)
    assert.deepEqual(sent, [escDown])
    assert.equal(timers[0].delay, 40)
    timers[0].run()
    assert.deepEqual(sent, [escDown, escUp])
  })
}

test('immersive swipe respects the switch and coalesces overlapping gestures', () => {
  const { page, sent, timers } = immersive()
  page.escOnSwipe = false
  assert.equal(page.onBackPress(), true)
  assert.deepEqual(sent, [])
  page.escOnSwipe = true
  page.onBackPress()
  page.onBackPress()
  assert.equal(timers.length, 1)
  timers[0].run()
  assert.deepEqual(sent, [escDown, escUp])
})

test('a pending swipe cannot release a physical Escape key', () => {
  const { page, sent, timers } = immersive()
  page.onBackPress()
  page.onKeyPreIme({ keyCode: codes.KEYCODE_ESCAPE, type: 1 })
  page.onBackPress()
  timers[0].run()
  assert.deepEqual(sent, [escDown, escUp, [0x801B, 3, 0, 0]])
  page.onKeyEvent({ keyCode: codes.KEYCODE_ESCAPE, type: 2 })
  assert.deepEqual(sent.at(-1), [0x801B, 4, 0, 0])
})

for (const transition of ['background', 'watch', 'editor', 'retry']) {
  test('late swipe callback cannot affect a new gesture after ' + transition, () => {
    const { page, emit, sent, timers } = immersive()
    page.onBackPress()
    const old = timers[0]
    if (transition === 'background') {
      page.onPageHide()
      page.onPageShow()
      emit('connected')
      assert.deepEqual(sent, [escDown, escUp, 'stop'])
    } else if (transition === 'watch') {
      page.toggleViewOnly()
      page.toggleViewOnly()
      assert.deepEqual(sent, [escDown, escUp, ['watch', true], ['watch', false]])
    } else if (transition === 'editor') {
      showPanel(page)
      page.panelFocus(true)
      page.closeControls()
      assert.deepEqual(sent, [escDown, escUp])
    } else {
      emit('terminated')
      emit('connected')
      assert.deepEqual(sent, [escDown], 'a dead transport cannot receive a release')
    }
    sent.length = 0
    page.onBackPress()
    old.run()
    assert.deepEqual(sent, [escDown])
    timers.at(-1).run()
    assert.deepEqual(sent, [escDown, escUp])
  })
}

test('guest replacement does not inherit a pending swipe or accept another', () => {
  const { page, sent, timers } = immersive()
  Object.assign(page, { address: 'direct', guestGeneration: 1 })
  page.onBackPress()
  page.bridge.directGeneration++
  timers[0].run()
  page.onBackPress()
  assert.deepEqual(sent, [escDown])
})

for (const source of ['toolbar', 'disconnect button', 'system back']) {
  test('rapid repeated exits pop exactly one page from ' + source, () => {
    const { page, sent, timers, emit } = fixture()
    if (source === 'disconnect button') {
      page.immersiveMode = true
      emit('terminated')
      page.exitButton()
      page.exitButton()
    } else if (source === 'system back') {
      assert.equal(page.onBackPress(), true)
    } else {
      page.exitRemote()
      page.exitRemote()
    }
    assert.equal(page.onBackPress(), true)
    assert.deepEqual(sent, ['stop'])
    assert.equal(timers.filter(t => t.delay === 180).length, 1)
    for (const timer of timers) if (!timer.cancelled) timer.run()
    assert.deepEqual(sent, ['stop', 'back'])
  })
}

test('back during resume returns immediately and only once', () => {
  const { page, sent, timers } = immersive()
  page.connected = false
  page.resumeTimer = timers.push({ run: () => page.returnToDevices(), delay: 8000 })
  assert.equal(page.onBackPress(), true)
  assert.equal(page.onBackPress(), true)
  page.exitButton()
  assert.equal(timers[0].cancelled, true)
  assert.deepEqual(sent, ['stop', 'back'])
})

test('a disappearing page cannot pop its replacement or send a delayed Escape', () => {
  const { page, sent, timers } = immersive()
  page.onBackPress()
  page.exitRemote()
  assert.deepEqual(sent, [escDown, escUp, 'stop'])
  page.aboutToDisappear()
  for (const timer of timers) timer.run()
  assert.deepEqual(sent, [escDown, escUp, 'stop'])
})

for (const editor of ['transfer', 'keyboard']) {
  test('a mapped key held while entering the ' + editor + ' editor does not stick', () => {
    const { page, sent } = fixture()
    page.keyMappingEnabled = true
    page.touchBindings.set(9, { x: 0.2, y: 0.5 })
    page.onKeyPreIme({ keyCode: codes.KEYCODE_TAB, type: 1 })
    if (editor === 'transfer') {
      showPanel(page)
      page.panelFocus(true)
    } else {
      page.keyboardOpen = true
      page.keyboardFocus()
    }
    page.onKeyEvent({ keyCode: codes.KEYCODE_TAB, type: 2 })
    assert.deepEqual(sent, [['touch', 1, 265, 0.2, 0.5], ['touch', 7, 0, 0, 0]])
    assert.equal(page.mappedDown.size, 0)
    assert.equal(page.touchBindings.size, 1)
  })
}

function finger(page, type, x = 40) {
  const point = { id: 0, x, y: 50 }
  page.handleTouch({ type, source: 0, sourceTool: 1, pressure: 1, changedTouches: [point],
    touches: type === touch.Up || type === touch.Cancel ? [] : [point] })
}

function contacts(page, type, count, y = 50) {
  const touches = Array.from({ length: count }, (_, id) => ({ id, x: 110 + id * 40, y }))
  const changed = type === touch.Up ? { id: count, x: 110 + count * 40, y } : touches.at(-1)
  page.handleTouch({ type, source: 0, sourceTool: 1, pressure: 1, touches, changedTouches: [changed] })
}

for (const gesture of ['two-finger scroll', 'three-finger tools', 'direct three-finger event']) {
  test('drag releases left exactly once when switching to ' + gesture, () => {
    const { page, sent } = fixture()
    Object.assign(page, { mouseExpanded: false, videoWidthVp: 1000, videoHeightVp: 700 })
    finger(page, touch.Down)
    finger(page, touch.Move, 110)
    assert.deepEqual(sent, [['mouse', 7, 1]])
    if (gesture !== 'direct three-finger event') contacts(page, touch.Down, 2)
    if (gesture !== 'two-finger scroll') contacts(page, touch.Down, 3)
    const released = [['mouse', 7, 1], ['mouse', 8, 1]]
    assert.deepEqual(sent, released)
    assert.equal(page.absDragging, false)
    assert.equal(page.singleFingerDown, false)
    if (gesture === 'two-finger scroll') {
      contacts(page, touch.Move, 2, 57)
      contacts(page, touch.Move, 2, 64)
      released.push(['wheel', -28], ['wheel', -28])
    } else {
      assert.equal(page.showControls, true)
      contacts(page, touch.Up, 2)
    }
    contacts(page, touch.Up, 1)
    contacts(page, touch.Up, 0)
    assert.deepEqual(sent, released)
    page.closeControls()
    sent.length = 0
    finger(page, touch.Down)
    finger(page, touch.Up)
    assert.deepEqual(sent, [['mouse', 7, 1], ['mouse', 8, 1]])
  })
}

test('a second contact before drag starts does not create a click or a spurious release', () => {
  const { page, sent } = fixture()
  page.mouseExpanded = false
  finger(page, touch.Down)
  contacts(page, touch.Down, 2)
  contacts(page, touch.Up, 1)
  contacts(page, touch.Up, 0)
  assert.deepEqual(sent, [])
})

for (const mode of ['tap', 'touchpad', 'drag']) {
  test('system gesture cancellation before hiding must not synthesize a click: ' + mode, () => {
    const { page, sent } = fixture()
    Object.assign(page, { mouseExpanded: false, smartMouse: true, touchpadMode: mode === 'touchpad',
      longPressMs: 700, tpLongPressMs: 700, videoWidthVp: 1000, videoHeightVp: 700 })
    finger(page, touch.Down)
    if (mode === 'drag') finger(page, touch.Move, 110)
    page.handleTouch({ type: touch.Cancel, source: 0, sourceTool: 1, pressure: 1,
      changedTouches: [], touches: [] })
    page.onPageHide()
    assert.deepEqual(sent, mode === 'drag' ? [['mouse', 7, 1], ['mouse', 8, 1], 'stop'] : ['stop'])
  })
}

for (const mode of ['drag', 'tap', 'touchpad']) {
  test('late touch cancellation after resuming cannot send a click: ' + mode, () => {
    const { page, emit, sent } = fixture()
    Object.assign(page, { mouseExpanded: false, smartMouse: true, touchpadMode: mode === 'touchpad',
      longPressMs: 0, tpLongPressMs: 0, videoWidthVp: 1000, videoHeightVp: 700 })
    finger(page, touch.Down)
    if (mode === 'drag') finger(page, touch.Move, 120)
    page.onPageHide()
    assert.deepEqual(sent, mode === 'drag' ? [['mouse', 7, 1], ['mouse', 8, 1], 'stop'] : ['stop'])
    page.onPageShow()
    emit('connected')
    sent.length = 0
    finger(page, touch.Cancel)
    assert.deepEqual(sent, [])
    page.longPressMs = page.tpLongPressMs = 700
    finger(page, touch.Down)
    finger(page, touch.Up)
    assert.deepEqual(sent, [['mouse', 7, 1], ['mouse', 8, 1]])
  })
}
