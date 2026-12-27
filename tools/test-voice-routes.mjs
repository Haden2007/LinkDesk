// Run the real session, route model and Harmony adapter with in-memory system
// APIs. No native libraries, audio streams, permissions or devices are used.
import { readFileSync } from 'node:fs'
import { stripTypeScriptTypes } from 'node:module'
import assert from 'node:assert/strict'
import test from 'node:test'

const source = path => readFileSync(new URL('../harmonyos/entry/src/main/ets/' + path, import.meta.url), 'utf8')
const code = ['common/VoiceSession.ets', 'common/VoiceRoutes.ets', 'services/VoiceRoutePort.ets']
  .map(name => source(name).replace(/^import .*$/gm, '').replace(/^export /gm, '')).join('\n')
const load = Function('audio', 'avSession', 'canIUse',
  stripTypeScriptTypes(code, { mode: 'transform' }) + '\nreturn {VoicePhase, VoiceSession, VoiceRoutes, HarmonyVoicePort}')
const device = (id, deviceType, deviceRole, name = '') => ({ id, deviceType, deviceRole, displayName: name })
const mic = device(1, 15, 1), speaker = device(2, 2, 2)
const usb = device(3, 22, 1, 'USB'), headset = device(4, 7, 2, 'Bluetooth')
const other = device(5, 22, 1, 'Other')

function environment({ capable = true, enhanced = true, picker = true } = {}) {
  const listeners = new Map(), selected = [], calls = [], sessions = []
  const state = { inputs: [mic, usb, other], outputs: [speaker, headset], input: mic, output: speaker }
  const routing = {
    getPreferredInputDeviceForCapturerInfoSync(info) {
      assert.deepEqual(info, { source: 7, capturerFlags: 0 })
      return [state.input]
    },
    getPreferredOutputDeviceForRendererInfoSync(info) {
      assert.deepEqual(info, { usage: 2, rendererFlags: 0 })
      return [state.output]
    },
    getAvailableDevices(usage) {
      assert.ok(usage === 4 || usage === 8)
      return usage === 8 ? [...state.inputs, mic, speaker] : [...state.outputs, mic]
    },
    on(event, info, callback) { listeners.set(event, callback) },
    off(event, callback) { assert.equal(listeners.get(event), callback); listeners.delete(event) }
  }
  async function choose(direction, target) {
    assert.ok(state[direction + 's'].includes(target), 'must re-resolve the actual descriptor')
    selected.push([direction, target.id])
    if (state.next) {
      const next = state.next
      state.next = undefined
      return next(direction, target)
    }
    state[direction] = target
  }
  const manager = {
    isEnhancedRoutingSupported: () => enhanced,
    selectInputDevice: d => choose('input', d),
    selectOutputDevice: d => choose('output', d)
  }
  const audio = {
    SourceType: { SOURCE_TYPE_VOICE_COMMUNICATION: 7 }, StreamUsage: { STREAM_USAGE_VOICE_COMMUNICATION: 2 },
    DeviceUsage: { CALL_INPUT_DEVICES: 8, CALL_OUTPUT_DEVICES: 4, ALL_CALL_DEVICES: 12 },
    DeviceRole: { INPUT_DEVICE: 1, OUTPUT_DEVICE: 2 }, DeviceType: { MIC: 15, SPEAKER: 2, USB_HEADSET: 22, BLUETOOTH_SCO: 7 },
    getAudioManager: () => ({ getRoutingManager: () => routing, getDeviceEnhanceManager: () => manager })
  }
  const avSession = {
    async createAVSession(context, tag, type) {
      sessions.push(type)
      return { async destroy() { sessions.push('destroy') } }
    }
  }
  const api = load(audio, avSession, capability => capability.endsWith('.DeviceEnhance') ? capable : picker)
  async function start(mode = 1) {
    const bridge = {
      requestVoice: m => { calls.push(['request', m]); return 1 },
      voiceState: () => 2, openVoice: () => { calls.push('open'); return true },
      endVoice: () => calls.push('end'), muteVoice: (_, muted) => { calls.push(['mute', muted]); return true }
    }
    const call = new api.VoiceSession(bridge, () => {})
    const factory = kind => new api.VoiceRoutes(new api.HarmonyVoicePort({}), kind)
    assert.equal(call.callDevices(factory), undefined)
    await call.request(mode, async () => true, () => true)
    assert.equal(call.callDevices(factory), undefined)
    call.tick(true)
    const routes = call.callDevices(factory)
    const views = []
    const listen = view => views.push(view)
    routes.attach(listen)
    return { call, routes, listen, views, view: () => views.at(-1) }
  }
  return { state, listeners, selected, calls, sessions, start, settle: () => api.VoiceRoutes.queue }
}

test('call owns both device routes across panel mounts and restores them on stop, without unmuting', async () => {
  const env = environment()
  const { call, routes, view, listen } = await env.start()
  assert.deepEqual(view().input.options.map(d => d.label), ['内置麦克风', 'USB', 'Other'])
  assert.deepEqual(view().output.options.map(d => d.label), ['本机扬声器', 'Bluetooth'])
  call.toggleMute()
  await routes.select(true, '22/3')
  await routes.select(false, '7/4')
  assert.equal(view().input.current.label, 'USB')
  assert.equal(view().output.current.label, 'Bluetooth')
  routes.detach(listen)
  assert.equal(env.listeners.size, 0)
  assert.equal(call.callDevices(() => assert.fail('recreated routes')), routes)
  routes.attach(listen)
  assert.equal(view().input.current.key, '22/3')
  assert.equal(env.listeners.size, 3)
  assert.deepEqual(env.calls, [['request', 1], 'open', ['mute', true]])
  call.tick(false)
  call.stop()
  await env.settle()
  assert.equal(env.listeners.size, 0)
  assert.deepEqual(env.calls, [['request', 1], 'open', ['mute', true], 'end'])
  assert.deepEqual(env.selected, [['input', 3], ['output', 4], ['input', 1], ['output', 2]])
  assert.equal(call.callDevices(() => assert.fail('devices after stop')), undefined)
})

