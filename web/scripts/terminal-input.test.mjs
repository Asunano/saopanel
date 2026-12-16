import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import {
  appendTerminal,
  decodeBase64,
  encodeBase64,
  keySequence,
} from '../src/views/terminal/input.ts'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

const key = (value, mods = {}) => ({
  key: value, ctrlKey: false, metaKey: false, altKey: false, shiftKey: false, ...mods,
})

test('keyboard mapping covers interrupt, arrows, printable keys and paste-safe shortcuts', () => {
  assert.equal(keySequence(key('Enter')), '\r')
  assert.equal(keySequence(key('c', { ctrlKey: true })), '\x03')
  assert.equal(keySequence(key('D', { ctrlKey: true })), '\x04')
  assert.equal(keySequence(key('ArrowUp')), '\x1b[A')
  assert.equal(keySequence(key('ArrowLeft')), '\x1b[D')
  assert.equal(keySequence(key('Delete')), '\x1b[3~')
  assert.equal(keySequence(key('a')), 'a')
  assert.equal(keySequence(key('中')), '中')
  assert.equal(keySequence(key('C', { ctrlKey: true, shiftKey: true })), null)
  assert.equal(keySequence(key('v', { metaKey: true })), null)
  assert.equal(keySequence(key('Shift')), null)
})

test('terminal buffer strips ANSI and handles carriage return/backspace', () => {
  assert.equal(appendTerminal('', '\x1b[31mred\x1b[0m'), 'red')
  assert.equal(appendTerminal('progress 10%', '\rprogress 100%'), 'progress 100%')
  assert.equal(appendTerminal('abc', '\b\bZ'), 'aZ')
  assert.equal(appendTerminal('', 'x'.repeat(20), 5), 'xxxxx')
})

test('base64 round-trips arbitrary terminal bytes', () => {
  for (const text of ['echo hello', '中文输出', 'a\r\nb\x03']) {
    assert.equal(decodeBase64(encodeBase64(text)), text)
  }
})

test('terminal route is registered and the view uses a real WebSocket', () => {
  const moduleView = read('src/views/ModuleView.vue')
  assert.match(moduleView, /component === 'terminal'/)
  assert.match(moduleView, /TerminalView/)
  const view = read('src/views/terminal/index.vue')
  const session = read('src/views/terminal/session.ts')
  assert.match(view, /管理员 root shell/)
  assert.match(session, /new WebSocket/)
  assert.match(session, /type: 'input'/)
  assert.match(session, /type: 'resize'/)
  assert.match(session, /type: 'close'/)
})

test('terminal stays a fixed full-height workspace with a reachable side panel', () => {
  const view = read('src/views/terminal/index.vue')
  // P9-4 split the view's styles into terminal.css; bind the file and assert
  // the layout there instead of looking for CSS inside the SFC.
  const css = read('src/views/terminal/terminal.css')
  assert.match(view, /<style scoped src="\.\/terminal.css"><\/style>/)
  assert.match(view, /<PageShell fill>/)
  assert.match(view, /class="terminal-workspace"/)
  assert.match(css, /\.risk-bar \{[\s\S]*?flex: 0 0 auto/)
  assert.match(css, /\.terminal-workspace \{[\s\S]*?flex: 1/)
  assert.match(view, /class="side-jump-group"/)
  assert.match(view, /class="terminal-drawer"/)
  assert.match(css, /@media \(max-width: 1100px\)/)
  assert.match(css, /@media \(max-width: 720px\)[\s\S]*?height: 80dvh/)
})
