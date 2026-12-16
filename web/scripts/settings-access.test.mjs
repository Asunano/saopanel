// Regression guard for the settings access/network tab: no silent hot apply,
// no direct Arco tags, and the backend contract stays strict.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const projectRoot = join(root, '..')
const read = (path) => readFileSync(join(root, path), 'utf8')
const readProject = (path) => readFileSync(join(projectRoot, path), 'utf8')

test('settings API uses the admin panel endpoint for GET and PUT', () => {
  const api = read('src/api/settings.ts')
  assert.match(api, /getPanelSettings/)
  assert.match(api, /savePanelSettings/)
  assert.match(api, /\/api\/settings\/panel/)
  assert.match(api, /method: 'PUT'/)
  assert.match(api, /allowed_ips/)
  assert.match(api, /trusted_proxies/)
  assert.match(api, /current_client_ip/)
  assert.match(api, /restart_required/)
})

test('settings page exposes an admin-only access category', () => {
  const index = read('src/views/settings/index.vue')
  const tabs = read('src/views/settings/useSettingsTabs.ts')
  assert.match(index, /AccessNetworkCard/)
  assert.match(index, /#tab-access/)
  assert.match(index, /title: '访问与网络'/)
  assert.match(tabs, /session\.user\?\.role === 'admin'/)
  assert.match(tabs, /return items\.filter\(\(item\) => item\.key === 'account'\)/)
})

test('access tab covers allowlist, proxies, 2FA, TLS and the entrance gate', () => {
  const card = [
    'src/views/settings/components/AccessNetworkCard.vue',
    'src/views/settings/components/AccessSourcesCard.vue',
    'src/views/settings/components/PanelHttpsCard.vue',
    'src/components/EntranceGateCard.vue',
  ]
    .map(read)
    .join('\n')
  for (const text of [
    '允许的来源 IP / CIDR',
    '受信反向代理',
    '公网要求两步验证',
    '面板 HTTPS',
    '证书文件路径',
    '私钥文件路径',
    '门禁有效期',
  ]) {
    assert.match(card, new RegExp(text))
  }
  assert.match(card, /allowed_ips/)
  assert.match(card, /trusted_proxies/)
  assert.match(card, /require_2fa_on_public/)
  assert.match(card, /gate_ttl/)
})

test('empty allowlist is explained as unrestricted and saving says restart', () => {
  const card = [
    'src/views/settings/components/AccessNetworkCard.vue',
    'src/views/settings/components/AccessSourcesCard.vue',
    'src/views/settings/components/PanelHttpsCard.vue',
  ]
    .map(read)
    .join('\n')
  assert.match(card, /允许来源为空：不限制访问/)
  assert.match(card, /空列表不是“拒绝所有”/)
  assert.match(card, /重启面板后生效/)
  assert.match(card, /不会自动重启/)
  assert.match(card, /不会立即锁死当前会话/)
  assert.doesNotMatch(card, /location\.reload/)
  assert.doesNotMatch(card, /restartPanel|systemctl restart/)
})

test('the access tab is split into sources, entrance gate and HTTPS surfaces', () => {
  const container = read('src/views/settings/components/AccessNetworkCard.vue')
  assert.match(container, /AccessSourcesCard/)
  assert.match(container, /PanelHttpsCard/)
  assert.match(container, /<EntranceGateCard @update:dirty="entranceDirty = \$event" \/>/)
  assert.doesNotMatch(container, /<DockerAccess/)
  assert.doesNotMatch(container, /v-model="form\.allowed_ips"/)
})

test('docker access settings live on the docker page that they open', () => {
  const page = read('src/views/docker/index.vue')
  assert.match(page, /import DockerAccessSettings from '\.\/components\/DockerAccessSettings\.vue'/)
  assert.match(page, /<DockerAccessSettings v-model:visible="accessVisible" @saved="loadStatus" \/>/)
  const docker = read('src/views/docker/components/DockerAccessSettings.vue')
  assert.match(docker, /allow_all_containers/)
  // The settings page owns no second Docker writer: one form, one save target.
  const settings = read('src/views/settings/index.vue')
  assert.doesNotMatch(settings, /<DockerAccess/)
})

test('settings warns before leaving with unsaved sections', () => {
  const index = read('src/views/settings/index.vue')
  assert.match(index, /provideSettingsDirtyRegistry/)
  assert.match(index, /router\.beforeEach/)
  assert.match(index, /beforeunload/)
  assert.match(index, /放弃修改并离开/)
  assert.match(index, /SettingsAside/)
})

test('settings backend rejects unknown fields and audits the write', () => {
  const http = readProject('internal/modules/settings/http.go')
  assert.match(http, /DisallowUnknownFields/)
  assert.match(http, /SavePanelSettings/)
  assert.match(http, /restart_required/)
  assert.match(http, /settings\.panel\.updated/)
  assert.match(http, /auth\.IsAdmin\(approval\.RoleFrom\(r\.Context\(\)\)\)/)
})
