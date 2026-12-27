// node --disable-warning=ExperimentalWarning tools/test-tablet-transfer.mjs
// Run the real ArkTS transfer controller against in-memory picker/FS doubles.
import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { stripTypeScriptTypes } from 'node:module'

const source = readFileSync(new URL('../harmonyos/entry/src/main/ets/services/TabletTransfer.ets', import.meta.url), 'utf8')
const load = Function('moonbridge', 'fs', 'fileUri', 'picker', 'util', 'setTimeout', 'clearTimeout', 'canIUse',
  stripTypeScriptTypes(source.replace(/^import .*;$/gm, '').replace(/^export /gm, '')) +
  '\nreturn { TabletTransfer, transferTextSize, validBatchName, transferReason, pruneTransferCache, nativeTextAvailable }')

const ui = readFileSync(new URL('../harmonyos/entry/src/main/ets/pages/TransferPanel.ets', import.meta.url), 'utf8')
const from = ui.indexOf('  aboutToAppear()', ui.indexOf('export struct StreamTextPanel'))
assert.ok(from > 0)
const streamPanel = Function('nativeTextAvailable', 'setInterval', 'clearInterval',
  stripTypeScriptTypes('class Panel {\n' + ui.slice(from, ui.indexOf('\n  build()', from)) + '\n}') + '\nreturn Panel')
