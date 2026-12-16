// P8 direct-mode overview UI contract. Backend status/session/SSRF behavior is
// covered by internal/api/nodes_overview_test.go; these checks keep the card on
// the typed read-only endpoint and out of the write path.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('the typed client exposes the overview endpoint and its small view', () => {
  const api = read('src/api.ts')
  assert.match(api, /export interface NodeOverviewNode/)
  assert.match(api, /export interface NodeOverviewHealth/)
  assert.match(api, /export interface NodeOverviewCounts/)
  assert.match(api, /export interface NodeOverviewResponse/)
  assert.match(api, /nodeOverview: \(id: string\): Promise<NodeOverviewResponse>/)
  assert.match(api, /\/api\/nodes\/\$\{encodeURIComponent\(id\)\}\/overview`/)
  assert.match(api, /offline_after_sec: number/)
  assert.match(api, /home_node_id\?: string/)
})
