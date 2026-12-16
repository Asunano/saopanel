// Regression guard for the security page takeover: the entrance gate settings
// (switch, path reset, gate TTL) must stay reachable even though /security now
// mounts SecurityView instead of EntrancePanel directly.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('security route still mounts SecurityView', () => {
  const moduleView = read('src/views/ModuleView.vue')
  assert.match(moduleView, /component === 'security'/)
  assert.match(moduleView, /SecurityView/)
})

test('SecurityView embeds the read-only entrance panel inside access control', () => {
  const security = read('src/views/security/index.vue')
  const categories = read('src/views/security/categories.ts')
  assert.match(security, /import SecurityEntrance from '\.\/components\/SecurityEntrance\.vue'/)
  assert.match(security, /<template v-if="sub === 'entrance'">\s*<SecurityEntrance \/>/)
  assert.match(security, /<UiPageTabs/)
  assert.match(security, /<SecuritySubTabs/)
  assert.match(categories, /\{ key: 'entrance', title: '入口门禁' \}/)
  // P7 made /security read-only: it neither mounts the editable panel nor a
  // second settings form.
  assert.doesNotMatch(security, /<EntrancePanel/)
  assert.doesNotMatch(security, /EntranceSettings/)
})

test('the read-only entrance panel points at the one writer in settings', () => {
  const entrance = read('src/views/security/components/SecurityEntrance.vue')
  assert.match(entrance, /api\.entrance\(\)/)
  assert.match(entrance, /本页只读/)
  assert.match(entrance, /router\.push\(\{ path: '\/settings', query: \{ tab: 'access' \} \}\)/)
  // Read-only means the security page never writes the gate.
  assert.doesNotMatch(entrance, /updateEntrance|resetEntrance/)
  // The writer is the shared card, mounted by the settings access tab.
  assert.match(read('src/views/settings/components/AccessNetworkCard.vue'), /<EntranceGateCard/)
  assert.match(read('src/views/settings/index.vue'), /<AccessNetworkCard \/>/)
})

test('EntrancePanel keeps its standalone frame and embeds the shared gate card', () => {
  const entrance = read('src/views/EntrancePanel.vue')
  assert.match(entrance, /embedded\?: boolean/)
  assert.match(entrance, /<EntranceGateCard v-if="embedded"/)
  assert.match(entrance, /<PageShell v-else>/)
})

test('EntranceGateCard still owns switch, reset and gate TTL calls', () => {
  const settings = read('src/components/EntranceGateCard.vue')
  assert.match(settings, /api\.entrance\(\)/)
  assert.match(settings, /api\.updateEntrance/)
  assert.match(settings, /api\.resetEntrance/)
  assert.match(settings, /gate_ttl/)
  assert.match(settings, /门禁有效期/)
})
