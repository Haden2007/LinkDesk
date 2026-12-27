// Exercise the exact ArkTS session object without loading native audio.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { stripTypeScriptTypes } from 'node:module'
const url = new URL('../harmonyos/entry/src/main/ets/common/VoiceSession.ets', import.meta.url)
const js = stripTypeScriptTypes(readFileSync(url, 'utf8'), {mode: 'transform'})
const {VoiceSession, VoicePhase} = await import('data:text/javascript;charset=utf-8,' + encodeURIComponent(js))
const yes = async () => true
const eligible = () => true
for (const mode of [1,2]) {
  let id = 0, opens = 0, ends = 0, state = 1, muted = 0, phase, notice
  const io = {
    requestVoice(m) { assert.equal(m,mode); return ++id },
    voiceState(i) { assert.equal(i,id); return state },
    openVoice(i) { assert.equal(i,id); assert.equal(state,2); opens++; return true },
    endVoice(i) { assert.equal(i,id); ends++ },
    muteVoice(i,m) {assert.equal(i,id); muted += m ? 1 : -1; return true}
  }
  const session = new VoiceSession(io,(p,m,s)=>{phase=p;notice=s})
  await session.request(mode,yes,()=>false)
  assert.equal(id,0)
  await session.request(mode,async()=>false,eligible)
  assert.match(notice,/权限/)
  let release
  const request=session.request(mode,()=>new Promise(r=>{release=r}),eligible)
  assert.equal(phase,VoicePhase.Permission)
  session.stop()
  release(true)
  await request
  assert.equal(id,0)
  for (state of [3,4,5,6,0]) {
    await session.request(mode,yes,eligible)
    session.tick(true)
    assert.equal(phase,VoicePhase.Idle)
    assert.ok(notice)
  }
  assert.equal(opens,0)
  assert.equal(ends,5)
  state=1
  await session.request(mode,yes,eligible)
  assert.equal(phase,VoicePhase.Connecting)
  session.tick(true)
  session.tick(false)
  state=2
  session.tick(true)
  assert.equal(opens,0)
  await session.request(mode,yes,eligible)
  await session.request(mode,yes,eligible)
  session.tick(true)
  session.tick(true)
  assert.equal(opens,1)
  assert.equal(phase,VoicePhase.Active)
  session.toggleMute()
  assert.equal(muted,1)
  session.toggleMute()
  assert.equal(muted,0)
  session.tick(false)
  session.stop()
  assert.equal(ends,7)
  assert.equal(phase,VoicePhase.Idle)
  io.openVoice = () => false
  await session.request(mode,yes,eligible)
  session.tick(true)
  assert.equal(ends,8)
  assert.equal(phase,VoicePhase.Idle)
  for (const withTick of [true,false]) {
    const before = id
    const slow = session.request(mode,()=>new Promise(r=>{release=r}),eligible)
    session.deadline = Date.now()
    if (withTick) session.tick(true)
    release(true)
    await slow
    assert.equal(id,before)
    assert.equal(phase,VoicePhase.Idle)
    assert.match(notice,/超时/)
  }
  io.openVoice = () => { throw Error('must not open after a late grant') }
  await session.request(mode,yes,eligible)
  session.deadline = Date.now()
  session.tick(true)
  assert.equal(ends,9)
  assert.equal(phase,VoicePhase.Idle)
  assert.match(notice,/超时/)
  io.openVoice = () => true
  await session.request(mode,yes,eligible)
  session.tick(true)
  session.deadline = 0
  session.tick(true)
  assert.equal(phase,VoicePhase.Active)
  session.stop()
}
console.log('Harmony voice lifecycle passed: permission, cancellation, denied/legacy/unavailable, modes, mute, background, release')
