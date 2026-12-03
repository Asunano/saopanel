// DS0 frozen contract: exports, density tokens, list slots and the shared
// component rules business packages are allowed to rely on.

import assert from 'node:assert/strict'
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')
const src = join(root, 'src')

function walk(dir) {
  const out = []
  for (const entry of readdirSync(dir)) {
    const path = join(dir, entry)
    if (statSync(path).isDirectory()) out.push(...walk(path))
    else out.push(path)
  }
  return out
}

function styleBlocks(source) {
  return [...source.matchAll(/<style[^>]*>([\s\S]*?)<\/style>/g)].map((match) => match[1])
}

test('DS0 components are exported from the shared UI entry', () => {
  const index = read('src/components/ui/index.ts')
  for (const name of [
    'Toolbar',
    'TableFooter',
    'StatusTag',
    'RowActions',
    'EmptyState',
    'SettingsRow',
    'SettingsSection',
    'ChartCard',
  ]) {
    assert.match(index, new RegExp(`export \\{ default as ${name} \\}`))
  }
  assert.match(index, /STATUS_TONES/)
  assert.match(index, /type StatusTone/)
  assert.match(index, /RowActionItem \} from/)
  assert.match(index, /ChartRange, ChartLegend \} from/)
})

test('density tokens freeze row, header, control, table and page rhythm', () => {
  const tokens = read('src/tokens.ts')
  assert.match(tokens, /table: 13/)
  assert.match(tokens, /rowHeight: 44/)
  assert.match(tokens, /tableHeaderHeight: 40/)
  assert.match(tokens, /controlHeight: 32/)
  assert.match(tokens, /controlHeightSmall: 28/)
  assert.match(tokens, /tableFont: FONT\.table/)
  assert.match(tokens, /pageGap: 16/)
  assert.match(tokens, /pagePadding: 24/)
  assert.match(tokens, /pageTabsHeight: 52/)
  for (const variable of [
    '--row-height',
    '--table-header-height',
    '--control-height',
    '--control-height-sm',
    '--table-font',
    '--page-gap',
    '--page-padding',
    '--page-tabs-height',
  ]) {
    assert.match(tokens, new RegExp(variable))
  }

  const css = read('src/styles.css')
  const table = read('src/components/ui/UiTable.vue')
  assert.match(table, /class="ui-table"/)
  assert.match(css, /\.ui-table\.ui-table table\s*\{[\s\S]*?font-size: var\(--table-font\)/)
  assert.match(css, /\.ui-table\.ui-table thead th\s*\{[\s\S]*?height: var\(--table-header-height\)/)
  assert.match(
    css,
    /\.ui-table\.ui-table tbody td\s*\{[\s\S]*?height: var\(--row-height\);[\s\S]*?font-size: var\(--fs-table\)/,
  )
  assert.match(css, /body\[arco-theme='dark'\]/)
})

test('PageHeader keeps the desktop title behind the breadcrumb and paints it on phones', () => {
  const header = read('src/components/ui/PageHeader.vue')
  const list = read('src/components/ui/ListPage.vue')
  assert.match(header, /compact\?: boolean/)
  assert.match(header, /descriptionCollapsible\?: boolean/)
  assert.match(header, /class="page-header-title"/)
  assert.match(header, /position: absolute/)
  assert.match(header, /@media \(max-width: 720px\)/)
  assert.match(header, /font-size: var\(--fs-page\)/)
  assert.match(list, /:compact="compactHeader"/)
})

test('ListPage exposes the three toolbar slots, selection footer and shared footer', () => {
  const list = read('src/components/ui/ListPage.vue')
  assert.match(list, /<Toolbar>/)
  assert.match(list, /name="toolbar-start"/)
  assert.match(list, /name="toolbar-context"/)
  assert.match(list, /name="toolbar-end"/)
  assert.match(list, /name="toolbar"/)
  assert.match(list, /name="selection-footer"/)
  assert.match(list, /<TableFooter/)
  assert.match(list, /class="list-pager"/)
  assert.doesNotMatch(list, /visibleTotal\.value > 10/)
  assert.match(list, /displayed-only="displayedOnly"/)
})

test('StatusTag accepts only the semantic tone union and no colour prop', () => {
  const tone = read('src/components/ui/tone.ts')
  const tag = read('src/components/ui/StatusTag.vue')
  assert.match(
    tone,
    /STATUS_TONES = \['success', 'warning', 'danger', 'neutral', 'info'\] as const/,
  )
  assert.match(tag, /tone: StatusTone/)
  assert.match(tag, /text: string/)
  assert.match(tag, /:class="`is-\$\{tone\}`"/)
  assert.doesNotMatch(tag, /color\?:/)
  assert.doesNotMatch(tag, /#[0-9a-f]{3,8}/i)
  assert.match(tag, /status-fg/)
})

test('RowActions clamps visible actions to two and keeps the rest keyboard accessible', () => {
  const row = read('src/components/ui/RowActions.vue')
  assert.match(row, /Math\.min\(2, Math\.max\(1, props\.maxVisible\)\)/)
  assert.match(row, /props\.actions\.slice\(0, limit\.value\)/)
  assert.match(row, /role="menu"/)
  assert.match(row, /role="menuitem"/)
  assert.match(row, /role="separator"/)
  assert.match(row, /event\.key === 'Escape'/)
  assert.match(row, /event\.key === 'ArrowDown'/)
  assert.match(row, /item\.danger/)
})

test('TableFooter always carries total, page size, jump and displayed-only mode', () => {
  const footer = read('src/components/ui/TableFooter.vue')
  assert.match(footer, /displayedOnly/)
  assert.match(footer, /已显示 \$\{shown\} 条/)
  assert.match(footer, /共 \$\{total\} 条/)
  assert.match(footer, /每页/)
  assert.match(footer, /跳至/)
  assert.match(footer, /selectionCount/)
  assert.match(footer, /role="status"/)
})

test('UiPageTabs scrolls horizontally, uses StatusTag and keeps roving focus', () => {
  const tabs = read('src/components/ui/UiPageTabs.vue')
  assert.match(tabs, /overflow-x: auto/)
  assert.match(tabs, /white-space: nowrap/)
  assert.match(tabs, /<StatusTag/)
  assert.match(tabs, /role="tablist"/)
  assert.match(tabs, /@keydown="onKeydown"/)
  assert.match(tabs, /data-tab-key/)
  assert.match(tabs, /item\.key === active/)
  assert.match(tabs, /scrollIntoView/)
})

test('UiModal fixes header and footer while only the body scrolls', () => {
  const modal = read('src/components/ui/UiModal.vue')
  assert.match(modal, /\.ui-modal\.ui-modal > \*\s*\{\s*flex-shrink: 0;/)
  assert.match(modal, /\.ui-modal\.ui-modal > \.ui-modal-body\s*\{[\s\S]*?flex: 1 1 auto;/)
  assert.match(modal, /\.ui-modal\.ui-modal > \.ui-modal-body\s*\{[\s\S]*?overflow: auto;/)
  assert.match(modal, /v-for="\(_, slotName\) in \$slots"/)
})

test('AppShell keeps the compact sider, grouped nav, active indicator and rail', () => {
  const shell = read('src/components/AppShell.vue')
  const tokens = read('src/tokens.ts')
  const css = read('src/styles.css')
  assert.match(tokens, /LAYOUT = \{ sider: 208, rail: 64, topbar: 56 \}/)
  assert.match(shell, /<nav class="sider-nav"/)
  assert.match(shell, /class="nav-group-title"/)
  assert.match(shell, /class="nav-item-indicator"/)
  assert.match(shell, /class="rail-toggle"/)
  assert.match(css, /\.nav-item\.is-active/)
  assert.match(css, /\.nav-item-indicator\s*\{[\s\S]*?width: 2px;/)
  assert.match(css, /\.sider\.rail/)
})

test('Settings and chart shells expose their frozen APIs without a chart dependency', () => {
  const row = read('src/components/ui/SettingsRow.vue')
  const section = read('src/components/ui/SettingsSection.vue')
  const chart = read('src/components/ui/ChartCard.vue')
  assert.match(row, /label: string/)
  assert.match(row, /hint\?: string/)
  assert.match(row, /status\?: string/)
  assert.match(row, /name="control"/)
  assert.match(section, /dirty\?: boolean/)
  assert.match(section, /ui-settings-savebar/)
  assert.match(section, /emit\('save'\)/)
  assert.match(chart, /ranges\?: ChartRange\[\]/)
  assert.match(chart, /legend\?: ChartLegend\[\]/)
  assert.match(chart, /ui-chart-canvas/)
  assert.match(chart, /EmptyState/)
  assert.doesNotMatch(chart, /echarts/i)

  const pkg = JSON.parse(read('package.json'))
  const deps = { ...pkg.dependencies, ...pkg.devDependencies }
  assert.equal(deps.echarts, undefined)
})

test('shared source has no important overrides, Arco selectors or themeOverrides', () => {
  const files = walk(src).filter((file) => /\.(vue|ts|css)$/.test(file))
  for (const file of files) {
    const source = readFileSync(file, 'utf8')
    assert.doesNotMatch(source, /!important/, file)
    assert.doesNotMatch(source, /themeOverrides/, file)
    const css = [...styleBlocks(source), file.endsWith('.css') ? source : ''].join('\n')
    assert.doesNotMatch(css, /(^|[^-\w])\.arco-[\w-]+/m, file)
  }
})
