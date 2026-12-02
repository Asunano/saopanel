// Source-level contracts for the app store v1 UI. Backend verification lives in
// the Go tests; these assertions keep the SPA on the signed-index and upgrade
// endpoints instead of silently falling back to the old four-column table.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('appstore API uses index, refresh and upgrade contracts', () => {
  const api = read('src/api/appstore.ts')
  assert.match(api, /mode: 'local' \| 'signed' \| 'unconfigured'/)
  assert.match(api, /update_available\?: boolean/)
  assert.match(api, /fetch\('\/api\/appstore\/index'\)/)
  assert.match(api, /fetch\('\/api\/appstore\/refresh', \{ method: 'POST' \}\)/)
  assert.match(api, /fetch\('\/api\/appstore\/upgrade'/)
  assert.match(api, /JSON\.stringify\(\{ id \}\)/)
  for (const field of [
    'configured',
    'source',
    'generated_at',
    'last_refresh_at',
    'last_error',
    'last_error_code',
    'manifest_count',
  ]) {
    assert.match(api, new RegExp(`${field}[?]?:`))
  }
})

test('index status distinguishes local, signed and unconfigured', () => {
  const bar = read('src/views/appstore/components/IndexStatusBar.vue')
  assert.match(bar, /mode === 'signed'.*已签名/)
  assert.match(bar, /mode === 'unconfigured'.*未配置/)
  assert.match(bar, /return \{ text: '本地', color: 'gray' \}/)
  assert.match(bar, /status\.last_error/)
  assert.match(bar, /status\.last_error_code/)
  assert.match(bar, /toLocaleString\('zh-CN', \{ hour12: false \}\)/)
})

test('page refreshes the signed index explicitly and never hides an error', () => {
  const page = read('src/views/appstore/index.vue')
  assert.match(page, /refreshSignedIndex/)
  assert.match(page, /await refreshIndex\(\)/)
  assert.match(page, /索引刷新失败，继续使用上一份可用缓存/)
  assert.match(page, /<IndexStatusBar[^>]*:status="index"/)
  const notices = read('src/views/appstore/components/StoreNotices.vue')
  assert.match(notices, /SAOPANEL_APPSTORE_INDEX_URL/)
  assert.match(notices, /SAOPANEL_APPSTORE_INDEX_PUBKEY/)
  assert.match(notices, /当前账号可以查看和操作本地应用清单/)
})

test('card surfaces update availability and routes the upgrade action', () => {
  const card = read('src/views/appstore/components/AppStoreCard.vue')
  assert.match(card, /app\.update_available/)
  assert.match(card, /新版本可用/)
  assert.match(card, /@click="emit\('upgrade', app\)"/)
  assert.match(card, /失败会保留或回滚旧版本/)
  assert.match(card, /已安装 <strong>\{\{ app\.installed_version \}\}<\/strong>/)

  const page = read('src/views/appstore/index.vue')
  assert.match(page, /@upgrade="ask\('upgrade', \$event\)"/)
  assert.match(page, /await upgradeApp\(target\.id\)/)
  assert.match(page, /@confirm="confirmAction"/)
})

test('install and upgrade dialogs state impact and requirements', () => {
  const modal = read('src/views/appstore/components/AppActionModal.vue')
  assert.match(modal, /升级会重启应用服务/)
  assert.match(modal, /安装会写入面板托管目录/)
  assert.match(modal, /安装前检查/)
  assert.match(modal, /失败时保留或回滚旧版本/)
  assert.match(modal, /确认升级/)
  assert.match(modal, /确认安装/)
})

test('app store uses a responsive card grid instead of a squeezed table', () => {
  const page = read('src/views/appstore/index.vue')
  assert.match(page, /class="store-workbench"/)
  assert.match(page, /class="store-filter-row"/)
  assert.match(page, /class="store-content"/)
  assert.match(page, /grid-template-columns: repeat\(auto-fit, minmax\(320px, 1fr\)\)/)
  assert.match(page, /@media \(max-width: 480px\)/)
  assert.match(page, /minmax\(0, 1fr\)/)
  assert.doesNotMatch(page, /<ListPage/)
})

test('docker runtime cards show image, container name and live state', () => {
  const api = read('src/api/appstore.ts')
  assert.match(api, /runtime: 'systemd' \| 'docker' \| 'files'/)
  assert.match(api, /image\?: string/)
  assert.match(api, /container_name\?: string/)
  assert.match(api, /container_state\?: string/)
  assert.match(api, /container_health\?: string/)

  const card = read('src/views/appstore/components/AppStoreCard.vue')
  assert.match(card, /Docker 容器/)
  assert.match(card, /app\.image/)
  assert.match(card, /app\.container_name/)
  assert.match(card, /containerText\[app\.container_state\]/)

  const modal = read('src/views/appstore/components/AppActionModal.vue')
  assert.match(modal, /安装会创建面板托管容器/)
  assert.match(modal, /先创建并验证新容器/)
  assert.match(modal, /数据卷不会删除/)
})
