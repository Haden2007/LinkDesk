// node --disable-warning=ExperimentalWarning tools/test-guest-store.mjs
// Load the actual ArkTS store with an in-memory substitute for the OS. Track
// every write, so a temporary write followed by restoration also fails.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { stripTypeScriptTypes } from 'node:module'

const source = readFileSync(new URL('../harmonyos/entry/src/main/ets/services/HostStore.ets', import.meta.url), 'utf8')
const loadStore = Function('PersistentStorage', 'AppStorage',
  stripTypeScriptTypes(source.replace(/^export /gm, '')) + '\nreturn HostStore')
const direct = '127.0.0.2'
const fixed = host('fixed', direct, 'fixed-id')
const visitor = host('visitor', direct, 'temporary-id')
const local = host('local', '192.0.2.1', 'lan-id')
const alt = host('second', '192.0.2.2', 'lan-2')
const code = 'LD-F-fixture'
const invitation = fixed.pairedIdentity + ' ' + code

function host(name, address, pairedIdentity) {
  return { name, address, pairedIdentity, paired: true, online: false, manual: true }
}

function fixture(overrides = {}) {
  const values = new Map(Object.entries({
    moonHostList: JSON.stringify([local, fixed, alt]),
    moonHost: direct,
    recentHosts: JSON.stringify([direct, alt.address, local.address]),
    hiddenLanHosts: JSON.stringify([visitor.pairedIdentity]),
    directReconnect: invitation,
    ...overrides
  }))
  const writes = []
  const reads = []
  const boot = () => loadStore({
    persistProp(key, value) { if (!values.has(key)) values.set(key, value) }
  }, {
    get(key) { reads.push(key); return values.get(key) },
    setOrCreate(key, value) { writes.push([key, value]); values.set(key, value) }
  })
  const store = boot()
  return { store, boot, values, writes, reads, original: new Map(values),
    stored: key => JSON.parse(values.get(key)) }
}

function addGuest(store, entry = visitor) {
  store.beginGuest()
  store.upsert(entry)
  store.reveal(entry)
  store.rememberAddress(direct)
  store.saveDirect(entry.pairedIdentity, 'LD-F-ephemeral-fixture')
}

{
  const { store, original, values, writes, reads } = fixture()
  const previous = store.load()
  assert.equal(store.isGuest(), false)
  store.beginGuest()
  assert.equal(store.isGuest(), true)
  assert.deepEqual(store.directRoute(), [])
  assert.deepEqual(store.load(), [local, alt])
  assert.deepEqual(store.saved(previous), [local, alt])
  assert.deepEqual(store.visible(previous), [local, alt])
  assert.equal(store.lastAddress(), '')
  assert.deepEqual(store.recentAddresses(), [alt.address, local.address])
  assert.equal(store.isHidden(visitor), false)
  store.saveDirect('', '')
  store.saveDirect(visitor.pairedIdentity, 'LD-F-never-persist')
  assert.deepEqual(store.directRoute(), [])
  assert.equal(reads.includes('directReconnect'), false)
  store.save([visitor])
  assert.deepEqual(store.load(), [local, alt, visitor])
  store.save([])
  assert.deepEqual(store.load(), [local, alt])
  const input = { ...visitor }
  store.upsert(input)
  input.name = 'changed outside store'
  const loaded = store.load()
  assert.deepEqual(loaded, [local, alt, visitor])
  loaded[2].online = true
  assert.equal(store.load()[2].online, false)
  store.save(loaded)
  assert.equal(store.load()[2].online, true)
  assert.equal(store.visible(previous).find(x => x.address === direct).name, visitor.name)
  store.rememberAddress(direct)
  store.rememberAddress(direct)
  store.recentAddresses().pop()
  assert.deepEqual(store.recentAddresses(), [direct, alt.address, local.address])
  assert.equal(store.lastAddress(), direct)
  store.remove(direct)
  assert.equal(store.isHidden(visitor), true)
  assert.equal(store.isHidden(fixed), false)
  assert.deepEqual(store.load(), [local, alt])
  assert.deepEqual(store.recentAddresses(), [alt.address, local.address])
  assert.equal(store.lastAddress(), '')
  store.reveal(visitor)
  assert.equal(store.isHidden(visitor), false)
  store.endGuest()
  store.endGuest()
  assert.equal(store.isGuest(), false)
  assert.deepEqual(store.directRoute(), [fixed.pairedIdentity, code])
  assert.deepEqual(store.load(), previous)
  assert.deepEqual(store.recentAddresses(), [direct, alt.address, local.address])
  assert.equal(store.lastAddress(), direct)
  assert.equal(store.isHidden(visitor), true)
  assert.deepEqual(values, original)
  assert.deepEqual(writes, [])
}

