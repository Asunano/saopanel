// P0 workspace contract: full-width pages, a list surface that fills the
// viewport and scrolls internally, a top category strip with a visible
// overflow affordance, and a compact header whose help link hugs its text.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('PageShell is full width and only form pages keep a readable cap', () => {
  const shell = read('src/components/ui/PageShell.vue')
  assert.match(shell, /width: 100%/)
  assert.match(shell, /max-width: var\(--page-max\)/)
  assert.doesNotMatch(shell, /margin: 0 auto/)
  assert.match(shell, /\.page-shell-form\s*\{[\s\S]*?max-width: var\(--page-form\)/)
  assert.match(shell, /\.page-shell-form\s*\{[\s\S]*?margin-inline: auto/)
})

test('PageShell fill mode carries a min-height: 0 flex chain', () => {
  const shell = read('src/components/ui/PageShell.vue')
  assert.match(shell, /\.page-shell-fill\s*\{[\s\S]*?height: 100%/)
  assert.match(shell, /\.page-shell-fill\s*\{[\s\S]*?min-height: 0/)
  assert.match(shell, /\.page-shell-fill > \*\s*\{[\s\S]*?min-height: 0/)
})

test('ListPage fills the viewport, scrolls the table and pins the footer', () => {
  const list = read('src/components/ui/ListPage.vue')
  assert.match(list, /<PageShell :fill="fill">/)
  assert.match(list, /class="list-surface"/)
  assert.match(list, /\.list-surface\s*\{[\s\S]*?flex: 1 1 auto/)
  assert.match(list, /\.list-surface\s*\{[\s\S]*?min-height: 0/)
  assert.match(list, /\.list-body\s*\{[\s\S]*?flex-direction: column/)
  assert.match(list, /\.list-table-scroll\s*\{[\s\S]*?flex: 1 1 auto/)
  assert.match(list, /\.list-table-scroll\s*\{[\s\S]*?min-height: 0/)
  assert.match(list, /\.list-table-scroll\s*\{[\s\S]*?overflow-y: auto/)
  assert.match(list, /\.list-pager\s*\{[\s\S]*?flex: 0 0 auto/)
  assert.match(list, /<div class="list-pager">[\s\S]*?<TableFooter/)
  assert.match(list, /\.list-empty\s*\{[\s\S]*?flex: 1 1 auto/)
  assert.match(list, /\.list-table-shell\.has-more \.list-table-scroll/)
  assert.match(list, /overflow-hint="canScrollX && !scrollAtEnd \? '左右滑动查看全部列' : ''"/)
  assert.doesNotMatch(list, /visibleTotal\.value > 10/)
})

test('TableFooter always shows the total and hides only dead paging controls', () => {
  const footer = read('src/components/ui/TableFooter.vue')
  assert.match(footer, /const showPager = computed\(\(\) => !props\.displayedOnly && pages\.value > 1\)/)
  assert.match(footer, /共 \$\{total\} 条/)
  assert.match(footer, /<template v-if="showPager">/)
  assert.match(footer, /aria-label="上一页"/)
  assert.match(footer, /overflowHint/)
  assert.match(footer, /ui-table-overflow-hint/)
})

test('UiPageTabs is a 52px top strip with overflow hints and no wrapping', () => {
  const tabs = read('src/components/ui/UiPageTabs.vue')
  assert.match(tabs, /--page-tabs-height/)
  assert.match(tabs, /min-height: var\(--page-tabs-height\)/)
  assert.match(tabs, /white-space: nowrap/)
  assert.match(tabs, /overflow-x: auto/)
  assert.match(tabs, /canLeft/)
  assert.match(tabs, /canRight/)
  assert.match(tabs, /mask-image: linear-gradient/)
  assert.match(tabs, /aria-label="向左滚动分类"/)
  assert.match(tabs, /aria-label="向右滚动分类"/)
  assert.doesNotMatch(
    tabs,
    /@media \(max-width: 720px\) \{[\s\S]*?\.ui-page-tabs-track \{[\s\S]*?flex-wrap: wrap;/,
  )
})

test('compact PageHeader keeps the expand control next to the description', () => {
  const header = read('src/components/ui/PageHeader.vue')
  assert.match(header, /class="page-header-desc-row"/)
  assert.match(
    header,
    /<div v-if="description" class="page-header-desc-row">[\s\S]*?<p[\s\S]*?<\/p>[\s\S]*?<button/,
  )
  assert.match(header, /\.page-header\.is-compact \.page-header-desc\s*\{[\s\S]*?flex: 0 1 auto/)
})

test('AppShell uses a 208px sider, full-width topbar and keeps theme on mobile', () => {
  const tokens = read('src/tokens.ts')
  const shell = read('src/components/AppShell.vue')
  const css = read('src/styles.css')
  assert.match(tokens, /LAYOUT = \{ sider: 208, rail: 64, topbar: 56 \}/)
  assert.doesNotMatch(
    shell,
    /@media \(max-width: 720px\) \{[\s\S]*?\.topbar-theme\s*\{[\s\S]*?display: none/,
  )
  const inner = css.match(/\.topbar-inner \{([\s\S]*?)\n\}/)?.[1] ?? ''
  assert.match(inner, /width: 100%/)
  assert.doesNotMatch(inner, /max-width:/)
})
