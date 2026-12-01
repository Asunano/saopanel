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

test('system and settings pages mount the shared HTTPS card', () => {
  for (const path of [
    'src/views/system/components/SystemOverviewTab.vue',
    'src/views/settings/index.vue',
  ]) {
    const view = read(path)
    assert.match(view, /PanelTlsCard/)
    assert.match(view, /<PanelTlsCard/)
  }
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
})
