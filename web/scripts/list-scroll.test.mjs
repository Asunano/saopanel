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
  assert.match(page, /\.chips\s*\{[\s\S]*?flex-wrap:\s*wrap;/)
})

test('site nginx banner can break long package paths on a phone', () => {
  const page = read('src/views/site/index.vue')
  assert.match(page, /\.banner\s*\{[\s\S]*?overflow-wrap:\s*anywhere;/)
  assert.match(page, /@media \(max-width: 720px\) \{[\s\S]*?\.banner\s*\{[\s\S]*?flex:\s*1 1 100%;/)
})
