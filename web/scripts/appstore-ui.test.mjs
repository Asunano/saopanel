// Source-level contracts for the app store v1 UI. Backend verification lives in
// the Go tests; these assertions keep the SPA on the agent's v1 app surface
// (ledger, index status, index refresh, actions), instead of silently falling
// back to the old four-column table or the legacy /api/appstore endpoints.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('appstore API reads and acts on the v1 app surface', () => {
  const api = read('src/api/appstore.ts')
  // The installed-app ledger and every lifecycle action are v1.
  assert.match(api, /\/api\/v1\/apps/)
  assert.match(api, /items/)
  assert.match(api, /has_more/)
  assert.match(api, /app_version/)
  assert.match(api, /version: catalog\?\.version \|\| app\.app_version/)
  // One action path: /api/v1/apps/{id}/{action}, both segments encoded.
  assert.match(api, /`\/api\/v1\/apps\/\$\{encodeURIComponent\(id\)\}\/\$\{encodeURIComponent\(action\)\}`/)
  assert.match(api, /job_id/)
  // v1 wraps every answer; the client unwraps it or throws the same AppError.
  assert.match(api, /body\.ok !== true/)
  assert.doesNotMatch(api, /\/api\/appstore\/apps/)
  assert.doesNotMatch(api, /\/api\/appstore\/upgrade/)
})

