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
  assert.match(panel, /<template #toolbar-start>[\s\S]*?新建站点[\s\S]*?回收站/)
  assert.doesNotMatch(panel, /<Toolbar/)
})

test('site table keeps probe in the overflow action, not its own column', () => {
  const panel = read('src/views/site/components/SiteListPanel.vue')

  assert.doesNotMatch(panel, /title: '探针'/)
  assert.match(panel, /key: 'probe'/)
  assert.match(panel, /<RowActions/)
})
