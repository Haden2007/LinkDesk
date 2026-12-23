// node --disable-warning=ExperimentalWarning tools/test-invitation.mjs
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { stripTypeScriptTypes } from 'node:module'

const source = readFileSync(new URL('../harmonyos/entry/src/main/ets/common/Invitation.ets', import.meta.url), 'utf8')
const { singleInvitation } = await import('data:text/javascript,' + encodeURIComponent(stripTypeScriptTypes(source)))
const origin = Buffer.from('https://test.invalid').toString('base64url')
const secret = Buffer.alloc(18, 1).toString('base64url')
const slot = Buffer.alloc(32, 2).toString('base64url')
const iroh = 'LD-I1-' + 'a'.repeat(96)
assert.equal(singleInvitation(iroh), iroh)
assert.equal(singleInvitation(iroh + '.'), '')
assert.equal(singleInvitation(iroh.slice(0, 40)), '')
assert.equal(singleInvitation('https://example.org/' + iroh), '')
const code = 'LD-F-' + secret + '.' + origin + '.' + slot
for (const tag of ['F', 'R', 'D']) {
  const value = code.replace('LD-F-', 'LD-' + tag + '-')
  assert.equal(singleInvitation(value), value)
  assert.equal(singleInvitation('\uFEFF' + value.slice(0, 21) + '\r\n\u200B' + value.slice(21) + ' '), value)
}
assert.equal(singleInvitation('LD-D-' + secret + '.' + origin), 'LD-D-' + secret + '.' + origin)
for (const invalid of ['', 'LD4-O-test', 'LD6P-O-test', 'https://test.invalid/' + code, code + code,
  code.slice(0, -1), code.replace(secret, '1234'), code.replace(slot, ''), code + '\0', ' '.repeat(1024) + code]) {
  assert.equal(singleInvitation(invalid), '')
}
console.log('PASS: HarmonyOS QR and text invitation format')

// Exercise the real scan and saved-route handlers with ScanKit and transport stubbed.
const page = readFileSync(new URL('../harmonyos/entry/src/main/ets/pages/Index.ets', import.meta.url), 'utf8')
function method(name) {
  const start = page.indexOf(' ' + name + '(')
  assert.ok(start > 0, name)
  return page.slice(page.lastIndexOf('\n', start), page.indexOf('\n  }', start) + 4)
}
const controller = stripTypeScriptTypes('class Controller {\n' +
  ['scanInvitation', 'connectInvitation', 'onHostClick', 'trySavedDirect'].map(method).join('\n') + '\n}')
let resolveScan
const host = { address: 'loopback', paired: true, pairedIdentity: 'saved', online: true }
const Controller = Function('scanBarcode','scanCore','singleInvitation','HostStore','MoonBridgeService','promptAction',
  controller + '\nreturn Controller')(
  { startScanForResult: () => new Promise(resolve => { resolveScan = resolve }) }, { ScanType: { QR_CODE: 1 } },
  singleInvitation, { directRoute: () => ['saved', code], load: () => [host] }, { DIRECT_HOST: host.address },
  { showToast() {} })
for (const value of [code, code.replace(secret, 'x'.repeat(24)), 'https://test.invalid']) {
  const client = new Controller()
  const attempts = []
  client.getUIContext = () => ({ getHostContext() {} })
  client.startDirect = (...args) => { attempts.push(args); return true }
  const pending = client.scanInvitation()
  assert.equal(client.trySavedDirect('saved', true), false)
  resolveScan({ originalValue: value })
  await pending
  assert.equal(client.scanningInvitation, false)
  assert.deepEqual(attempts, value === code ? [[code,'saved']] : value.startsWith('LD-') ? [[value]] : [])
  if (value === code) assert.equal(client.openAfterReconnect, true)
}
console.log('PASS: saved QR reconnect, new QR, invalid QR and background reconnect guard')