test('identical device names remain distinguishable in the menu and selected label', async () => {
  const env = environment()
  const secondUsb = device(6, 22, 1, 'USB')
  env.state.inputs = [mic, usb, secondUsb]
  const { call, routes, view } = await env.start()
  assert.deepEqual(view().input.options.map(d => d.label), ['内置麦克风', 'USB · 3', 'USB · 6'])
  await routes.select(true, '22/6')
  assert.equal(view().input.current.label, 'USB · 6')
  assert.equal(env.state.input, secondUsb)
  call.stop()
  await env.settle()
})

test('remote microphone mode cannot change the output device', async () => {
  const env = environment()
  const { call, routes, view } = await env.start(2)
  await routes.select(false, '7/4')
  await routes.select(true, '22/3')
  assert.equal(view().output.options.length, 0)
  assert.deepEqual(env.selected, [['input', 3]])
  call.stop()
  await env.settle()
})

for (const failure of ['reject', 'partial', 'ignored']) {
  test('failed switch preserves the previous device and the active call: ' + failure, async () => {
    const env = environment()
    const { call, routes, view } = await env.start()
    await routes.select(true, '22/3')
    env.state.next = async (direction, target) => {
      if (failure === 'partial') env.state[direction] = target
      if (failure !== 'ignored') throw Error('not available')
    }
    await routes.select(true, '22/5')
    assert.equal(env.state.input, usb)
    assert.equal(view().input.current.key, '22/3')
    assert.match(view().notice, /沿用原设备/)
    assert.deepEqual(env.calls, [['request', 1], 'open'])
    call.stop()
    await env.settle()
    assert.equal(env.state.input, mic)
  })
}

test('unplugged devices and explicit external choices are not overwritten', async () => {
  const env = environment()
  const { routes, call, view } = await env.start()
  await routes.select(true, '22/3')
  await routes.select(false, '7/4')
  env.state.input = other
  env.state.outputs = [headset]
  env.listeners.get('availableDeviceChange')({})
  assert.equal(view().input.current.label, 'Other')
  await routes.select(false, '2/2')
  assert.match(view().notice, /重新选择/)
  call.stop()
  await env.settle()
  assert.deepEqual(env.selected, [['input', 3], ['output', 4]])
})

test('late change after stop rolls back before the next call can select a device', async () => {
  const env = environment()
  const a = await env.start()
  const delayed = Promise.withResolvers()
  env.state.next = async (direction, target) => { await delayed.promise; env.state[direction] = target }
  const switching = a.routes.select(true, '22/3')
  await Promise.resolve()
  await a.routes.select(false, '7/4')
  assert.equal(a.view().busy, true)
  a.call.stop()
  const count = a.views.length
  const b = await env.start()
  const next = b.routes.select(true, '22/5')
  delayed.resolve()
  await Promise.all([switching, next])
  assert.equal(a.views.length, count)
  assert.equal(b.view().input.current.key, '22/5')
  assert.deepEqual(env.selected, [['input', 3], ['input', 1], ['input', 5]])
  b.call.stop()
  await env.settle()
  assert.equal(env.state.input, mic)
})

test('hanging up before the OS reports a completed selection still restores the old device', async () => {
  const env = environment()
  const a = await env.start()
  const pending = Promise.withResolvers()
  const notified = Promise.withResolvers()
  env.state.next = async (direction, target) => {
    await pending.promise
    setTimeout(() => {
      env.state[direction] = target
      notified.resolve()
    }, 5)
  }
  const choosing = a.routes.select(true, '22/3')
  await Promise.resolve()
  a.call.stop()
  pending.resolve()
  await choosing
  await notified.promise
  await env.settle()
  assert.equal(env.state.input, mic)
  assert.deepEqual(env.selected, [['input', 3], ['input', 1]])
})

test('a delayed OS restore cannot override the next call or keep a closed panel alive', async () => {
  const env = environment()
  const a = await env.start()
  a.routes.attach(() => { throw Error('panel already disposed') })
  await a.routes.select(true, '22/3')
  const restored = Promise.withResolvers()
  env.state.next = async (direction, target) => {
    setTimeout(() => {
      env.state[direction] = target
      restored.resolve()
    }, 5)
  }
  a.call.stop()
  const b = await env.start()
  await b.routes.select(true, '22/5')
  await restored.promise
  assert.equal(env.state.input, other)
  b.call.stop()
  await env.settle()
  assert.equal(env.state.input, mic)
  assert.deepEqual(env.selected, [['input', 3], ['input', 1], ['input', 5], ['input', 1]])
})

for (const options of [{ enhanced: false }, { capable: false }, { enhanced: false, picker: false }]) {
  test('unsupported models use only the available system call picker: ' + JSON.stringify(options), async () => {
    const env = environment(options)
    const { call, routes, view } = await env.start()
    await env.settle()
    assert.equal(view().enhanced, false)
    assert.equal(view().picker, options.picker !== false)
    await routes.select(true, '22/3')
    await routes.select(false, '7/4')
    call.stop()
    await env.settle()
    const micOnly = await env.start(2)
    await env.settle()
    assert.equal(micOnly.view().picker, false)
    micOnly.call.stop()
    await env.settle()
    assert.deepEqual(env.selected, [])
    assert.deepEqual(env.sessions, options.picker === false ? [] : ['voice_call', 'destroy'])
  })
}