{
  // A process restart must need no cleanup hook to preserve the old pairing.
  const { store, boot, original, values, writes } = fixture()
  addGuest(store)
  assert.equal(store.isGuest(), true)
  const next = boot()
  assert.equal(next.isGuest(), false)
  assert.deepEqual(next.load(), [local, fixed, alt])
  assert.deepEqual(next.directRoute(), [fixed.pairedIdentity, code])
  assert.deepEqual(values, original)
  assert.deepEqual(writes, [])
}

{
  // Cold, empty profile. A second invitation must not inherit any guest data.
  const { store, values, original, writes } = fixture({
    moonHostList: '[]', moonHost: '', recentHosts: '[]', hiddenLanHosts: '[]', directReconnect: ''
  })
  addGuest(store)
  store.save([visitor])
  store.remove(direct)
  assert.equal(store.isHidden(visitor), true)
  store.upsert(visitor)
  store.rememberAddress(direct)
  store.beginGuest()
  assert.deepEqual(store.load(), [])
  assert.deepEqual(store.recentAddresses(), [])
  assert.equal(store.lastAddress(), '')
  assert.equal(store.isHidden(visitor), false)
  store.endGuest()
  assert.deepEqual(store.load(), [])
  assert.deepEqual(values, original)
  assert.deepEqual(writes, [])
}

{
  // Retain LAN edits made while the asynchronous connection was in progress.
  const { store, values, writes, stored } = fixture({ hiddenLanHosts: '[]' })
  addGuest(store)
  store.save([{ ...local, online: true }])
  assert.deepEqual(store.load(), [{ ...local, online: true }, alt, visitor])
  assert.deepEqual(stored('moonHostList'), [{ ...local, online: true }, fixed, alt])
  const fresh = store.load()
  for (const item of fresh) item.online = true
  store.save(fresh)
  assert.deepEqual(stored('moonHostList'), [{ ...local, online: true }, fixed, { ...alt, online: true }])
  store.upsert({ ...local, name: 'updated' })
  store.rememberAddress(local.address)
  assert.deepEqual(store.recentAddresses(), [local.address, direct, alt.address])
  assert.equal(store.lastAddress(), local.address)
  store.rememberAddress(direct)
  assert.equal(values.get('moonHost'), local.address)
  store.remove(alt.address)
  assert.equal(store.isHidden(alt), true)
  assert.equal(store.lastAddress(), direct)
  assert.deepEqual(store.recentAddresses(), [direct, local.address])
  assert.deepEqual(stored('recentHosts'), [local.address, direct])
  store.reveal(alt)
  assert.equal(store.isHidden(alt), false)
  store.endGuest()
  assert.deepEqual(store.load(), [{ ...local, name: 'updated' }, fixed])
  assert.deepEqual(store.directRoute(), [fixed.pairedIdentity, code])
  assert.equal(store.lastAddress(), local.address)
  assert.deepEqual(store.recentAddresses(), [local.address, direct])
  for (const [key, value] of writes) {
    assert.notEqual(key, 'directReconnect')
    assert.doesNotMatch(value, /visitor|temporary-id|ephemeral-fixture/)
  }
}

