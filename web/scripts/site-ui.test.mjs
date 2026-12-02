// The site list is intentionally one flat work surface. These guards keep a
// later iteration from re-adding the stats strip, nginx banner, or a second
// toolbar above the table.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('site page is header + runtime tabs + one toolbar + one table', () => {
  const index = read('src/views/site/index.vue')
  const panel = read('src/views/site/components/SiteListPanel.vue')

  assert.doesNotMatch(index, /SiteStatsStrip|NginxStatusStrip/)
  assert.match(panel, /description="管理站点、证书与备份"/)
  assert.match(panel, /<template #extra>[\s\S]*?nginx-status/)
  assert.match(panel, /<template #before>[\s\S]*?<UiPageTabs/)
  // The strip filters the table below it; it must not reach into the wrapper to
  // hide panels it does not use.
  assert.match(panel, /:panels="false"/)
  assert.doesNotMatch(panel, /:deep\(\.ui-page-tabs|:deep\(\.ui-tab-panel/)
  assert.match(panel, /<template #toolbar-start>[\s\S]*?新建站点[\s\S]*?回收站/)
  assert.doesNotMatch(panel, /<Toolbar/)
})

test('site table keeps probe in the overflow action, not its own column', () => {
  const panel = read('src/views/site/components/SiteListPanel.vue')

  assert.doesNotMatch(panel, /title: '探针'/)
  assert.match(panel, /key: 'probe'/)
  assert.match(panel, /key: 'settings', label: '设置'/)
  assert.match(panel, /<RowActions/)
})

test('site settings open in a dialog without unmounting the list', () => {
  const index = read('src/views/site/index.vue')
  const modal = read('src/views/site/components/SiteSettingsModal.vue')

  assert.match(index, /<SiteListPanel/)
  assert.match(index, /<SiteSettingsModal/)
  assert.doesNotMatch(index, /<SiteDetail/)
  assert.match(index, /query: \{ \.\.\.route\.query, id: site\.id, tab: 'overview' \}/)
  assert.match(index, /delete query\.id/)
  assert.match(index, /delete query\.tab/)

  assert.match(modal, /<UiModal/)
  assert.match(modal, /:width="1100"/)
  assert.match(modal, /height: '85vh'/)
  assert.match(modal, /class="settings-nav"/)
  assert.match(modal, /:active-key="active"/)
  assert.match(modal, /deleteSite\(/)
  assert.match(modal, /@click="emit\('probe', site\)"/)
})

test('site settings use one content header and a dense section rail', () => {
  const modal = read('src/views/site/components/SiteSettingsModal.vue')

  assert.doesNotMatch(modal, /settings-toolbar/)
  assert.doesNotMatch(modal, /settings-nav-caption/)
  assert.match(modal, /title: '基础信息'/)
  assert.match(modal, /class="settings-content-actions"/)
  assert.match(modal, /revealActiveNav/)
})

test('site category is a light tag under the site name', () => {
  const panel = read('src/views/site/components/SiteListPanel.vue')

  assert.match(panel, /<UiTag v-if="record\.category" size="small" color="gray">/)
})