test('listApps merges the installed ledger with the installable catalogue', () => {
  const api = read('src/api/appstore.ts')
  // The two reads are parallel and the catalogue is a v1 read.
  assert.match(api, /Promise\.all\(\[/)
  assert.match(api, /v1<V1AppCatalog>\('\/api\/v1\/apps\/catalog'\)/)
  // A catalogue failure is contained: the ledger still renders.
  assert.match(api, /\/api\/v1\/apps\/catalog'\)\.catch\(\(\) => null\)/)
  // Catalogue-only rows are installable, never installed.
  assert.match(api, /function catalogView\(item: V1AppCatalogItem\): AppView/)
  assert.match(api, /state: 'not_installed'/)
  assert.match(api, /return rows\.sort\(\(a, b\) => a\.id\.localeCompare\(b\.id\)\)/)
})

test('installed rows take catalogue metadata and report an update', () => {
  const api = read('src/api/appstore.ts')
  assert.match(api, /function appView\(app: V1App, catalog\?: V1AppCatalogItem\): AppView/)
  assert.match(api, /catalog\.version !== app\.app_version/)
  for (const field of ['name', 'summary', 'ports', 'requires']) {
    assert.match(api, new RegExp(`catalog\\?\\.${field}`))
  }
  // kind/runtime go through the normalisers, not a raw catalogue word.
  assert.match(api, /viewKind\(catalog, unit\)/)
  assert.match(api, /viewRuntime\(catalog\?\.runtime, unit\)/)
  // The ledger stays the source of install state and the installed version.
  assert.match(api, /state: viewState\(app\.state\)/)
  assert.match(api, /installed_version: app\.app_version/)
})

test('appstore API reads the index status from v1 and narrows the mode', () => {
  const api = read('src/api/appstore.ts')
  // GET /v1/apps/index is the node's own catalogue status; the page keeps the
  // old AppIndexStatus type so no view had to change.
  assert.match(api, /v1<V1AppIndexStatus>\('\/api\/v1\/apps\/index'\)/)
  assert.match(api, /function indexStatus\(st: V1AppIndexStatus\): AppIndexStatus/)
  // The wire mode is a plain string: it is narrowed, and an unknown value must
  // not read as the healthy local catalogue.
  assert.match(api, /st\.mode === 'signed' \|\| st\.mode === 'local' \? st\.mode : 'unconfigured'/)
  // No legacy panel module route is left: every appstore call is v1.
  assert.doesNotMatch(api, /\/api\/appstore\//)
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

test('appstore API refreshes the signed index through v1', () => {
  const api = read('src/api/appstore.ts')
  assert.match(api, /mode: 'local' \| 'signed' \| 'unconfigured'/)
  assert.match(api, /update_available\?: boolean/)
  // POST /v1/apps/index/refresh is the agent's synchronous refresh (P4b). The
  // legacy panel module route must not come back: a button that refreshes the
  // node's index has to go through the node's own v1 surface.
  assert.match(api, /v1<V1AppIndexStatus>\('\/api\/v1\/apps\/index\/refresh', \{ method: 'POST' \}\)/)
  assert.doesNotMatch(api, /\/api\/appstore\/refresh/)
  // The refresh answer is the status, mapped by the same narrowing as the read;
  // the rows are a separate catalogue read the page still assigns.
  assert.match(api, /const status = indexStatus\(/)
  assert.match(api, /return \{ \.\.\.status, apps: await refreshedApps\(\) \}/)
  // A refresh failure is the agent's stable appstore_index_* code, so the page
  // can keep showing the previous generation.
  assert.match(api, /appstore_index_\*/)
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
  assert.match(page, /indexErrorFromRefresh\.value = true/)
  assert.match(page, /:index-error-title="indexErrorFromRefresh \?/)
  assert.match(read('src/errors.ts'), /upstream_timeout/)
  assert.match(page, /<IndexStatusBar[^>]*:status="index"/)
  const notices = read('src/views/appstore/components/StoreNotices.vue')
  assert.match(notices, /SAOPANEL_APPSTORE_INDEX_URL/)
  assert.match(notices, /SAOPANEL_APPSTORE_INDEX_PUBKEY/)
  assert.match(notices, /当前账号可以查看和操作本地应用清单/)
})

test('store warns and blocks mutually exclusive capability providers', () => {
  const api = read('src/api/appstore.ts')
  assert.match(api, /capabilities\?: string\[\]/)
  assert.match(api, /export function appConflict\(app: AppView, apps: AppView\[\]\): AppConflict \| null/)
  assert.match(api, /capabilities: item\.capabilities \?\? \[\]/)

  const page = read('src/views/appstore/index.vue')
  assert.match(page, /appConflict\(app, apps\.value\)/)
  assert.match(page, /:conflict="appConflict\(app, apps\)"/)

  const card = read('src/views/appstore/components/AppStoreCard.vue')
  assert.match(card, /与已安装的 \{\{ conflict\.app\.name \}\} 互斥/)
  assert.match(card, /只能安装一个/)

  const modal = read('src/views/appstore/components/AppActionModal.vue')
  assert.match(modal, /应用互斥，无法安装/)
  assert.match(modal, /两者互斥，\s*只能安装一个/)
  assert.match(modal, /:disabled="busy \|\| \(mode === 'install' && !!conflict\)"/)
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

test('appstore categories use the shared compact tabs and link the result panel', () => {
  const filters = read('src/views/appstore/components/AppStoreFilters.vue')
  const page = read('src/views/appstore/index.vue')
  // The old button/aria-pressed group is replaced by UiPageTabs with counts as
  // badges; the search stays in Toolbar #end.
  assert.match(filters, /<UiPageTabs/)
  assert.match(filters, /:panels="false"/)
  assert.match(filters, /size="small"/)
  assert.match(filters, /aria-label="应用分类"/)
  assert.match(filters, /:items="filters"/)
  assert.match(filters, /badge: props\.counts\.all/)
  assert.match(filters, /<template #end>[\s\S]*?<UiInput/)
  assert.doesNotMatch(filters, /aria-pressed|<UiButton/)
  // The result region is the one tabpanel every tab controls through panelId.
  assert.match(filters, /:panel-id="panelId"/)
  assert.match(page, /panel-id="appstore-results"/)
  assert.match(page, /id="appstore-results"[^>]*role="tabpanel"/)
  // Refresh failure is inline in StoreNotices, not also toasted.
  assert.match(page, /indexErrorFromRefresh\.value = true/)
  assert.doesNotMatch(page, /toast\.error\('索引刷新失败/)
})

test('app action dialog keeps its actions in the modal footer and uses the busy guard', () => {
  const modal = read('src/views/appstore/components/AppActionModal.vue')
  assert.match(modal, /<UiModal[\s\S]*?:busy="busy"/)
  assert.match(modal, /<template #footer>[\s\S]*?确认安装/)
  assert.doesNotMatch(modal, /:footer="false"|:mask-closable|@cancel=/)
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

test('card offers only the six v1 lifecycle actions', () => {
  const card = read('src/views/appstore/components/AppStoreCard.vue')
  const page = read('src/views/appstore/index.vue')
  // POST /v1/apps/{id}/{action} has no cancel: an install already queued runs
  // to its end, so the installing branch is a disabled label, not a button.
  assert.doesNotMatch(card, /emit\('cancel'/)
  assert.doesNotMatch(page, /run\('cancel'/)
  assert.match(card, /安装中/)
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

test('index notices and the last error are Arco collapse, not <details>', () => {
  const notices = read('src/views/appstore/components/StoreNotices.vue')
  const bar = read('src/views/appstore/components/IndexStatusBar.vue')
  assert.match(notices, /<UiCollapse class="notice-detail" :bordered="false">/)
  assert.match(notices, /<UiCollapseItem value="rules" header="校验规则">/)
  assert.match(bar, /<UiCollapse v-if="status\.last_error" class="error-row" :bordered="false">/)
  assert.match(bar, /<UiCollapseItem value="error" header="索引错误">/)
  assert.doesNotMatch(notices, /<details|<summary/)
  assert.doesNotMatch(bar, /<details|<summary/)
})
