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

test('terminal drawer reuses the shared shell overlay and labels its target selects', () => {
  const view = read('src/views/terminal/index.vue')
  assert.match(view, /import \{ useShellOverlay \} from '\.\.\/\.\.\/composables\/useShellOverlay'/)
  assert.match(view, /useShellOverlay\(\{[\s\S]*?active: \(\) => sideOpen\.value/)
  assert.match(view, /container: drawerPanel/)
  assert.match(view, /inertRoot: \(\) => drawerRoot\.value/)
  assert.match(view, /initialFocus:[\s\S]*?drawerPanel\.value\?\.querySelector<HTMLElement>\('button:not\(\[disabled\]\)'\)/)
  assert.match(view, /onClose: \(\) => \{ sideOpen\.value = false \}/)
  assert.match(view, /ref="drawerRoot" class="terminal-drawer"/)
  assert.match(view, /ref="drawerPanel"[\s\S]*?class="drawer-panel"[\s\S]*?role="dialog"[\s\S]*?aria-modal="true"[\s\S]*?tabindex="-1"/)
  // The page no longer owns a global Escape listener or a root Esc binding.
  assert.doesNotMatch(view, /function onEscape\(/)
  assert.doesNotMatch(view, /window\.addEventListener\('keydown', onEscape\)/)
  assert.doesNotMatch(view, /@keydown\.esc="sideOpen = false"/)
  // Each target picker has its own accessible name, not only a surrounding group.
  assert.match(view, /:options="kindOptions"[\s\S]*?aria-label="连接目标"/)
  assert.match(view, /:options="nodeOptions"[\s\S]*?aria-label="Agent 节点"/)
  assert.match(view, /:options="sshOptions"[\s\S]*?aria-label="外部 SSH 目标"/)
})

test('terminal side panel separates node load errors from the empty state', () => {
  const side = read('src/views/terminal/components/TerminalSidePanel.vue')
  assert.match(side, /v-if="nodeState\.error && serverList|v-if="nodeState\.error && nodeList\.length"/)
  assert.match(side, /v-else-if="nodeState\.error"[\s\S]*?kind="error"[\s\S]*?读取节点状态失败/)
})
