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

test('SecurityView embeds the entrance settings inside access control', () => {
  const security = read('src/views/security/index.vue')
  const categories = read('src/views/security/categories.ts')
  assert.match(security, /import EntrancePanel from '\.\.\/EntrancePanel\.vue'/)
  assert.match(security, /<EntrancePanel embedded/)
  assert.match(categories, /title: '入口门禁'/)
  assert.match(security, /<UiPageTabs/)
})

test('EntrancePanel supports embedding without a nested PageShell', () => {
  const entrance = read('src/views/EntrancePanel.vue')
  assert.match(entrance, /embedded\?: boolean/)
  assert.match(entrance, /<EntranceSettings v-if="embedded"/)
  assert.match(entrance, /<PageShell v-else>/)
})

test('EntranceSettings still owns switch, reset and gate TTL calls', () => {
  const settings = read('src/views/security/components/EntranceSettings.vue')
  assert.match(settings, /api\.entrance\(\)/)
  assert.match(settings, /api\.updateEntrance/)
  assert.match(settings, /api\.resetEntrance/)
  assert.match(settings, /gate_ttl/)
  assert.match(settings, /门禁有效期/)
})
