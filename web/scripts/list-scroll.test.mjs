// Regression guard for narrow-screen list pages. ListPage must own horizontal
// table scrolling, and the database engine chips must wrap instead of forcing
// the toolbar past the viewport.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('ListPage gives tables a readable floor inside a local scroller', () => {
  const page = read('src/components/ui/ListPage.vue')
  assert.match(page, /<div[^>]*class="list-table-scroll"[^>]*>[\s\S]*<UiTable/)
  assert.match(page, /\.list-table-scroll\s*\{[\s\S]*?overflow-x:\s*auto;/)
  assert.match(page, /scrollX\?: number/)
  assert.match(page, /:scroll="\{ x: '100%', minWidth: scrollX \}"/)
  assert.match(page, /\.list-toolbar\s*\{[\s\S]*?flex-wrap:\s*wrap;/)
})

test('database engine row wraps and leaves the engine menu room to shrink', () => {
  const page = read('src/views/database/index.vue')
  const menu = read('src/views/database/components/EngineMenu.vue')
  // The engine strip is Arco's horizontal menu now (it folds overflow on its
  // own); the row and its actions still wrap instead of forcing the page wide.
  assert.match(page, /\.engine-row\s*\{[\s\S]*?flex-wrap:\s*wrap;/)
  assert.match(page, /\.engine-row \.engine-nav\s*\{[\s\S]*?min-width:\s*0;/)
  assert.match(page, /\.engine-actions\s*\{[\s\S]*?flex-wrap:\s*wrap;/)
  assert.match(menu, /<UiMenu[\s\S]*?mode="horizontal"/)
})

test('site list keeps runtime categories outside the table card', () => {
  const page = read('src/views/site/index.vue')
  const panel = read('src/views/site/components/SiteListPanel.vue')
  assert.doesNotMatch(page, /SiteStatsStrip|NginxStatusStrip/)
  assert.match(panel, /<template #before>[\s\S]*?<UiPageTabs/)
  assert.match(panel, /<template #toolbar-start>/)
  assert.doesNotMatch(panel, /<Toolbar/)
})