{
  // A guest and a LAN record can have the same identity. Neither removal
  // may cascade across the boundary, including a fixed device on that LAN.
  const twin = { ...local, pairedIdentity: fixed.pairedIdentity }
  const guestTwin = { ...visitor, pairedIdentity: fixed.pairedIdentity }
  const { store, writes, stored } = fixture({ moonHostList: JSON.stringify([twin, fixed]) })
  addGuest(store, guestTwin)
  store.remove(direct)
  assert.deepEqual(store.load(), [twin])
  assert.equal(store.isHidden(twin), false)
  assert.deepEqual(writes, [])
  store.upsert(guestTwin)
  store.reveal(guestTwin)
  store.remove(twin.address)
  assert.deepEqual(store.load(), [guestTwin])
  assert.equal(store.isHidden(guestTwin), false)
  assert.deepEqual(stored('moonHostList'), [fixed])
  store.endGuest()
  assert.deepEqual(store.load(), [fixed])
  assert.equal(store.isHidden(fixed), false)
  assert.equal(store.isHidden(twin), true)
  assert.deepEqual(store.directRoute(), [fixed.pairedIdentity, code])
}

{
  // Legacy lists with just a last address, and no fixed device. A subsequent
  // LAN write must not accidentally materialize the guest in real history.
  const { store, stored } = fixture({
    moonHostList: JSON.stringify([local]), moonHost: local.address, recentHosts: '[]', directReconnect: ''
  })
  addGuest(store)
  assert.deepEqual(store.recentAddresses(), [direct, local.address])
  store.upsert(alt)
  store.rememberAddress(alt.address)
  assert.deepEqual(store.recentAddresses(), [alt.address, direct, local.address])
  assert.deepEqual(stored('recentHosts'), [alt.address, local.address])
  store.endGuest()
  assert.deepEqual(store.load(), [local, alt])
  assert.deepEqual(store.recentAddresses(), [alt.address, local.address])
  assert.equal(store.lastAddress(), alt.address)
}

{
  const full = Array.from({ length: 12 }, (_, i) => '192.0.2.' + (i + 1))
  const { store, writes } = fixture({ recentHosts: JSON.stringify(full), moonHost: full[0] })
  addGuest(store)
  assert.deepEqual(store.recentAddresses(), [direct, ...full.slice(0, 11)])
  store.endGuest()
  assert.deepEqual(store.recentAddresses(), full)
  assert.deepEqual(writes, [])
  // Ordinary removal outside guest mode still forgets the fixed invitation.
  store.remove(direct)
  assert.deepEqual(store.load(), [local, alt])
  assert.equal(store.directRoute().includes(code), false)
  store.saveDirect(fixed.pairedIdentity, code)
  assert.deepEqual(store.directRoute(), [fixed.pairedIdentity, code])
}

{
  // Replay LAN edits in an ordinary control profile. Interleaving transient
  // guest actions must produce exactly the same persistent state at each step.
  const active = fixture()
  const control = fixture()
  const entries = Array.from({ length: 15 }, (_, i) => host('PC-' + i, '192.0.2.' + (10 + i), 'host-' + i))
  addGuest(active.store)
  for (let i = 0; i < 60; i++) {
    const item = { ...entries[i % entries.length], online: i % 2 === 0 }
    active.store.rememberAddress(direct)
    if (i % 4 === 0) {
      active.store.remove(direct)
      active.store.reveal(visitor)
      active.store.upsert(visitor)
    }
    for (const { store } of [active, control]) {
      if (i % 7 === 0 && i >= entries.length) {
        store.remove(item.address)
      } else {
        store.upsert(item)
        store.rememberAddress(item.address)
        store.reveal(item)
      }
    }
    assert.deepEqual(active.values, control.values)
    assert.equal(active.store.load().find(entry => entry.address === direct).name, visitor.name)
  }
  active.store.endGuest()
  assert.deepEqual(active.store.load(), control.store.load())
  assert.deepEqual(active.store.recentAddresses(), control.store.recentAddresses())
  assert.deepEqual(active.store.lastAddress(), control.store.lastAddress())
}

console.log('PASS: guest isolation, cold restart, fixed pairing, LAN updates, history and same-identity deletion')
