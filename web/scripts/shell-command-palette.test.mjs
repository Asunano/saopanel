// Contracts for the global command palette. Ranking is executed by
// transpiling the pure catalog; the Vue files are checked structurally because
// the repository has no DOM test runner.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

async function catalog() {
  const source = read('src/components/shell/commandCatalog.ts')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  const url = `data:text/javascript;base64,${Buffer.from(outputText).toString('base64')}`
  return import(url)
}

test('catalog exposes every required action and only real module routes', async () => {
  const { buildPaletteCommands } = await catalog()
  const commands = buildPaletteCommands([
    { title: '首页', path: '/dashboard', group: '概览', icon: 'home', enabled: true },
    { title: '站点', path: '/site', group: '应用', icon: 'globe', enabled: true },
    { title: '禁用页', path: '/hidden', group: '应用', icon: 'apps', enabled: false },
  ])
  const titles = commands.map((command) => command.title)
  for (const title of ['刷新当前页', '打开终端', '打开日志', '打开安全', '切换主题', '退出登录']) {
    assert.ok(titles.includes(title), `${title} is missing`)
  }
  assert.ok(titles.includes('首页'))
  assert.ok(titles.includes('站点'))
  assert.ok(!titles.includes('禁用页'))
  assert.equal(commands[0].group, '常用操作')
  for (const command of commands) {
    if (command.kind === 'route') assert.match(command.path, /^\//)
    else assert.match(command.action, /^(refresh|theme|logout)$/)
  }
})

test('fuzzy filtering is token-based, ranked and returns an empty list honestly', async () => {
  const { buildPaletteCommands, filterCommands } = await catalog()
  const commands = buildPaletteCommands([
    { title: '站点', path: '/site', group: '应用', icon: 'globe', enabled: true },
    { title: '监控', path: '/monitor', group: '系统', icon: 'speedometer', enabled: true },
  ])
  assert.equal(filterCommands(commands, '终端')[0].title, '打开终端')
  assert.equal(filterCommands(commands, 'log')[0].title, '打开日志')
  assert.equal(filterCommands(commands, '打开 日志')[0].title, '打开日志')
  assert.equal(filterCommands(commands, '站点')[0].title, '站点')
  assert.equal(filterCommands(commands, '监控').length, 1)
  assert.deepEqual(filterCommands(commands, 'zzzz-no-such-command'), [])
  assert.equal(filterCommands(commands, '   ').length, commands.length)
})

test('AppShell wires the search entry, Ctrl/Cmd+K and a remount refresh', () => {
  const shell = read('src/components/AppShell.vue')
  assert.match(shell, /<ShellSearchButton @open="openPalette" \/>/)
  assert.match(shell, /<CommandPalette/)
  assert.match(shell, /<NotificationCenter v-model:open="notificationsOpen" \/>/)
  assert.match(shell, /<QuickActionsMenu/)
  assert.match(shell, /event\.metaKey \|\| event\.ctrlKey/)
  assert.match(shell, /event\.key\.toLowerCase\(\) === 'k'/)
  assert.match(shell, /contentKey\.value \+= 1/)
  assert.match(shell, /<RouterView v-slot="\{ Component \}">/)
  assert.match(shell, /<component :is="Component" :key="contentKey" \/>/)
})

test('palette owns combobox semantics, keyboard navigation and a no-result state', () => {
  const palette = read('src/components/shell/CommandPalette.vue')
  assert.match(palette, /role="dialog"/)
  assert.match(palette, /aria-modal="true"/)
  assert.match(palette, /role="combobox"/)
  assert.match(palette, /aria-activedescendant/)
  assert.match(palette, /role="listbox"/)
  assert.match(palette, /role="option"/)
  assert.match(palette, /:aria-selected="entry\.index === selected"/)
  assert.match(palette, /event\.key === 'ArrowDown'/)
  assert.match(palette, /event\.key === 'ArrowUp'/)
  assert.match(palette, /event\.key === 'Enter'/)
  assert.match(palette, /kind="filtered"/)
  assert.match(palette, /router\.push\(command\.path\)/)
  assert.match(palette, /useShellOverlay/)
})

test('shell overlays share focus trap, focus return, scroll lock and reduced motion', () => {
  const overlay = read('src/composables/useShellOverlay.ts')
  assert.match(overlay, /document\.body\.style\.overflow = 'hidden'/)
  assert.match(overlay, /event\.key === 'Escape'/)
  assert.match(overlay, /event\.key !== 'Tab'/)
  assert.match(overlay, /previousFocus/)
  assert.match(overlay, /target\.focus\(\)/)
  assert.match(overlay, /unlockScroll\(\)/)

  const drawer = read('src/components/shell/ShellDrawer.vue')
  assert.match(drawer, /role="dialog"/)
  assert.match(drawer, /aria-modal="true"/)
  assert.match(drawer, /prefers-reduced-motion: reduce/)
  assert.match(drawer, /<slot \/>/)

  const palette = read('src/components/shell/CommandPalette.vue')
  assert.match(palette, /prefers-reduced-motion: reduce/)
})

test('shell components stay inside the size budget and never import Arco directly', () => {
  const files = [
    'src/components/AppShell.vue',
    'src/components/shell/CommandPalette.vue',
    'src/components/shell/NotificationCenter.vue',
    'src/components/shell/QuickActionsMenu.vue',
    'src/components/shell/ShellDrawer.vue',
    'src/components/shell/ShellSearchButton.vue',
  ]
  for (const file of files) {
    const text = read(file)
    assert.ok(text.split('\n').length <= 400, `${file} exceeds 400 lines`)
    const script = text.match(/<script[^>]*>([\s\S]*?)<\/script>/)?.[1] ?? ''
    assert.ok(script.split('\n').length - 2 <= 200, `${file} script exceeds 200 lines`)
    assert.doesNotMatch(text, /from\s+['"]@arco-design/)
    assert.doesNotMatch(text, /<a-[a-z]/)
  }
})

test('quick actions expose the six approved entries with menu keyboard support', () => {
  const menu = read('src/components/shell/QuickActionsMenu.vue')
  for (const label of ['刷新当前页', '命令面板', '打开终端', '打开日志', '打开安全', '打开设置']) {
    assert.match(menu, new RegExp(label))
  }
  assert.match(menu, /role="menu"/)
  assert.match(menu, /role="menuitem"/)
  assert.match(menu, /aria-haspopup="menu"/)
  assert.match(menu, /event\.key === 'Escape'/)
  assert.match(menu, /ArrowDown/)
  assert.match(menu, /ArrowUp/)
  // The trigger is an Arco button (a wrapper component), so the focus goes
  // back through its root element instead of the ref itself.
  assert.match(menu, /function focusTrigger\(\)/)
  assert.match(menu, /trigger\.value\?\.\$el/)
})
