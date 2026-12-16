// P8-7 node data plane: the card shows nodes.api_transport and saves the
// desired value; loopback is offered only for the home node and every save is
// explicitly a restart. The handler contract (403/404/422, home rule, audit,
// restart_required) lives in internal/api/nodes_api_transport_test.go.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('the typed client exposes api_transport, the PUT endpoint and the restart flag', () => {
  const api = read('src/api.ts')
  assert.match(api, /api_transport\?: string/)
  assert.match(api, /home\?: boolean/)
  assert.match(api, /export type NodeAPITransport = 'loopback' \| 'tunnel' \| 'mtls'/)
  assert.match(api, /setNodeAPITransport/)
  assert.match(api, /\/api-transport`/)
  assert.match(api, /method: 'PUT'/)
  assert.match(api, /confirm: id/)
  assert.match(api, /restart_required: boolean/)
})
