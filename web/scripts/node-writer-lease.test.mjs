// P8-4b2 writer-lease card: status plus an admin-only typed takeover. These are
// structural checks; the handler contract (404/422/403, epoch bump, audit) is
// covered by internal/api/nodes_writer_lease_force_test.go.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('the typed client exposes the lease view and the force endpoint', () => {
  const api = read('src/api.ts')
  assert.match(api, /writer_lease\?: NodeWriterLeaseView/)
  assert.match(api, /holder_panel_id: string/)
  assert.match(api, /expires_at: string/)
  assert.match(api, /forceNodeWriterLease/)
  assert.match(api, /\/writer-lease\/force`/)
  assert.match(api, /JSON\.stringify\(\{ confirm \}\)/)
  assert.match(api, /method: 'POST'/)
})