assert.doesNotMatch(ui, /sendKeyboard|sendUtf8Text|\.getData\(|\.getDataSync\(/)
assert.match(ui, /shareOption\s*=\s*pasteboard\.ShareOption\.LOCALDEVICE/)

{
  // Exercise the actual preview-copy handler. It must require an explicit
  // action, an active session and non-empty preview, and stay on this device.
  const begin = ui.indexOf('  private async copyText()')
  assert.ok(begin > 0)
  const buildEditor = Function('pasteboard', stripTypeScriptTypes('class Editor {\n' +
    ui.slice(begin, ui.indexOf('\n  @Builder', begin)) + '\n}') + '\nreturn Editor')
  const writes = []
  const messages = []
  let permitted = false
  let failed = false
  const Editor = buildEditor({
    MIMETYPE_TEXT_PLAIN: 'text/plain',
    ShareOption: { LOCALDEVICE: 'local' },
    createData(type, text) {
      return { type, text, getProperty: () => ({}), setProperty(value) { this.props = value } }
    },
    getSystemPasteboard() {
      return { async setData(data) {
        if (failed) throw Error('pasteboard denied')
        writes.push([data.type, data.text, data.props.shareOption])
      } }
    }
  })
  const editor = Object.assign(new Editor(), {
    available: true, status: { preview: '仅本机 🎯\r\n' }, model: { canAccess: () => permitted },
    getUIContext: () => ({ getPromptAction: () => ({ showToast: ({ message }) => messages.push(message) }) })
  })
  await editor.copyText()
  permitted = true
  editor.available = false
  await editor.copyText()
  assert.equal(writes.length, 0)
  editor.available = true
  await editor.copyText()
  assert.deepEqual(writes, [['text/plain', editor.status.preview, 'local']])
  assert.match(messages.at(-1), /复制到本机/)
  failed = true
  await editor.copyText()
  assert.match(messages.at(-1), /复制失败/)
  editor.status.preview = ''
  await editor.copyText()
  assert.equal(writes.length, 1)
  assert.equal(messages.length, 2)
}

function fixture() {
  const files = new Map()
  const handles = new Map()
  const requests = []
  const streamFlags = []
  const deleted = []
  const views = []
  const timers = new Map()
  let id = 0
  const state = {
    epoch: 1,
    select: async () => ['file://user/a.txt'],
    save: async () => ['file://user/destination'],
    native: () => ({ State: 'complete' }),
    chunkSize: 3,
    canPickFolder: true,
    tunnel: '{"State":"connected","Value":"IPv6 host/host"}',
    copy: async () => {},
    failSave: false
  }
  const moonbridge = { directPoll: () => state.tunnel, directTransfer: (raw, streamStart) => {
    const req = JSON.parse(raw)
    requests.push(req)
    streamFlags.push(streamStart)
    return JSON.stringify(state.native(req))
  } }
  const fs = {
    OpenMode: { READ_ONLY: 1, WRITE_ONLY: 2, CREATE: 4 },
    TaskSignal: class { cancel() { state.copyCancelled = true } },
    async copy(uri, dest, options) { return state.copy(uri, dest, options) },
    async listFile() { return [...files.keys()].map(path => path.split('/').at(-1)) },
    async lstat(path) { return files.get(path) },
    async mkdir() {},
    async rmdir(path) {
      assert.match(path, /^\/test\/cache\/ld-transfer-[a-f0-9]{32}$/)
      deleted.push(path)
      for (const name of files.keys()) if (name.startsWith(path + '/')) files.delete(name)
    },
    async open(path, mode) {
      if (!files.has(path)) {
        if (mode === this.OpenMode.READ_ONLY) throw Error('missing source')
        files.set(path, Buffer.alloc(0))
      }
      handles.set(++id, { path, offset: 0 })
      return { fd: id }
    },
    async read(fd, buffer, options) {
      const handle = handles.get(fd)
      const bytes = files.get(handle.path).subarray(handle.offset, handle.offset + options.length)
      new Uint8Array(buffer).set(bytes)
      handle.offset += bytes.length
      return bytes.length
    },
    async write(fd, buffer, options) {
      // Intentionally short writes to ensure that the unsent suffix is retried.
      const { path } = handles.get(fd)
      const bytes = Buffer.from(buffer).subarray(0, Math.min(state.chunkSize, options.length))
      files.set(path, Buffer.concat([files.get(path), bytes]))
      if (state.duringWrite) state.duringWrite()
      return bytes.length
    },
    async stat(fd) {
      const path = typeof fd === 'string' ? fd : handles.get(fd).path
      return { size: files.get(path).length, isFile: () => true, mtime: 1 }
    },
    async copyFile(path, dest) {
      if (state.failSave) {
        files.set(handles.get(dest).path, Buffer.from('half a file'))
        throw Error('provider unavailable')
      }
      files.set(handles.get(dest).path, Buffer.from(files.get(path)))
    },
    async truncate(fd, size) {
      const { path } = handles.get(fd)
      files.set(path, files.get(path).subarray(0, size))
    },
    async close(file) { assert.equal(handles.delete(file.fd), true) }
  }
  const picker = {
    DocumentSelectOptions: class {},
    DocumentSaveOptions: class {},
    DocumentSelectMode: { FOLDER: 1 },
    DocumentViewPicker: class {
      select(options) { return state.select(options) }
      save(options) { return state.save(options) }
    }
  }
  const fileUri = { FileUri: class { constructor(uri) { this.name = uri.split('/').at(-1) } }, getUriFromPath: path => 'file://' + path }
  const schedule = (func, ms) => {
    if (ms < 1000) return setTimeout(func, 0)
    timers.set(++id, func)
    return id
  }
  const api = load(moonbridge, fs, fileUri, picker, { generateRandomUUID: randomUUID }, schedule,
    key => timers.delete(key), () => state.canPickFolder)
  const model = new api.TabletTransfer()
  model.bind(() => state.epoch, view => views.push(view))
  return { api, model, requests, streamFlags, state, deleted, files, handles, timers, view: () => views.at(-1) }
}

const context = { cacheDir: '/test/cache' }
const { transferTextSize, validBatchName, transferReason } = fixture().api
for (const text of ['a', '  前后空白 \r\n', '☀️🎯', '𠀋', '🍀'.repeat(4096)]) {
  assert.equal(transferTextSize(text), Buffer.byteLength(text))
}
for (const text of ['\ud800', '\udc00', '\u0000', 'ok\ud800 ']) assert.equal(transferTextSize(text), -1)
for (const name of ['.', '..', '../b', 'a\\b', 'con.txt', 'COM1', '空 ', 'b.', 'a:b']) assert.equal(validBatchName(name), false)
assert.equal(validBatchName('我的档案 1.txt'), true)
assert.match(transferReason('readText', 'clipboardUnavailable'), /共享剪贴板/)
assert.match(transferReason('sendText', 'clipboardUnavailable'), /允许接收一段文字/)
assert.match(transferReason('uploadBatch', 'uploadUnavailable'), /接收文件夹/)
assert.match(transferReason('uploadFolder', 'uploadUnavailable'), /接收文件夹/)

{
  // The device page still exists behind a streaming page. Verify real
  // lifecycle callbacks, ownership and opt-in from both concurrently.
  const { api, model: device, state, requests, streamFlags } = fixture()
  let tick
  let cleared = false
  const keys = []
  const Panel = streamPanel(api.nativeTextAvailable, callback => { tick = callback; return 42 }, id => {
    assert.equal(id, 42)
    cleared = true
  })
  const panel = Object.assign(new Panel(), {
    direct: true, viewOnly: false, session: () => state.epoch, model: new api.TabletTransfer(),
    localKeys: active => keys.push(active), notice: '', timer: -1
  })
  await device.start(context, 'download')
  panel.aboutToAppear()
  assert.match(panel.notice, /正在进行/)
  assert.deepEqual(keys, [true])
  await panel.model.start(context, 'sendText', 'not while another page owns the transfer')
  assert.equal(requests.length, 1)
  device.cancel()
  tick()
  assert.equal(panel.notice, '')
  await panel.model.start(context, 'upload')
  assert.equal(requests.length, 1)
  panel.viewOnly = true
  tick()
  assert.match(panel.notice, /仅观看/)
  await panel.model.start(context, 'readText')
  assert.equal(requests.length, 1)
  panel.viewOnly = false
  for (const invalid of ['{"State":"waiting"}', '{"State":"connected","Value":"IPv4 iroh relay"}', 'bad JSON']) {
    state.tunnel = invalid
    tick()
    assert.match(panel.notice, /原生直连/)
    await panel.model.start(context, 'readText')
    assert.equal(requests.length, 1)
  }
  state.tunnel = '{"State":"connected","Value":"IPv4 host/host"}'
  tick()
  state.native = () => ({ State: 'complete', Text: 'manual preview' })
  await panel.model.start(context, 'readText')
  assert.deepEqual(streamFlags, [false, true])
  assert.equal(panel.status.preview, 'manual preview')
  panel.viewOnly = true
  tick()
  assert.equal(panel.status.preview, '')
  panel.viewOnly = false
  tick()
  state.native = req => req.Op === 'poll' ? { State: 'complete', Text: 'obsolete preview' } : { State: 'running' }
  const pending = panel.model.start(context, 'readText')
  assert.equal(device.occupied(), true)
  state.epoch++
  tick()
  await pending
  assert.equal(panel.status.preview, '')
  assert.equal(device.occupied(), false)
  assert.equal(streamFlags.at(-1), false)
  assert.equal(requests.at(-1).Op, 'poll')
  panel.aboutToDisappear()
  assert.deepEqual(keys, [true, false])
  assert.equal(cleared, true)
}

{
  const { state, model, requests, view } = fixture()
  for (const input of ['', '👋'.repeat(4097), 'a\0b']) await model.start(context, 'sendText', input)
  assert.equal(requests.length, 0)
  const content = ' \r\n表情 🎯\t'
  await model.start(context, 'sendText', content)
  assert.equal(requests[0].Text, content)
  state.native = () => ({ State: 'complete', Text: content })
  await model.start(context, 'readText')
  assert.equal(view().preview, content)
  model.disconnect()
  assert.equal(view().preview, '')
  state.epoch = -1
  await model.start(context, 'sendText', content)
  assert.equal(requests.length, 2)
}
for (const op of ['readText', 'sendText']) {
  // A native completion can be queued just before a user cancels. Consume it
  // once but never redisplay late text or claim the host rejected delivery.
  const { state, model, requests, view } = fixture()
  state.native = req => req.Op === 'poll' ? { State: 'complete', Text: 'late result' } : { State: 'running' }
  const job = model.start(context, op, op === 'sendText' ? 'manual input' : '')
  model.cancel()
  model.cancel()
  assert.equal(view().phase, 'stopping')
  await job
  assert.deepEqual(requests.map(req => req.Op), [op, 'cancel', 'poll'])
  assert.equal(view().phase, 'idle')
  assert.equal(view().preview, '')
  assert.match(view().message, op === 'sendText' ? /电脑上确认/ : /已取消/)
}
{
  // A picker result must be discarded even if the same device has reconnected.
  const { state, model, requests, deleted, view } = fixture()
  const pending = Promise.withResolvers()
  state.select = () => pending.promise
  const starting = model.start(context, 'upload')
  assert.equal(view().phase, 'picking')
  state.epoch++
  pending.resolve(['file://user/new.txt'])
  await starting
  assert.equal(requests.length, 0)
  assert.equal(deleted.length, 0)
  assert.match(view().message, /断开/)
}
{
  const { state, model, requests, deleted, files, handles, view } = fixture()
  const source = Buffer.from('short writes ✅\r\n')
  files.set('file://user/a.txt', source)
  let copy
  state.native = req => {
    copy = Buffer.from(files.get(req.Dir + '/payload'))
    return { State: 'complete' }
  }
  await model.start(context, 'upload')
  assert.deepEqual(copy, source)
  assert.equal(handles.size, 0)
  assert.equal(requests.length, 1)
  assert.equal(deleted.length, 1)
  assert.match(view().message, /通过校验/)
  state.duringWrite = () => { state.duringWrite = undefined; model.cancel() }
  await model.start(context, 'upload')
  assert.equal(requests.length, 1)
  assert.equal(deleted.length, 2)
  assert.match(view().message, /取消/)
  assert.equal(handles.size, 0)
}
{
  const { state, model, requests, deleted, files, handles, view } = fixture()
  files.set('file://user/a.txt', { length: 32 * 1024 ** 3 + 1 })
  await model.start(context, 'upload')
  assert.match(view().message, /32 GB/)
  assert.equal(handles.size, 0)
  files.set('file://user/a.txt', Buffer.from('chosen version'))
  state.duringWrite = () => {
    state.duringWrite = undefined
    files.set('file://user/a.txt', Buffer.from('a different version'))
  }
  await model.start(context, 'upload')
  assert.equal(requests.length, 0)
  assert.equal(deleted.length, 2)
  assert.equal(handles.size, 0)
  assert.match(view().message, /未被修改/)
  files.set('file://user/a.txt', Buffer.alloc(0))
  await model.start(context, 'upload')
  assert.equal(requests.length, 1)
  assert.equal(handles.size, 0)
  assert.equal(deleted.length, 3)
}
{
  const { state, model, requests, deleted, files, view } = fixture()
  files.set('file://user/a.txt', Buffer.from('user approved this file'))
  state.native = () => ({ State: 'error', Reason: 'uploadUnavailable' })
  await model.start(context, 'upload')
  assert.equal(view().phase, 'retry')
  assert.equal(requests.length, 1)
  assert.equal(deleted.length, 0)
  files.set('file://user/a.txt', Buffer.from('new file at same location'))
  const delivery = []
  state.native = req => {
    delivery.push(files.get(req.Dir + '/payload').toString())
    return { State: 'complete' }
  }
  model.resume()
  assert.deepEqual(delivery, ['user approved this file'])
  assert.equal(requests.length, 2)
  assert.equal(requests[0].Dir, requests[1].Dir)
  assert.notEqual(requests[0].ID, requests[1].ID)
  assert.equal(deleted.length, 1)
  state.native = () => ({ State: 'error', Reason: 'uploadUnavailable' })
  await model.start(context, 'upload')
  assert.equal(view().phase, 'retry')
  state.epoch++
  model.resume()
  assert.match(view().message, /断开/)
  assert.equal(requests.length, 3)
  assert.equal(deleted.length, 2)
}
{
  const { state, model, requests, deleted, files, view } = fixture()
  state.select = async () => ['file://user/a.txt', 'file://unrelated/A.TXT']
  await model.start(context, 'uploadBatch')
  assert.match(view().message, /重复/)
  assert.equal(requests.length, 0)
  state.select = async () => ['file://user/a.txt', 'file://user/b.txt']
  files.set('file://user/a.txt', Buffer.from('first'))
  files.set('file://user/b.txt', Buffer.from('second'))
  let snapshot
  state.native = req => {
    snapshot = [files.get(req.Dir + '/files/a.txt')?.toString(), files.get(req.Dir + '/files/b.txt')?.toString()]
    return { State: 'complete' }
  }
  await model.start(context, 'uploadBatch')
  assert.equal(requests[0].Op, 'uploadBatch')
  assert.deepEqual(snapshot, ['first', 'second'])
  assert.equal(deleted.length, 2)
}
{
  const { state, model, requests, deleted, view } = fixture()
  state.select = async options => {
    assert.equal(options.selectMode, 1)
    return ['file://user/已选择的文件夹']
  }
  let copied = false
  state.copy = async (uri, out, options) => {
    copied = true
    assert.equal(uri, 'file://user/已选择的文件夹')
    assert.match(out, /^file:\/\/\/test\/cache\/ld-transfer-[0-9a-f]{32}\/files$/)
    options.progressListener({ processedSize: 50, totalSize: 100 })
    assert.equal(view().percent, 50)
  }
  state.canPickFolder = false
  await model.start(context, 'uploadFolder')
  assert.match(view().message, /不支持/)
  state.canPickFolder = true
  await model.start(context, 'uploadFolder')
  assert.equal(view().phase, 'confirm')
  assert.equal(copied, false)
  assert.equal(requests.length, 0)
  model.cancel()
  assert.equal(deleted.length, 0)
  await model.start(context, 'uploadFolder')
  await model.confirmFolder(context)
  assert.equal(copied, true)
  assert.equal(requests[0].Folder, '已选择的文件夹')
  assert.equal(requests[0].Op, 'uploadFolder')
  assert.equal(JSON.stringify(requests).includes('file://'), false)
  assert.equal(deleted.length, 1)
  state.copy = async (uri, out, options) => { options.progressListener({ processedSize: 0, totalSize: 33 * 1024 ** 3 }) }
  await model.start(context, 'uploadFolder')
  await model.confirmFolder(context)
  assert.equal(state.copyCancelled, true)
  assert.match(view().message, /32 GB/)
  assert.equal(requests.length, 1)
  assert.equal(deleted.length, 2)
  state.copyCancelled = false
  state.copy = async () => { model.disconnect() }
  await model.start(context, 'uploadFolder')
  await model.confirmFolder(context)
  assert.equal(state.copyCancelled, true)
  assert.equal(requests.length, 1)
  assert.equal(deleted.length, 3)
}
{
  const { api, files, deleted } = fixture()
  const dir = i => '/test/cache/ld-transfer-' + String(i).repeat(32)
  const old = { isDirectory: () => true, mtime: 0 }
  files.set('/test/cache/unrelated', old)
  files.set('/test/cache/ld-transfer-non-uuid', old)
  files.set(dir(1), old)
  files.set(dir(2), { isDirectory: () => true, mtime: Date.now() / 1000 })
  files.set(dir(3), { isDirectory: () => false, mtime: 0 })
  await api.pruneTransferCache('/test/cache')
  assert.deepEqual(deleted, [dir(1)])
}
{
  const { state, model, requests, deleted, files, timers, view } = fixture()
  let paused = false
  state.native = req => {
    if (req.Op === 'pause') { paused = true; return { State: 'finishing' } }
    if (req.Op === 'poll') return { State: 'paused', Percent: 42 }
    if (!paused) return { State: 'running' }
    files.set(req.Dir + '/payload', Buffer.from('completed bytes'))
    return { State: 'complete' }
  }
  const job = model.start(context, 'downloadFolder')
  await new Promise(resolve => setTimeout(resolve, 0))
  model.pause()
  await job
  assert.equal(view().phase, 'paused')
  assert.equal(view().percent, 42)
  assert.equal(timers.size, 1)
  model.resume()
  assert.equal(view().phase, 'ready')
  assert.notEqual(requests[0].ID, requests.at(-1).ID)
  assert.equal(requests[0].Dir, requests.at(-1).Dir)
  assert.equal(timers.size, 1)
  state.save = async options => { assert.match(options.newFileNames[0], /\.zip$/); return [] }
  await model.save(context)
  assert.equal(view().phase, 'ready')
  files.set('file://user/existing', Buffer.from('preserve'))
  state.save = async () => ['file://user/existing']
  await model.save(context)
  assert.equal(files.get('file://user/existing').toString(), 'preserve')
  assert.equal(deleted.length, 0)
  state.save = async () => ['file://user/destination']
  state.failSave = true
  await model.save(context)
  assert.equal(view().phase, 'ready')
  assert.equal(files.get('file://user/destination').length, 0)
  state.failSave = false
  await model.save(context)
  assert.equal(files.get('file://user/destination').toString(), 'completed bytes')
  assert.equal(timers.size, 0)
  assert.equal(deleted.length, 1)
}
{
  const { state, model, deleted, view, timers } = fixture()
  await model.start(context, 'download')
  assert.equal(view().phase, 'ready')
  for (const expire of timers.values()) expire()
  assert.equal(deleted.length, 1)
  state.native = req => req.Op === 'poll' ? { State: 'complete', Text: 'other host' } : { State: 'running' }
  const job = model.start(context, 'readText')
  model.disconnect()
  await job
  assert.equal(view().phase, 'idle')
  assert.equal(view().preview, '')
}
console.log('PASS: HarmonyOS explicit text, file selection, partial writes, cancellation, resume, ZIP, retry, expiry and session isolation')
