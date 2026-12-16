// P8-4b2b control anchor card: the desired panel is recorded, the endpoint
// releases this panel's writer lease, and the UI never claims a live move.
// The handler contract (404/422/423, audit, restart_required) is covered by
// internal/api/nodes_control_anchor_test.go.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('the typed client exposes the control anchor endpoint and restart flag', () => {
  const api = read('src/api.ts')
  assert.match(api, /setNodeControlAnchor/)
  assert.match(api, /\/control-anchor`/)
  assert.match(api, /panel_id: panelID, confirm/)
  assert.match(api, /restart_required: boolean/)
})
