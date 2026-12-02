// Contract checks for the dense database work surface. They keep the page from
// drifting back to a server rail plus nested cards while the backend contracts
// stay unchanged.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('database page is one full-height top tab workspace', () => {
  const page = read('src/views/database/index.vue')

  assert.match(page, /<PageShell v-else fill class="database-page">/)
  assert.match(page, /<UiPageTabs/)
  assert.match(page, /\.database-page :deep\(\.ui-page-tabs\)/)
  assert.match(page, /display: flex;[\s\S]*?min-height: 0;[\s\S]*?flex-direction: column;/)
  assert.match(page, /\.database-page :deep\(\.ui-tab-panel\)/)
  assert.match(page, /服务器数据库/)
  assert.match(page, /外部只读源/)
})

test('server selection is a compact picker and one toolbar, not a rail', () => {
  const panel = read('src/views/database/components/DatabaseServers.vue')
  const css = read('src/views/database/components/DatabaseServers.css')

  assert.match(panel, /<Toolbar aria-label="数据库服务器工具栏">/)
  assert.doesNotMatch(panel, /server-list|server-item/)
  assert.match(panel, /class="instance-field"/)
  assert.match(panel, /class="select-wrap"/)
  assert.match(panel, /v-for="item in detailTabs"/)
  assert.match(panel, /class="tab-body"/)
  assert.match(panel, /role="tablist"/)
  assert.match(panel, /onTabKeydown/)
  assert.match(css, /\.select-wrap > \*/)
  assert.match(css, /\.tab-body > \*/)
  assert.match(css, /\.sub-tab\.is-active/)
})

test('database, account and backup panels own the remaining height', () => {
  const databases = read('src/views/database/components/ServerDatabasePanel.vue')
  const accounts = read('src/views/database/components/ServerUsersPanel.vue')
  const backups = read('src/views/database/components/ServerBackupList.vue')

  for (const source of [databases, accounts, backups]) {
    assert.match(source, /min-height: 0/)
    assert.match(source, /overflow: auto/)
  }
  assert.match(databases, /mobileColumns/)
  assert.match(databases, /scrollX/)
  assert.match(accounts, /mobileColumns/)
  assert.match(accounts, /<UiTable/)
  assert.match(accounts, /v-if="compact && record.host"/)
  assert.match(accounts, /align-items: flex-start/)
})

test('read-only sources use the same work surface without an engine select duplicate', () => {
  const sources = read('src/views/database/components/SourceRegistryPanel.vue')

  assert.match(sources, /<section class="registry-surface">/)
  assert.match(sources, /\.registry-surface \{[\s\S]*?min-height: 0;[\s\S]*?overflow: hidden;/)
  assert.match(sources, /\.table-scroll \{[\s\S]*?flex: 1 1 auto;[\s\S]*?overflow: auto;/)
  assert.match(sources, /engineChips/)
  assert.doesNotMatch(sources, /engineOptions/)
  assert.doesNotMatch(sources, /<UiSelect/)
})
