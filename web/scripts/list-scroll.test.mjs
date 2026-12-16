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

test('database engine chips wrap on narrow screens', () => {
  const page = read('src/views/database/index.vue')
  // The chips share a wrapping block with the advanced body; the selector list
  // may grow, but the wrap must stay on the chips themselves.
  assert.match(page, /\.chips[^{}]*\{[\s\S]*?flex-wrap:\s*wrap;/)
})

test('site list keeps runtime categories outside the table card', () => {
  const page = read('src/views/site/index.vue')
  const panel = read('src/views/site/components/SiteListPanel.vue')
  assert.doesNotMatch(page, /SiteStatsStrip|NginxStatusStrip/)
  assert.match(panel, /<template #before>[\s\S]*?<UiPageTabs/)
  assert.match(panel, /<template #toolbar-start>/)
  assert.doesNotMatch(panel, /<Toolbar/)
})
