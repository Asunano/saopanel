// Regression guard for the optional panel HTTPS listener. The UI must read
// the health snapshot, show a self-signed warning and tell the operator how to
// supply external files without ever offering a browser upload.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('health wire type carries panel_tls', () => {
  const api = read('src/api.ts')
  assert.match(api, /interface PanelTLSStatus/)
  assert.match(api, /panel_tls\?: PanelTLSStatus/)
  assert.match(api, /cert_source/)
  assert.match(api, /self_signed/)
})

test('the shared HTTPS card mounts on settings and system does not duplicate it', () => {
  const settings = read('src/views/settings/index.vue')
  assert.match(settings, /import PanelTlsCard from '\.\.\/\.\.\/components\/PanelTlsCard\.vue'/)
  assert.match(settings, /<PanelTlsCard :health="health" :loading="healthLoading" \/>/)
  // P7 kept one owner for the TLS summary: the system overview reports health
  // facts only, so the two pages cannot drift into two different TLS cards.
  const system = read('src/views/system/components/SystemOverviewTab.vue')
  assert.doesNotMatch(system, /PanelTlsCard/)
})

test('the card explains self-signed trust and external certificate config', () => {
  const card = read('src/components/PanelTlsCard.vue')
  assert.match(card, /自签名证书/)
  assert.match(card, /浏览器会提示证书不受信任/)
  assert.match(card, /cert_file:/)
  assert.match(card, /key_file:/)
  assert.match(card, /self_signed: false/)
  assert.match(card, /不支持热切换/)
  assert.match(card, /HTTP 入口始终保留/)
  assert.doesNotMatch(card, /type="file"/)
  assert.doesNotMatch(card, /<input/)
  // The config example is a disclosure: Arco's collapse replaced the native
  // details element, and UiCollapseItem answers Enter/Space on its header.
  assert.match(card, /<UiCollapse class="config" :bordered="false">/)
  assert.match(card, /<UiCollapseItem value="example" header="外部证书配置示例">/)
  assert.doesNotMatch(card, /<details|<summary/)
})
