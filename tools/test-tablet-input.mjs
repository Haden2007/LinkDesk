// Replay tablet input at the same handlers used by the streaming page.
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import {stripTypeScriptTypes} from 'node:module'

const page = readFileSync(new URL('../harmonyos/entry/src/main/ets/pages/StreamPage.ets', import.meta.url), 'utf8')
const body = ['handleConvertedMouse', 'handleDesktopScroll', 'sendWheelDelta',
  'resetDesktopMouse', 'setDesktopLeft', 'handleDesktopMouse'].map(name => {
  const start = page.indexOf('  private ' + name + '(')
  assert.ok(start >= 0, name)
  return page.slice(start, page.indexOf('\n  }', start) + 4)
}).join('\n')
const TouchType = {Down: 0, Up: 1, Move: 2, Cancel: 3}
const SourceTool = {Finger: 1, MOUSE: 7, TOUCHPAD: 9}
const MouseAction = {Press: 1, Release: 2, Move: 3, LEAVE_WINDOW: 5, CANCEL: 13}
const Page = Function('TouchType', 'SourceType', 'SourceTool', 'AxisAction', 'MouseAction', 'MouseButton',
  'return ' + stripTypeScriptTypes('class Page {\n' + body + '\n}'))(
  TouchType, {Mouse: 1}, SourceTool, {END: 3, CANCEL: 4}, MouseAction, {Left: 1})
const events = []
const p = Object.assign(new Page(), {connected: true, desktopLeftDown: false, videoWidthVp: 1120, videoHeightVp: 700,
  bridge: {sendMouseScroll: (...args) => events.push(args), sendMousePosition: () => {},
    sendMouseButton: (...args) => events.push(['button', ...args])}})
p.resetDesktopMouse()
const touch = (type, y, pressure = 3, sourceTool = SourceTool.Finger) => p.handleConvertedMouse({
  source: 2, sourceTool, pressure, type, changedTouches: [{x: 560, y, id: 0}]})
assert.equal(touch(TouchType.Down, 350), false)
p.handleDesktopMouse({action: MouseAction.Move, x: 560, y: 350, button: 0})
assert.equal(touch(TouchType.Down, 350, 1), false)
assert.equal(touch(TouchType.Down, 356), false)
for (const n of [-1, 1, 6, -6]) {
  assert.ok(touch(TouchType.Down, 350))
  for (let i = 1; i <= 60; i++) assert.ok(touch(TouchType.Move, 350 + 24 * n * i / 60))
  assert.ok(touch(TouchType.Up, 350 + 24 * n))
  assert.deepEqual(events.splice(0), Array.from({length: Math.abs(n)}, () => [120 * Math.sign(n)]))
}
touch(TouchType.Down, 350)
touch(TouchType.Cancel, 350)
assert.equal(touch(TouchType.Up, 350), false)
touch(TouchType.Down, 350, 3, SourceTool.MOUSE)
p.handleDesktopMouse({action: MouseAction.Press, button: 1, x: 560, y: 350})
p.handleDesktopMouse({action: MouseAction.CANCEL})
assert.deepEqual(events.splice(0), [['button', 7, 1], ['button', 8, 1]])
const axis = (tool, dx, dy) => p.handleDesktopScroll({sourceTool: tool, action: 2,
  getHorizontalAxisValue: () => dx, getVerticalAxisValue: () => dy})
axis(SourceTool.MOUSE, 15, -15)
for (let i = 0; i < 4; i++) axis(SourceTool.TOUCHPAD, 0, .25)
axis(SourceTool.MOUSE, 0, NaN)
assert.deepEqual(events.splice(0), [[120], [120, true], [-1]])
console.log('Tablet mouse, converted wheel, touch isolation and fractional axis tests passed')
