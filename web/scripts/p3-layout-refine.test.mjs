// Layout contract for the security, system and settings refinement:
// top-level categories own the viewport, content scroll happens inside each
// active tab, and list surfaces pin their footer instead of relying on a
// viewport-height calculation.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('security fills its workspace and scrolls inside the active tab', () => {
  const page = read('src/views/security/index.vue')
  const tabs = read('src/components/ui/UiPageTabs.vue')
  assert.match(page, /<PageShell fill class="security-page">/)
  assert.match(page, /\.security-page\s*\{[\s\S]*?min-height: 0/)
  // The page opts into the wrapper's full-height chain instead of restating its
  // internal classes, then owns the surface that actually scrolls.
  assert.match(page, /<UiPageTabs\b[^<]*\bfill\b/)
  assert.match(page, /\.security-tab\s*\{[\s\S]*?flex: 1 1 auto/)
  assert.match(
    tabs,
    /\.ui-page-tabs\.is-fill > \.ui-page-tabs-panel\s*\{[\s\S]*?flex: 1 1 auto/,
  )
  assert.match(page, /overflow-y: auto/)
  // Inactive categories must not paint. The wrapper guarantees that next to the
  // panel rules that make the panel a flex container.
  assert.match(tabs, /\.ui-page-tabs-panel\[hidden\]\s*\{\s*display: none;/)
  assert.doesNotMatch(page, /:deep\(\.ui-page-tabs|:deep\(\.ui-tab-panel/)
  assert.match(page, /description="风险概览、访问控制与主机加固/)
  assert.doesNotMatch(page, /min-height: calc\(100dvh - 330px\)/)
})

test('security overview removes duplicate hero actions and keeps a 2-column matrix', () => {
  const overview = read('src/views/security/components/SecurityOverview.vue')
  const matrix = read('src/views/security/components/ProtectionGrid.vue')
  assert.match(overview, /<div class="overview-stack">/)
  assert.match(overview, /title="风险发现"/)
  assert.match(overview, /title="防护状态"|ProtectionGrid/)
  assert.doesNotMatch(overview, /type="primary" :loading="refreshing"/)
  assert.match(overview, /回顾|最近安全事件/)
  assert.match(matrix, /grid-template-columns: repeat\(2, minmax\(0, 1fr\)\)/)
  assert.match(matrix, /const healthy = computed/)
  assert.match(matrix, /项正常/)
})

test('settings keeps categories close to the page header and drops the two-column copy below 1600px', () => {
  const page = read('src/views/settings/index.vue')
  assert.match(page, /description="面板身份、账户安全、访问控制与更新通道。"/)
  assert.match(page, /\.settings-page\s*\{[\s\S]*?gap: var\(--sp-12\)/)
  assert.match(page, /\.settings-main \.settings-tabs\s*\{[\s\S]*?gap: var\(--sp-12\)/)
  assert.match(page, /@media \(min-width: 1600px\)/)
  assert.match(page, /grid-template-columns: minmax\(0, 1fr\) 300px/)
})

test('dangerous docker settings keep a typed confirmation and a warning surface', () => {
  // Docker access is a module switch on the Docker page now; the typed
  // confirmation moved with it and the settings access tab carries no Docker
  // surface at all.
  const docker = read('src/views/docker/components/DockerAccessSettings.vue')
  const access = read('src/views/settings/components/AccessNetworkCard.vue')
  assert.match(docker, /Docker socket 等同 root 权限/)
  assert.match(docker, /<UiTypedConfirm/)
  assert.match(docker, /允许所有容器/)
  assert.match(docker, /@confirm="confirmAllowAll"/)
  assert.match(docker, /class="allow-all"/)
  assert.doesNotMatch(access, /<DockerAccess|allow_all_containers/)
})

test('system tabs fill the viewport and both tables share one internal-scroll surface', () => {
  const page = read('src/views/system/index.vue')
  const tabs = read('src/components/ui/UiPageTabs.vue')
  const services = read('src/views/system/components/SystemServicesTab.vue')
  const processes = read('src/views/system/components/SystemProcessesTab.vue')
  const surface = read('src/views/system/components/SystemWorkSurface.css')
  assert.match(page, /<PageShell fill class="system-page">/)
  assert.match(page, /<UiPageTabs\b[^<]*\bfill\b/)
  assert.match(page, /\.system-tab\s*\{[\s\S]*?overflow-y: auto/)
  assert.match(
    tabs,
    /\.ui-page-tabs\.is-fill > \.ui-page-tabs-panel\s*\{[\s\S]*?flex: 1 1 auto/,
  )
  assert.match(page, /overflow-y: auto/)
  assert.doesNotMatch(page, /:deep\(\.ui-page-tabs|:deep\(\.ui-tab-panel/)
  assert.match(services, /class="system-surface"/)
  assert.match(processes, /class="system-surface"/)
  assert.match(services, /system-table-wrap/)
  assert.match(processes, /system-table-wrap/)
  assert.match(services, /SystemWorkSurface\.css/)
  assert.match(processes, /SystemWorkSurface\.css/)
  assert.match(services, /flush fill/)
  assert.match(processes, /flush fill/)
  assert.doesNotMatch(surface, /> :deep\(\*\)/)
  assert.match(surface, /\.system-table-wrap\s*\{[\s\S]*?flex: 1 1 auto/)
  assert.match(surface, /\.system-table-wrap\s*\{[\s\S]*?min-height: 0/)
  assert.doesNotMatch(services, /calc\(100dvh - 330px\)/)
  assert.doesNotMatch(processes, /calc\(100dvh - 330px\)/)
})
